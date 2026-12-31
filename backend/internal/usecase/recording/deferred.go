package recording

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/episode"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
)

// sessionCache は、最後に読めた予約、録画設定、保存先プールの設定。DB に届かない間は、これで録画を始め、セグメントを作る (#1073)。
type sessionCache struct {
	reservation sqlc.GetReservationForRecordingRow
	// settings と pools は、読めなかったら nil。
	settings *domain.RecordingSettings
	pools    []sqlc.StoragePool
	// overtimeUntil は、予定の終わりの後に担当を取ったときの、延長で決まっている録画の終わり。延長していなければ nil。
	overtimeUntil *time.Time
}

// loadSessionCache は、予約 reservation の録画設定と、保存先プールの設定を読む。読めなかったものは nil にしておく。
func (r *Recorder) loadSessionCache(ctx context.Context, reservation *sqlc.GetReservationForRecordingRow) *sessionCache {
	c := &sessionCache{reservation: *reservation, settings: nil, pools: nil, overtimeUntil: nil}
	c.refresh(ctx, r, reservation)

	return c
}

// refresh は、録画設定と保存先プールの設定を読み直す。読めなければ、前に読めたものを残す。
func (c *sessionCache) refresh(ctx context.Context, r *Recorder, reservation *sqlc.GetReservationForRecordingRow) {
	ctx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	defer cancel()
	c.reservation = *reservation
	if settings, err := r.settings(ctx, reservation); err == nil {
		c.settings = settings
	}
	if pools, err := sqlc.New(r.pool).ListStoragePools(ctx); err == nil {
		c.pools = pools
	}
}

// cachedSettings は、録画設定を読む。読めなければ、cache に残る、前に読めた録画設定を返す (#1073)。
// 前にも読めていなければ、Go の既定値に予約自体の上書きを重ねた設定を返す。録画設定を読めないのは、DB に届かないときに限らない。
// ローリング更新で、新しいスキーマが古いバイナリの読むカラムを消したときも、読めない (#2195)。録画設定を読めないだけで録画を失わないよう、
// どちらでも書き始める。
func (r *Recorder) cachedSettings(
	ctx context.Context, logger *slog.Logger, reservation *sqlc.GetReservationForRecordingRow, cache *sessionCache,
) *domain.RecordingSettings {
	settings, err := r.settings(ctx, reservation)
	switch {
	case err == nil:
		if cache != nil {
			cache.settings = settings
		}

		return settings
	case cache != nil && cache.settings != nil:
		if !database.IsUnavailable(err) {
			logger.WarnContext(ctx, "failed to read the recording settings; using the settings read before", slog.Any("error", err))
		}

		return cache.settings
	default:
		logger.WarnContext(ctx, "failed to read the recording settings; using the built-in defaults with the reservation's own settings", slog.Any("error", err))

		return fallbackSettings(ctx, logger, reservation)
	}
}

// fallbackSettings は、録画設定を DB から読めないときに使う、Go の既定値に予約自体の上書きを重ねた設定を返す (#2195)。
// 予約の上書きは予約の行にあるので、DB を読まずに重ねられる。読めなければ、Go の既定値だけにする。
func fallbackSettings(ctx context.Context, logger *slog.Logger, reservation *sqlc.GetReservationForRecordingRow) *domain.RecordingSettings {
	settings := domain.DefaultRecordingSettings()
	overrides, err := domain.DecodeOverrides(reservation.Settings)
	if err != nil {
		logger.WarnContext(ctx, "failed to decode the reservation's own settings; using the built-in defaults", slog.Any("error", err))

		return settings
	}

	return settings.Resolve(overrides)
}

// cachedPools は、保存先プールの設定を読み、録画を書く候補のプールを返す。読めなければ、cache に残る設定を使う (#1073)。
// 前にも読めていなければ、マウントしているプールを、優先度と残す空きを既定値 (0) にして使う。録画設定と同じく、
// DB に届かないときに限らず、プールの設定を読めないだけで録画を失わないようにする (#2195)。
func (r *Recorder) cachedPools(ctx context.Context, logger *slog.Logger, mounted []string, poolID string, cache *sessionCache) []*kago.Pool {
	rows, err := sqlc.New(r.pool).ListStoragePools(ctx)
	switch {
	case err == nil:
		if cache != nil {
			cache.pools = rows
		}
	case cache != nil && cache.pools != nil:
		if !database.IsUnavailable(err) {
			logger.WarnContext(ctx, "failed to list the storage pools; using the pool settings read before", slog.Any("error", err))
		}
		rows = cache.pools
	default:
		logger.WarnContext(ctx, "failed to list the storage pools; using the mounted pools with the default settings", slog.Any("error", err))
		rows = []sqlc.StoragePool{}
	}

	return poolsFrom(rows, mounted, poolID)
}

// pendingWrite は、DB に届くようになってから書く、録画の記録。recordingID は、そのときの録画の ID。
type pendingWrite func(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID) error

// pendingSave は、DB に届かずに記録できていない録画とセグメント (#1073)。
// 録画の行がなければ、セグメントの行も書けないので、録画、書きかけのセグメントの片付け、セグメントの作成と終わりの順に記録する。
type pendingSave struct {
	// recording は、Session の録画。記録したら、DB の行で置き換える (引き継ぎや再開なら、ID が変わる)。
	recording *sqlc.Recording
	// start は、録画をまだ記録していないかどうか。
	start bool
	// closeStale は、落ちた mikan の書きかけのセグメントを、まだ閉じていないかどうか。
	closeStale bool
	// startedAt は、録画を始めた時刻。録画は、この時刻で記録する。
	startedAt time.Time
	// handedOver は、止まる mikan から引き継いだかどうか。引き継いだなら、書きかけのセグメントを閉じない。
	handedOver bool
	// writes は、まだ書いていないセグメントの作成と終わりの記録。作った順に書く。
	writes []pendingWrite
	cache  *sessionCache
}

// waiting は、記録できていないものがあるかどうかを返す。
func (p *pendingSave) waiting() bool {
	return p.start || p.closeStale || len(p.writes) > 0
}

// writeOrDefer は、write を書く。記録できていないものが残っていれば、順を守るため、書かずに積む。
// やり直せば通るエラー (database.IsTransient) なら、積んで nil を返す。
func (p *pendingSave) writeOrDefer(ctx context.Context, r *Recorder, write pendingWrite) error {
	if p.waiting() {
		p.writes = append(p.writes, write)

		return nil
	}
	writeCtx, cancel := context.WithTimeout(ctx, r.opts.DatabaseTimeout)
	defer cancel()
	err := write(writeCtx, sqlc.New(r.pool), p.recording.ID)
	// DB に届かないときのほか、ロックの待ちの打ち切りのように、やり直せば通るエラーでも、録画を止めずに、後で書き直す (#2195)。
	// 制約に反したときのように、やり直しても通らないエラーは返す。積むと、後の記録がすべて書けなくなる。
	if database.IsTransient(err) && ctx.Err() == nil {
		r.logger.WarnContext(ctx, "failed to save the recording file; keep recording and save it later", slog.Any("error", err))
		p.writes = append(p.writes, write)

		return nil
	}

	return err
}

// save は、記録できていない録画とセグメントを記録する。失敗したら、残りを残して返す。
func (p *pendingSave) save(ctx context.Context, r *Recorder, tracker *endTracker) error {
	if p.start {
		recording, _, err := r.start(ctx, &p.cache.reservation, p.startedAt, false)
		if err != nil {
			return err
		}
		*p.recording = recording
		tracker.recordingID = recording.ID
		tracker.savedRecordingID.Store(new(recording.ID))
		p.start = false
		p.closeStale = !p.handedOver
	}
	// 落ちた mikan の代わりに取ったなら、書きかけのセグメントを閉じる。まだ記録していない、この mikan のセグメントは閉じない。
	if p.closeStale {
		if err := r.closeStaleFiles(ctx, p.recording.ID, p.startedAt); err != nil {
			return err
		}
		p.closeStale = false
	}
	q := sqlc.New(r.pool)
	for len(p.writes) > 0 {
		if err := p.writes[0](ctx, q, p.recording.ID); err != nil {
			return err
		}
		p.writes = slices.Delete(p.writes, 0, 1)
	}

	return nil
}

// insertSegment は、セグメント seg を記録する書き込みを返す。
func insertSegment(seg *segment) pendingWrite {
	return func(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID) error {
		if err := q.InsertRecordingFile(ctx, segmentParams(seg, recordingID)); err != nil {
			return fmt.Errorf("failed to save the recording file: %w", err)
		}

		return nil
	}
}

// segmentParams は、セグメント seg を、録画 recordingID のファイルとして記録する引数を返す。
func segmentParams(seg *segment, recordingID uuid.UUID) sqlc.InsertRecordingFileParams {
	params := sqlc.InsertRecordingFileParams{
		ID: seg.fileID, RecordingID: recordingID, Kind: fileKindSegment, PoolID: seg.poolID, Path: seg.path, StartedAt: seg.startedAt,
		TunerIndex: nil, TunerName: nil, Now: seg.startedAt,
	}
	if seg.tuner != nil {
		params.TunerIndex, params.TunerName = &seg.tuner.index, &seg.tuner.name
	}

	return params
}

// provisionalRecording は、DB に届かずに記録できていない録画を、予約から仮に作る。記録したら、DB の行で置き換える。
func provisionalRecording(reservation *sqlc.GetReservationForRecordingRow, startedAt time.Time) sqlc.Recording {
	return sqlc.Recording{
		ID: id.New(), APIID: 0, ReservationID: &reservation.ID, ServiceID: reservation.ServiceID, EventID: reservation.EventID,
		Name: reservation.Name, ReservedName: nil, Description: reservation.Description,
		NameNormalized: new(domain.Normalize(reservation.Name)), Series: new(episode.SeriesOf(reservation.Name)), DescriptionNormalized: new(domain.Normalize(reservation.Description)),
		StartAt: reservation.StartAt, EndAt: reservation.EndAt, State: domain.RecordingStateRecording, FailureReason: nil, FailureDetail: nil, Protected: false, Drops: 0, Errors: 0, Scrambled: 0,
		JudgedDrops: 0, ScrambledRatio: nil, ScrambleWarning: false,
		Gaps: []byte("[]"), StreamStructure: nil, Audios: []byte("[]"), VideoResolution: nil, Genres: []byte("[]"), Extended: []byte("{}"), RuleID: nil, RuleName: nil,
		ProgramLost: false, BroadcastStartedAt: nil, BroadcastEndedAt: nil, OvertimeUntil: nil, ExtensionLimitAt: extensionLimitOf(reservation), WaitedForBroadcast: false, NotBroadcast: false, AiredEventID: nil,
		RecordedFrom: maxTime(startedAt, *reservation.PlannedStartAt), RecordedUntil: nil, CreatedAt: startedAt, UpdatedAt: startedAt,
	}
}
