package animerecord

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

// manualServiceID は、番組によらず手で記録したエピソード (視聴管理の画面の作品の次のエピソード。#1232) の、anime_records の service_id。
// サービスの ID は 0 にならない。start_at には、記録を頼んだ日時を入れる。
const manualServiceID = 0

var (
	// ErrNothingToRecord は、記録できるエピソードがないこと (エピソードに結びついていない、話数がない) を表す。
	ErrNothingToRecord = errors.New("there is no episode to record")
	// ErrAlreadyRecorded は、どの記録先にも、同じエピソードを記録したか、記録しようとしていることを表す。
	ErrAlreadyRecorded = errors.New("the episode is already recorded")
)

// ManualTarget は、手で記録するエピソード (#1232)。どれか 1 つを指す。
type ManualTarget struct {
	// Program は、番組 (サービスと開始時刻、番組名)。番組に結びついたエピソードを記録する。番組の詳細から使う。
	Program *ManualProgram
	// RecordingID は、録画。録画にコピーした結びつきのエピソードを記録する。録画の詳細から使う。
	RecordingID *uuid.UUID
	// Work は、作品 (TID) の 1 話。番組によらず記録する。視聴管理の画面のカードから使う。
	Work *ManualWork
}

// ManualProgram は、手で記録する番組。
type ManualProgram struct {
	ServiceID int64
	StartAt   time.Time
	Name      string
}

// ManualWork は、手で記録する作品の 1 話。
type ManualWork struct {
	TID    int32
	Number float64
	// Title は、通知に出す作品名。
	Title string
}

// RecordManually は、ユーザー userID が手で選んだエピソードを、連携した記録先ごとに記録するジョブを入れる (#1232)。
// 送るのは、プレイヤーで見た割合から記録するとき (Report) と同じジョブで、結果も同じく、そのユーザーだけに通知する。
// 番組と録画は、番組 (サービスと開始時刻) とエピソードと記録先の組で 1 回だけ記録するので、後からプレイヤーで見ても二重に記録しない。
// 作品の 1 話は、同じエピソードの記録がどの番組にもなければ記録し、後からそのエピソードの番組を見ても記録しない。
// 管理者が連携を無効にしていれば ErrUnavailable を、どの記録先とも連携していなければ ErrNotConnected を、
// 記録できるエピソードがなければ ErrNothingToRecord を、すべて記録済みなら ErrAlreadyRecorded を返す。
func (s *Service) RecordManually(ctx context.Context, db Database, inserter Inserter, userID uuid.UUID, target *ManualTarget) error {
	connections, p, err := s.manualRecords(ctx, db, userID, target)
	if err != nil {
		return err
	}

	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		// 二度押しやほかのタブから同時に頼まれても、同じエピソードの記録を二重に作らない。
		if err := sqlc.New(tx).LockManualAnimeRecords(ctx, userID.String()); err != nil {
			return fmt.Errorf("failed to lock the manual anime records: %w", err)
		}
		inserted, err := s.insertRecords(ctx, tx, inserter, userID, p, connections)
		if err != nil {
			return err
		}
		if !inserted {
			return ErrAlreadyRecorded
		}

		return nil
	})
}

// manualRecords は、手で記録できるかを確認し、連携した記録先と、記録する番組を返す。
func (s *Service) manualRecords(ctx context.Context, db Database, userID uuid.UUID, target *ManualTarget) ([]*Connection, *program, error) {
	system, err := settings.Load(ctx, db)
	if err != nil {
		return nil, nil, err
	}
	if !system.AnimeLinkingEnabled {
		return nil, nil, ErrUnavailable
	}
	connections, err := s.Connections(ctx, db, userID)
	if err != nil {
		return nil, nil, err
	}
	if len(connections) == 0 {
		return nil, nil, ErrNotConnected
	}
	p, err := s.manualProgram(ctx, db, target)
	if err != nil {
		return nil, nil, err
	}
	if !hasRecordableEpisode(p) {
		return nil, nil, ErrNothingToRecord
	}

	return connections, p, nil
}

const (
	// manualSendTimeout は、手で記録するときに、その場で記録先へ送るのを待つ上限。
	manualSendTimeout = time.Minute
	// manualJobDelay は、手で記録するときに、その場で送れなかったエピソードを送り直すジョブを始めるまでの時間。
	// その場で送る間 (manualSendTimeout) にジョブが同じエピソードを送ると、Annict の記録が二重になるので、それより長くする。
	manualJobDelay = 5 * time.Minute
)

// ManualResult は、手で記録したエピソードを、記録先ごとにその場で送った結果。
type ManualResult struct {
	Destinations []*ManualDestinationResult
}

// ManualDestinationResult は、1 つの記録先に送った結果。
type ManualDestinationResult struct {
	Destination string
	// Recorded、Failed、Queued は、エピソードの数。順に、記録できたもの、記録できなかったもの、その場で送れずにジョブで送り直すもの。
	Recorded int
	Failed   int
	Queued   int
	// URL は、最初に記録した作品かエピソードのページ。Reason は、最初に記録できなかった理由。
	URL    string
	Reason string
}

// RecordManuallyNow は、RecordManually と同じく記録の行を作り、記録先へその場で送って、結果を返す (#2920)。
// 利用者が押して頼んだ操作なので、ジョブを待たずに結果を見せる。結果を画面に返すので、通知はしない。
// 一時的に送れなかったエピソード (記録先の 5xx、429、届かない、送るのを待つ上限を過ぎた) は、manualJobDelay の後に始まるジョブで送り直し、
// 結果を、プレイヤーで見た割合から記録するときと同じく通知する。ジョブは記録の行と同じトランザクションで入れるので、送る前に
// tenban が止まっても、エピソードは送られないまま残らない。同じ番組と記録先のジョブが既にあれば、そのジョブが作った行も送るので、その場では送らない。
// 記録できなかったエピソードを手で記録し直すと、もう一度送る。エラーは RecordManually と同じ。
func (s *Service) RecordManuallyNow(
	ctx context.Context, db Database, inserter Inserter, userID uuid.UUID, target *ManualTarget,
) (*ManualResult, error) {
	connections, p, err := s.manualRecords(ctx, db, userID, target)
	if err != nil {
		return nil, err
	}
	var batches []*recordBatch
	if err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		// 二度押しやほかのタブから同時に頼まれても、同じエピソードの記録を二重に作らない。
		if err := sqlc.New(tx).LockManualAnimeRecords(ctx, userID.String()); err != nil {
			return fmt.Errorf("failed to lock the manual anime records: %w", err)
		}
		opts := &recordInsertOptions{ScheduledAt: s.clock.Now().Add(manualJobDelay), RetryFailed: true}
		batches, err = s.insertRecordBatches(ctx, tx, inserter, userID, p, connections, opts)
		if err != nil {
			return err
		}
		if len(batches) == 0 {
			return ErrAlreadyRecorded
		}

		return nil
	}); err != nil {
		return nil, err
	}

	// 画面を閉じても、送れたエピソードを記録済みにできるよう、リクエストで取り消さない context で送る。
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), manualSendTimeout)
	defer cancel()
	result := &ManualResult{Destinations: make([]*ManualDestinationResult, 0, len(batches))}
	for _, batch := range batches {
		destination, err := s.sendManually(sendCtx, db, batch)
		if err != nil {
			return nil, err
		}
		if destination.Queued == 0 {
			// 送り直すエピソードがなければ、遅らせて入れたジョブを消す。残すと、5 分の間、記録し直しやプレイヤーの報告のジョブが重ならずに待たされる。
			if err := s.dropManualJob(context.WithoutCancel(ctx), db, inserter, batch); err != nil {
				return nil, err
			}
		}
		result.Destinations = append(result.Destinations, destination)
	}

	return result, nil
}

// JobDeleter は、ジョブを消す。River のクライアントが満たす。
type JobDeleter interface {
	JobDelete(ctx context.Context, id int64) (*rivertype.JobRow, error)
}

// deleteJob は、ジョブ id を消せたかどうかを返す。消せなければログに残す。
func (s *Service) deleteJob(ctx context.Context, deleter JobDeleter, id int64) bool {
	if _, err := deleter.JobDelete(ctx, id); err != nil {
		s.logger.WarnContext(ctx, "failed to delete the delayed anime record job", slog.Int64("job_id", id), slog.Any("error", err))

		return false
	}

	return true
}

// dropManualJob は、手で記録したときに遅らせて入れたジョブを消す。消す前に、同じ番組と記録先のエピソードがプレイヤーの報告などで増え、
// そのジョブに任されていたら、すぐに始まるジョブを入れ直して送らせる。消せなければ、ジョブを残す (時間が来れば、送るエピソードがなく終わる)。
func (s *Service) dropManualJob(ctx context.Context, db Database, inserter Inserter, batch *recordBatch) error {
	deleter, ok := inserter.(JobDeleter)
	if !ok || batch.jobID == 0 {
		return nil
	}
	if !s.deleteJob(ctx, deleter, batch.jobID) {
		return nil
	}

	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		pending, err := sqlc.New(tx).ListPendingAnimeRecords(ctx, sqlc.ListPendingAnimeRecordsParams{
			UserID: batch.args.UserID, ServiceID: batch.args.ServiceID, StartAt: batch.args.StartAt, Destination: batch.args.Destination,
		})
		if err != nil {
			return fmt.Errorf("failed to list the pending anime records: %w", err)
		}
		if len(pending) == 0 {
			return nil
		}
		if _, err := inserter.InsertManyTx(ctx, tx, []river.InsertManyParams{{Args: batch.args, InsertOpts: nil}}); err != nil {
			return fmt.Errorf("failed to enqueue the anime record: %w", err)
		}

		return nil
	})
}

// expired は、ctx の期限が過ぎたか、取り消されたかどうかを返す。
func expired(ctx context.Context) bool {
	return ctx.Err() != nil
}

// sendManually は、batch で作った記録の行を、その場で記録先に送る。
func (s *Service) sendManually(ctx context.Context, db Database, batch *recordBatch) (*ManualDestinationResult, error) {
	result := &ManualDestinationResult{Destination: batch.args.Destination, Recorded: 0, Failed: 0, Queued: len(batch.ids), URL: "", Reason: ""}
	// 先の記録先で送るのを待つ上限を使い切ったら、この記録先は送らず、遅らせて入れたジョブに任せる。
	if batch.duplicate || expired(ctx) {
		return result, nil
	}
	destination, err := s.destination(batch.args.Destination)
	if err != nil {
		return nil, err
	}
	pending, err := sqlc.New(db).ListPendingAnimeRecords(ctx, sqlc.ListPendingAnimeRecordsParams{
		UserID: batch.args.UserID, ServiceID: batch.args.ServiceID, StartAt: batch.args.StartAt, Destination: batch.args.Destination,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list the pending anime records: %w", err)
	}
	rows := slices.DeleteFunc(pending, func(row sqlc.AnimeRecord) bool { return !slices.Contains(batch.ids, row.ID) })
	outcome := &recordOutcome{recorded: []*sqlc.AnimeRecord{}, failed: []*sqlc.AnimeRecord{}, url: "", reason: "", shown: true}
	// 一時的に送れなかったエピソードは、行を pending のまま残し、後で始まるジョブに送り直させる。
	if err := s.send(ctx, db, destination, &batch.args, rows, false, outcome); err != nil && !s.retryable(err) {
		return nil, err
	}
	result.Recorded, result.Failed = len(outcome.recorded), len(outcome.failed)
	result.Queued = len(rows) - result.Recorded - result.Failed
	result.URL, result.Reason = outcome.url, outcome.reason

	return result, nil
}

// retryable は、send が返したエラーが、ジョブで送り直せばよい一時的なものかどうかを返す。DB に書けないなどは、利用者に返す。
func (s *Service) retryable(err error) bool {
	return !errors.Is(err, errFinish)
}

// manualProgram は、手で記録するエピソードを、記録の行を作る番組の形にする。
func (s *Service) manualProgram(ctx context.Context, db sqlc.DBTX, target *ManualTarget) (*program, error) {
	switch {
	case target.Program != nil:
		episodes, err := anime.ProgramEpisodes(ctx, db, target.Program.ServiceID, target.Program.StartAt)
		if err != nil {
			return nil, err
		}

		return &program{
			serviceID: target.Program.ServiceID, startAt: target.Program.StartAt, endAt: target.Program.StartAt, name: target.Program.Name,
			episodes: episodes,
		}, nil
	case target.RecordingID != nil:
		row, err := sqlc.New(db).GetRecordingProgram(ctx, *target.RecordingID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNothingToRecord
		}
		if err != nil {
			return nil, fmt.Errorf("failed to get the recording: %w", err)
		}
		episodes, err := anime.RecordingEpisodes(ctx, db, row.ID)
		if err != nil {
			return nil, err
		}

		return &program{serviceID: row.ServiceID, startAt: row.StartAt, endAt: row.EndAt, name: row.Name, episodes: episodes}, nil
	case target.Work != nil:
		work := target.Work
		if work.Number < 0 || math.IsNaN(work.Number) || math.IsInf(work.Number, 0) {
			return nil, ErrNothingToRecord
		}
		number := work.Number
		// 作品の状態は第 1 話と最終話で変えるので (NextStatus)、放送のマークを取得する。
		marks, err := sqlc.New(db).GetAnimeEpisodeMarks(ctx, sqlc.GetAnimeEpisodeMarksParams{SyobocalTid: work.TID, Number: number})
		if err != nil {
			return nil, fmt.Errorf("failed to get the marks of the anime episode: %w", err)
		}
		episode := &anime.Episode{
			Source: anime.SourceTitle, TID: new(work.TID), PID: nil, CountStart: &number, CountEnd: &number, Subtitle: nil,
			First: marks.IsFirst, Last: marks.IsLast, Rerun: false,
		}
		// 記録を頼んだ日時を、番組の開始時刻の代わりにする。マイクロ秒に丸め、DB に書いた値とジョブの引数をそろえる。
		requested := s.clock.Now().Truncate(time.Microsecond)

		return &program{
			serviceID: manualServiceID, startAt: requested, endAt: requested, name: work.Title,
			episodes: []*anime.LinkedEpisode{{Episode: episode, Works: nil}},
		}, nil
	default:
		return nil, ErrNothingToRecord
	}
}

// hasRecordableEpisode は、番組に、記録できるエピソード (TID に結びついたもの) があるかどうかを返す。
func hasRecordableEpisode(p *program) bool {
	for _, episode := range p.episodes {
		if episode.TID != nil {
			return true
		}
	}

	return false
}
