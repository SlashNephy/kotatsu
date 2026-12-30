package timeshift

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/lib/tssplice"
	"github.com/SlashNephy/kotatsu/internal/usecase/lineup"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
	"github.com/SlashNephy/kotatsu/internal/usecase/servicelogo"
)

const (
	// DefaultChunkDuration は、タイムシフトのチャンクの長さ (付録 A)。
	DefaultChunkDuration = 5 * time.Minute
	// DefaultTick は、つなぎ直すまで待つ間に時計を確認する間隔と、担当の行が消えていないか、優先度が変わっていないかを確認する間隔 (付録 A)。
	DefaultTick = time.Second
	// chunkTimeLayout は、チャンクのファイル名にする、チャンクの開始の UTC の書式。
	chunkTimeLayout = "20060102T150405Z"
	// chunkExt は、チャンクのファイルの拡張子。
	chunkExt = ".m2ts"
	// DefaultSpliceTimeout は、優先度を変えて開いたストリームへのつなぎ目を探す長さ (付録 A)。過ぎたら、前のストリームを閉じて開き直す。
	DefaultSpliceTimeout = 10 * time.Second
	// readPackets は、1 回に読む TS パケットの数。
	readPackets = 256
)

// DefaultBackoff は、ストリームが切れたときに、開き直すまでの間隔を、切れるたびに延ばしていく並び (付録 A)。最後の間隔を繰り返す。
func DefaultBackoff() []time.Duration {
	return []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 60 * time.Second}
}

// RecorderOptions は Recorder の設定。0 の項目は既定値にする。
type RecorderOptions struct {
	ChunkDuration time.Duration
	// Backoff は、開き直すまでの間隔の並び。空なら DefaultBackoff にする。
	Backoff []time.Duration
	// Tick は、時計と担当の行を確認する間隔。
	Tick time.Duration
	// Peers は、ほかに動いている mikan の数を返す。nil なら、ほかの mikan はいないとみなし、担当を手放さない。
	Peers recording.PeersFunc
	// SpliceTimeout は、優先度を変えて開いたストリームへのつなぎ目を探す長さ。
	SpliceTimeout time.Duration
}

var (
	// errChunkStorage は、タイムシフトのディレクトリにチャンクのファイルを作れなかったこと。
	errChunkStorage = errors.New("failed to create a timeshift chunk file")
	// errSessionPanicked は、タイムシフトの Session が panic したこと。
	errSessionPanicked = errors.New("the timeshift session panicked")
	// errReprioritized は、担当の優先度が変わったが、新しい優先度のストリームへつなぎ替えられず、ストリームを閉じたこと。
	// 新しい優先度で、待たずに開き直す。
	errReprioritized = errors.New("the priority of the timeshift assignment changed")
)

// Recorder は、タイムシフトの担当のサービスを、ChunkDuration ごとのチャンクに分けて録り続ける Session を提供する (設計書 5.7)。
// チャンクごとに、通常の録画と同じインデックスを書き、EIT[p/f] で放送中の番組が替わった時刻を記録する。
type Recorder struct {
	pool   *pgxpool.Pool
	clock  clock.Clock
	tuner  recording.StreamOpener
	store  *kago.Store
	logger *slog.Logger
	opts   RecorderOptions
	// logos は、録っている TS の CDT から集めたロゴ (#1308)。チャンクを閉じるときに書く。
	logos *servicelogo.Collector
	// lineups は、タイムシフトで録る TS の NIT から集める、衛星のネットワークの構成 (#1519)。BS と CS をずっと録っていれば、常に読める。
	lineups *lineup.Collector
	// terrestrial は、タイムシフトで録る TS の SDT[actual] から集める、地上波のネットワークのサービス (#1519)。
	terrestrial *lineup.TerrestrialCollector
	// activities は、タイムシフトで録る TS の EIT[p/f] から集める、衛星のサービスの番組の有無 (#2034)。
	activities *lineup.ActivityCollector
}

// NewRecorder は Recorder を返す。store には、タイムシフトのディレクトリとデータディレクトリが要る。opts は nil でもよい。
func NewRecorder(pool *pgxpool.Pool, clk clock.Clock, tuner recording.StreamOpener, store *kago.Store, logger *slog.Logger, opts *RecorderOptions) *Recorder {
	o := RecorderOptions{ChunkDuration: DefaultChunkDuration, Backoff: DefaultBackoff(), Tick: DefaultTick, Peers: nil, SpliceTimeout: DefaultSpliceTimeout}
	if opts != nil {
		o.Peers = opts.Peers
		if opts.ChunkDuration > 0 {
			o.ChunkDuration = opts.ChunkDuration
		}
		if len(opts.Backoff) > 0 {
			o.Backoff = opts.Backoff
		}
		if opts.Tick > 0 {
			o.Tick = opts.Tick
		}
		if opts.SpliceTimeout > 0 {
			o.SpliceTimeout = opts.SpliceTimeout
		}
	}

	return &Recorder{pool: pool, clock: clk, tuner: tuner, store: store, logger: logger, opts: o, logos: servicelogo.NewCollector(clk, logger), lineups: lineup.NewCollector(clk, logger), terrestrial: lineup.NewTerrestrialCollector(clk, logger), activities: lineup.NewActivityCollector(clk, logger)}
}

// Session は、Worker に渡す Session を返す。
// Session の中で panic したら、拾ってスタックをログに残し、エラーとして返す。タイムシフトのせいで、録画ごと mikan を落とさないためである。
// 書いていたチャンクは、panic で戻る途中に閉じる。Worker は、エラーで終えた担当の行を消し、neko が次の見直しで書き直す。
func (r *Recorder) Session() recording.Session {
	return func(ctx context.Context, assignment *recording.Assignment) (err error) {
		defer func() {
			if v := recover(); v != nil {
				r.logger.ErrorContext(ctx, "the timeshift session panicked",
					slog.String("assignment_id", assignment.ID.String()), slog.Int64("service_id", assignment.ServiceID),
					slog.Any("panic", v), slog.String("stack", string(debug.Stack())))
				err = fmt.Errorf("%w: %v", errSessionPanicked, v)
			}
		}()

		return r.record(ctx, assignment)
	}
}

// record は、担当のサービスを録り続ける。neko が担当の行を消したら、チャンクと番組を閉じて nil を返す。
// ctx が終わったら (リースを失ったか、mikan を止めるとき)、チャンクを閉じて返る。番組は放送中のままなので閉じない。
// ストリームが切れたら、チャンクを閉じ、Backoff の間隔で開き直す。開いてから ChunkDuration 以上録れたら、間隔を最初に戻す。
// neko が担当の優先度を変えたら、新しい優先度でストリームをもう 1 つ開き、途切れさせずにつなぎ替える。チャンクも番組も閉じない
// (設計書 5.7、#2664)。つなぎ替えられなければ、チャンクを閉じ、新しい優先度で待たずに開き直す。
// 開き直すのを待っている間に変えたときも、待つのをやめて、間隔を最初に戻し、新しい優先度で開き直す。
// 変えた優先度のストリームを開けないうちに、録っているストリームが切れたときも同じである。
func (r *Recorder) record(ctx context.Context, assignment *recording.Assignment) error {
	logger := r.logger.With(slog.String("assignment_id", assignment.ID.String()), slog.Int64("service_id", assignment.ServiceID))
	// 落ちた mikan の代わりに取ったなら、書きかけのチャンクと番組を閉じる。
	// 止まる mikan から引き継いだなら、古い mikan がまだ書いていて、自分で閉じるので、閉じない。
	if !assignment.HandedOver {
		closeCtx, cancel := context.WithTimeout(ctx, databaseTimeout)
		_, err := closeStale(closeCtx, sqlc.New(r.pool), r.store, assignment.ServiceID, time.Time{})
		cancel()
		if err != nil {
			return err
		}
	}
	pending := newPendingWrites(assignment)
	programs, err := r.newProgramTracker(ctx, logger, assignment.ServiceID, pending)
	if err != nil {
		return err
	}
	state := &sessionState{
		serviceID: assignment.ServiceID, programs: programs, created: 0, pending: pending, lastChunkEnd: time.Time{}, lastChunkStart: time.Time{},
		priority: atomic.Int64{}, openedPriority: 0, openedAt: time.Time{},
	}
	state.priority.Store(int64(assignment.Priority))
	// 録るのをやめるときも、DB に届かずに記録できなかった分を、1 度は書いてみる。
	defer r.flushPending(context.WithoutCancel(ctx), logger, pending)

	attempt := 0
	for {
		startedAt := r.clock.Now()
		state.openedAt = startedAt
		// ストリームを開く優先度。見張りが動くのは recordStream の中だけなので、ここで読んだ値で開く。
		priority := state.priority.Load()
		state.openedPriority = priority
		deleted, streamErr := r.recordStream(ctx, logger, assignment, state, priority)
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		if deleted {
			return r.stopDeleted(ctx, logger, state)
		}
		if r.unavailable(ctx, state, streamErr) {
			logger.WarnContext(ctx, "unable to write timeshift chunks on this mikan; releasing the assignment", slog.Any("error", streamErr))

			return fmt.Errorf("%w: %w", recording.ErrRecorderUnavailable, streamErr)
		}
		// 録り始めてから ChunkDuration 以上録れたら、間隔を最初に戻す。間隔は、最後にストリームを開いた時刻から数える。
		// 優先度を変えたストリームへつなぎ替えたなら、そのストリームを開いた時刻である。
		openedAt := state.openedAt
		if r.clock.Now().Sub(startedAt) >= r.opts.ChunkDuration {
			attempt = 0
		}
		// チャンクのファイル名は秒までなので、最後のチャンクを始めた秒のうちは、どの理由で閉じても開き直さない。
		// 同じ秒に次のチャンクを始めると、名前が重なって作れない。
		floor := state.lastChunkStart.Truncate(time.Second).Add(time.Second)
		// 優先度が変わって閉じたなら、間隔を待たずに開き直す。
		until := floor
		if !errors.Is(streamErr, errReprioritized) {
			if backoff := openedAt.Add(r.opts.Backoff[min(attempt, len(r.opts.Backoff)-1)]); backoff.After(until) {
				until = backoff
			}
			attempt++
		}
		// 最後に確認した優先度ではなく、ストリームを開いた優先度と比較する。見張りが優先度の変更に気づいても、
		// 新しい優先度のストリームを開けないうちに、録っているストリームが切れることがあるためである。
		opened := state.openedPriority
		deleted, err := r.waitUntil(ctx, logger, assignment, state, &waitWindow{floor: floor, until: until}, opened)
		if err != nil {
			return err
		}
		if deleted {
			return r.stopDeleted(ctx, logger, state)
		}
		if state.priority.Load() != opened {
			logger.InfoContext(ctx, "the priority of the timeshift assignment changed; reopening the stream with the new priority",
				slog.Int("from", int(opened)), slog.Int("to", int(state.priority.Load())))
			attempt = 0
		}
	}
}

// sessionState は、1 つの担当で録る間の状態。
type sessionState struct {
	serviceID int64
	programs  *programTracker
	// created は、この Session で作ったチャンクの数。
	created int
	// pending は、DB に届かずに記録できなかったチャンクと番組の書き込み (#1073)。
	pending *pendingWrites
	// lastChunkEnd は、この Session で最後に閉じたチャンクの終わり。まだ閉じていなければ zero。
	lastChunkEnd time.Time
	// lastChunkStart は、この Session で最後に作ったチャンクの始まり。まだ作っていなければ zero。
	lastChunkStart time.Time
	// priority は、最後に確認した、担当の優先度 (設計書 1.6)。ストリームをこの優先度で開く。
	// 見張りの goroutine が書くので、atomic にする。
	priority atomic.Int64
	// openedPriority は、最後にストリームを開こうとした優先度か、開いているストリームをその場で変えた優先度。見張りの goroutine が、
	// 新しい優先度のストリームを開けたか、その場で変えたら進める。見張りが開けなかった優先度は入れない。
	// 読み込みのループは、見張りが止まってから読む。
	openedPriority int64
	// openedAt は、最後にストリームを開いた時刻。優先度を変えたストリームを開いたら、見張りの goroutine が進める。
	// 読み込みのループは、見張りが止まってから読む。
	openedAt time.Time
}

// unavailable は、チャンクのファイルを作れなかった理由がこの mikan にあり、ほかの mikan に回すべきかを返す (#524)。
// 録画のセグメントと同じく、まだ 1 つも作れていないか、タイムシフトのディレクトリがマウントされておらず、ほかに mikan がいるときに回す。
// 途中で作れなくなったときや、ほかに mikan がいないときは、開き直してやり直す。
func (r *Recorder) unavailable(ctx context.Context, state *sessionState, err error) bool {
	if !errors.Is(err, errChunkStorage) || (state.created > 0 && !errors.Is(err, kago.ErrPoolNotMounted)) || r.opts.Peers == nil {
		return false
	}
	n, err := r.opts.Peers(ctx)
	if err != nil {
		r.logger.WarnContext(ctx, "failed to count other mikan instances", slog.Any("error", err))

		return false
	}

	return n > 0
}

// closeStale は、落ちた mikan が残した、書きかけのチャンクと、放送中のままの番組を閉じる。
// 落ちてから今までは録れていないので、バッファの穴にする (設計書 5.7)。チャンクは、ファイルの大きさと、最後に書き込んだ時刻で閉じる。
// 番組は、サービスのチャンクの最後の終わりで閉じる。チャンクがなければ、番組の始まりで閉じる。
// 落ちた mikan の担当を取った mikan と、録る mikan のいない書きかけを閉じる破棄のジョブが使う。
// writtenBefore がゼロでなければ、それより後に書き込んだか書き終えたチャンクか、始まった番組があれば、書いている mikan がいるかもしれないので、
// 残りに触らない。閉じたチャンクか番組があれば true を返す。
func closeStale(ctx context.Context, q *sqlc.Queries, store *kago.Store, serviceID int64, writtenBefore time.Time) (bool, error) {
	inUse := func(at time.Time) bool { return !writtenBefore.IsZero() && at.After(writtenBefore) }
	closed := false
	chunks, err := q.ListOpenTimeshiftChunks(ctx, serviceID)
	if err != nil {
		return false, fmt.Errorf("failed to list the open timeshift chunks: %w", err)
	}
	for i := range chunks {
		// ファイルを読めなければ、書き込んだ時刻も分からないので、大きさ 0、書き始めた時刻で閉じる。
		size, writtenAt := int64(0), chunks[i].StartedAt
		if path, err := store.Path(kago.TimeshiftPoolID, chunks[i].Path); err == nil {
			if info, err := os.Stat(path); err == nil {
				size = info.Size()
				if info.ModTime().After(writtenAt) {
					writtenAt = info.ModTime()
				}
			}
		}
		if inUse(writtenAt) {
			return closed, nil
		}
		if _, err := q.CloseTimeshiftChunk(ctx, sqlc.CloseTimeshiftChunkParams{Size: size, EndedAt: &writtenAt, ID: chunks[i].ID}); err != nil {
			return closed, fmt.Errorf("failed to close an abandoned timeshift chunk: %w", err)
		}
		closed = true
	}

	program, err := q.GetOpenTimeshiftProgram(ctx, serviceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return closed, nil
	}
	if err != nil {
		return closed, fmt.Errorf("failed to get the timeshift program on air: %w", err)
	}
	endedAt := program.StartedAt
	lastEnd, err := q.GetLastTimeshiftChunkEnd(ctx, serviceID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return closed, fmt.Errorf("failed to get the last timeshift chunk end: %w", err)
	case lastEnd != nil && lastEnd.After(endedAt):
		endedAt = *lastEnd
	}
	// チャンクを区切った直後は、書きかけのチャンクがなくても、mikan が次のチャンクを書き始める。
	if inUse(endedAt) {
		return closed, nil
	}
	if _, err := q.EndTimeshiftProgram(ctx, sqlc.EndTimeshiftProgramParams{EndedAt: &endedAt, ServiceID: serviceID}); err != nil {
		return closed, fmt.Errorf("failed to end the stale timeshift program: %w", err)
	}

	return true, nil
}

// stopDeleted は、neko が担当の行を消したので、放送中の番組を閉じて録るのをやめる。録る mikan がいなくなる。
// 番組は、録れていた最後の時刻 (最後に閉じたチャンクの終わり) で閉じる。ストリームが切れて開き直せない間に消えたとき、
// 今で閉じると、録れていない時間まで番組に含め、再生の長さが延びるためである (#1414)。書いていたチャンクは、ここに来る前に、
// 今で閉じてある。この Session でチャンクを書いていなければ、落ちた mikan の後始末と同じく、サービスのチャンクの最後の終わりで閉じる。
func (r *Recorder) stopDeleted(ctx context.Context, logger *slog.Logger, state *sessionState) error {
	logger.InfoContext(ctx, "the timeshift assignment was deleted; stopping")
	if state.lastChunkEnd.IsZero() {
		state.programs.endAtLastChunk(ctx)
	} else {
		state.programs.end(ctx, state.lastChunkEnd)
	}

	return nil
}

// waitWindow は、ストリームを開き直すまで待つ時間の幅。
type waitWindow struct {
	// floor は、優先度が変わっても、これより前には開き直さない時刻。
	floor time.Time
	// until は、優先度が変わらなければ、開き直す時刻。floor より前にはしない。
	until time.Time
}

// waitUntil は、時計が window.until になるまで待つ。その間に担当の行が消えたら true を返す。ctx が終わったら、その原因を返す。
// 担当の優先度が、ストリームを開いた優先度 opened と違えば、until を待たずに、window.floor になったら返る。
// 新しい優先度なら、チューナーを確保できるかもしれないためである (#2664)。
// 待つ間も、DB に届かずに記録できなかった書き込み (pending) を、届くようになったら書く。
func (r *Recorder) waitUntil(
	ctx context.Context, logger *slog.Logger, assignment *recording.Assignment, state *sessionState, window *waitWindow, opened int64,
) (bool, error) {
	ticker := time.NewTicker(r.opts.Tick)
	defer ticker.Stop()
	for r.clock.Now().Before(window.until) {
		select {
		case <-ctx.Done():
			return false, context.Cause(ctx)
		case <-ticker.C:
		}
		r.flushPending(ctx, logger, state.pending)
		if r.deleted(ctx, assignment, state) {
			return true, nil
		}
		if state.priority.Load() != opened && !r.clock.Now().Before(window.floor) {
			return false, nil
		}
	}

	return false, nil
}

// deleted は、担当の行が DB から消えたかどうかを返す。確認できなければ、消えていないとみなす。
// 残っていれば、担当の今の優先度を state に記録する。確認できなければ、前に確認した優先度のままにする。
// DB への問い合わせが詰まっても、見張りを止めないよう、databaseTimeout で打ち切る (#1073)。
// DB に届かないことのログは、届かなくなったときに 1 度だけ出す。DB が止まっている間も録り続けるので、毎回出すとあふれる。
func (r *Recorder) deleted(ctx context.Context, assignment *recording.Assignment, state *sessionState) bool {
	pending := state.pending
	checkCtx, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	priority, err := sqlc.New(r.pool).GetTimeshiftAssignmentPriority(checkCtx, assignment.ID)
	deleted := errors.Is(err, pgx.ErrNoRows)
	if deleted {
		err = nil
	}
	switch {
	case err != nil && ctx.Err() != nil:
		return false
	case err != nil && database.IsUnavailable(err):
		if !pending.unreachable.Swap(true) {
			r.logger.WarnContext(ctx, "failed to check the timeshift assignment", slog.Any("error", err))
		}

		return false
	case err != nil:
		r.logger.WarnContext(ctx, "failed to check the timeshift assignment", slog.Any("error", err))

		return false
	}
	if pending.unreachable.Swap(false) {
		r.logger.InfoContext(ctx, "checked the timeshift assignment again")
	}
	if !deleted {
		state.priority.Store(int64(priority))
	}

	return deleted
}

// recordStream は、サービスストリームを、優先度 priority で開き、切れるまでチャンクに書く。
// 担当の行が消えて止めたなら true を返す。書くのをやめた理由のエラーも返す。優先度が priority から変わって止めたなら errReprioritized を返す。
func (r *Recorder) recordStream(
	ctx context.Context, logger *slog.Logger, assignment *recording.Assignment, state *sessionState, priority int64,
) (bool, error) {
	assignment.MarkOpening()
	stream, err := r.tuner.OpenServiceStream(ctx, assignment.ServiceID, &tunerserver.StreamOptions{Decode: true, Priority: int(priority)})
	if err != nil {
		if ctx.Err() == nil {
			logger.WarnContext(ctx, "failed to open the service stream; retrying", slog.Any("error", err))
		}

		return false, err
	}
	// 引き継ぎ待ちの古い mikan は、ストリームを開いたことを見て、自分のストリームを閉じる (設計書 5.4)。
	// DB への接続が応答のないまま詰まっても、開いたストリームを読み始められるよう、databaseTimeout で打ち切る。
	markCtx, cancel := context.WithTimeout(ctx, databaseTimeout)
	err = sqlc.New(r.pool).MarkTimeshiftStreamOpened(markCtx, sqlc.MarkTimeshiftStreamOpenedParams{
		Generation: assignment.Generation, Now: r.clock.Now(), ID: assignment.ID,
	})
	cancel()
	if err != nil {
		logger.WarnContext(ctx, "failed to record that the stream was opened", slog.Any("error", err))
	}

	// ctx が終わるか、担当の行が消えるか、優先度を変えたストリームへつなぎ替えられなかったら、ストリームを閉じて、読み込みを止める。
	spliced := tssplice.New(stream, nil)
	var deleted, reprioritized atomic.Bool
	watchCtx, stopWatch := context.WithCancel(ctx)
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		// 別の goroutine なので、Session の recover では拾えない。拾ったら、ストリームを閉じて、開き直させる。
		defer func() {
			if v := recover(); v != nil {
				logger.ErrorContext(ctx, "the timeshift assignment watcher panicked", slog.Any("panic", v), slog.String("stack", string(debug.Stack())))
				_ = spliced.Close()
			}
		}()
		r.watch(watchCtx, logger, assignment, &watchStreams{spliced: spliced, current: stream}, &watchResult{deleted: &deleted, reprioritized: &reprioritized}, state, priority)
	}()
	// copyChunks が panic しても、見張りとストリームを残さないよう、defer でも止める。
	stop := sync.OnceFunc(func() {
		stopWatch()
		<-watchDone
		_ = spliced.Close()
	})
	defer stop()
	err = r.copyChunks(ctx, logger, spliced, state)
	stop()
	switch {
	case ctx.Err() != nil || deleted.Load():
	case reprioritized.Load() || errors.Is(err, tssplice.ErrFailed):
		logger.WarnContext(ctx, "failed to splice the timeshift stream with the new priority; reopening the stream",
			slog.Int("from", int(priority)), slog.Int("to", int(state.priority.Load())), slog.Any("error", err))

		return false, errReprioritized
	default:
		logger.WarnContext(ctx, "the timeshift stream was interrupted; reconnecting", slog.Any("error", err))
	}

	return deleted.Load(), err
}

// watchResult は、見張りがストリームを閉じた理由。
type watchResult struct {
	// deleted は、担当の行が消えたこと。
	deleted *atomic.Bool
	// reprioritized は、担当の優先度が変わったが、新しい優先度のストリームへ SpliceTimeout のうちにつなぎ替えられなかったこと。
	reprioritized *atomic.Bool
}

// watchStreams は、見張りが扱うストリーム。
type watchStreams struct {
	// spliced は、読み込みのループが読むストリーム。
	spliced *tssplice.Splicer
	// current は、spliced が最後につなぎ替えたか、つなぎ替えようとしているストリーム。優先度をその場で変えるときに使う。
	current io.ReadCloser
}

// watch は、ctx が終わるか、担当の行が消えるまで待ち、ストリームを閉じる。閉じた理由を result に立てる。
// 担当の優先度が、開いたストリームのものから変わったら、ストリームの優先度を開き直さずに変える (tunerserver.StreamPrioritizer、#2753)。
// 変えられなければ、新しい優先度でストリームを開き、spliced につなぎ替えさせる (#2664)。
// 開くストリームは ctx で開く。読み込みが止まって見張りを止めるときに、開くのを待たずに抜けるためである。つなぎ替えた後のストリームも、
// 見張りを止めるときに閉じるので、ctx で開いてよい。開けなければ、次の確認で開き直す。開けないことのログは、優先度が変わるごとに 1 度だけ出す。
// SpliceTimeout のうちにつなぎ替えられなければ、ストリームを閉じ、result.reprioritized を立てる。
// 待つ間に、DB に届かずに記録できなかった書き込み (pending) を、届くようになったら書く。読み込みのループを DB で待たせないため。
func (r *Recorder) watch(
	ctx context.Context, logger *slog.Logger, assignment *recording.Assignment, streams *watchStreams, result *watchResult,
	state *sessionState, opened int64,
) {
	spliced := streams.spliced
	ticker := time.NewTicker(r.opts.Tick)
	defer ticker.Stop()
	var offeredAt time.Time
	// failedFor は、開けないことのログを出した優先度。
	failedFor := opened
	for {
		select {
		case <-ctx.Done():
			_ = spliced.Close()

			return
		case <-ticker.C:
		}
		r.flushPending(ctx, logger, state.pending)
		if r.deleted(ctx, assignment, state) {
			result.deleted.Store(true)
			_ = spliced.Close()

			return
		}
		if spliced.Pending() {
			if !r.clock.Now().Before(offeredAt.Add(r.opts.SpliceTimeout)) {
				result.reprioritized.Store(true)
				_ = spliced.Close()

				return
			}

			continue
		}
		priority := state.priority.Load()
		if priority == opened {
			continue
		}
		// ストリームを開き直さないので、開いた時刻 (開き直す間隔を数える起点) は進めない。
		if prioritizer, ok := streams.current.(tunerserver.StreamPrioritizer); ok {
			err := prioritizer.SetPriority(ctx, int(priority))
			if err == nil {
				logger.InfoContext(ctx, "the priority of the timeshift assignment changed; changed the priority of the stream in place",
					slog.Int("from", int(opened)), slog.Int("to", int(priority)))
				opened = priority
				state.openedPriority = priority

				continue
			}
			if !errors.Is(err, tunerserver.ErrPriorityChangeUnsupported) && ctx.Err() == nil {
				logger.WarnContext(ctx, "failed to change the priority of the stream in place; splicing a stream with the new priority", slog.Any("error", err))
			}
		}
		// 開いた時刻は、開き始めた時刻にする。録り始めのストリームと同じく、開き直す間隔をここから数える。
		openedAt := r.clock.Now()
		stream, err := r.tuner.OpenServiceStream(ctx, assignment.ServiceID, &tunerserver.StreamOptions{Decode: true, Priority: int(priority)})
		if err != nil {
			if ctx.Err() == nil && failedFor != priority {
				failedFor = priority
				logger.WarnContext(ctx, "failed to open the stream with the new priority; retrying", slog.Any("error", err))
			}

			continue
		}
		logger.InfoContext(ctx, "the priority of the timeshift assignment changed; splicing a stream with the new priority",
			slog.Int("from", int(opened)), slog.Int("to", int(priority)))
		spliced.Offer(stream)
		streams.current = stream
		opened, offeredAt = priority, openedAt
		state.openedPriority, state.openedAt = priority, openedAt
	}
}

// copyChunks は、ストリームが切れるまで、チャンクに書く。ChunkDuration ごとに、TS パケットの区切りでチャンクを閉じて次を始める。
// チャンクは、データが届いてから作る。開いてすぐ切れ続けても、空のチャンクを作らない。返る前に、書いているチャンクを閉じる。
func (r *Recorder) copyChunks(ctx context.Context, logger *slog.Logger, stream io.Reader, state *sessionState) error {
	var current *chunk
	defer func() {
		if current != nil {
			endedAt := r.clock.Now()
			if r.closeChunk(context.WithoutCancel(ctx), logger, state.pending, current, endedAt) {
				state.lastChunkEnd = endedAt
			}
		}
	}()
	buf := make([]byte, readPackets*ts.PacketSize)
	// carried は、前の読み込みの終わりで途切れた、パケットの前半の長さ。buf の先頭に置いておく。
	carried := 0
	for {
		n, readErr := stream.Read(buf[carried:])
		data := buf[:carried+n]
		whole := len(data) - len(data)%ts.PacketSize
		if whole > 0 {
			var err error
			if current, err = r.writePackets(ctx, logger, state, current, data[:whole]); err != nil {
				return err
			}
			state.programs.observe(ctx, current.analyzer, r.clock.Now())
		}
		carried = copy(buf, data[whole:])
		if readErr != nil {
			return readErr
		}
	}
}

// writePackets は、TS パケットの区切りで揃えた packets を、チャンクに書き、書いたチャンクを返す。
// 書いているチャンクが ChunkDuration に達していれば、閉じて次を始める。current が nil なら、新しく始める。
// 書けなければ、書いていたチャンクを nil にせずに返すので、呼び出し元が閉じる。
func (r *Recorder) writePackets(ctx context.Context, logger *slog.Logger, state *sessionState, current *chunk, packets []byte) (*chunk, error) {
	now := r.clock.Now()
	if current != nil && now.Sub(current.startedAt) >= r.opts.ChunkDuration {
		// ctx が終わっても、書き終えたチャンクを閉じずに残さない。
		if r.closeChunk(context.WithoutCancel(ctx), logger, state.pending, current, now) {
			state.lastChunkEnd = now
		}
		current = nil
	}
	if current == nil {
		c, err := r.createChunk(ctx, logger, state.pending, state.serviceID, now)
		if err != nil {
			return nil, err
		}
		current = c
		state.created++
		state.lastChunkStart = now
	}

	return current, current.write(packets)
}

// chunk は、書いているチャンクのファイルと、そのインデックス。
type chunk struct {
	id        uuid.UUID
	rel       string
	file      *os.File
	indexFile *os.File
	analyzer  *ts.Analyzer
	startedAt time.Time
	size      int64

	// mu は、closed と discarded を守る。チャンクを閉じるのは読み込みのループ、記録を破棄するのは見張りの goroutine である。
	mu sync.Mutex
	// closed は、ファイルとインデックスを閉じたかどうか。discarded は、作った記録を書かずに破棄したかどうか。
	// 両方が立ったら、DB に記録のないチャンクのファイルとインデックスを消す。開いているうちに消すと、Windows では消せず、
	// NFS ではインデックスのディレクトリが消えないので、閉じてから消す (#1722)。
	closed, discarded bool
}

// markClosed は、ファイルとインデックスを閉じたことを記録し、作った記録を破棄していたら true を返す。
func (c *chunk) markClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true

	return c.discarded
}

// markDiscarded は、作った記録を破棄したことを記録し、もう閉じていたら true を返す。
func (c *chunk) markDiscarded() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.discarded = true

	return c.closed
}

// removeUnrecorded は、DB に記録のないチャンクのファイルとインデックスを消す。記録を破棄したチャンク (#1722) と、記録に失敗したチャンク (#2311) が当たる。
// 残すと、破棄のジョブが unrecordedAfter を待ってから消すまで、ディスクを使い続ける。インデックスは、破棄のジョブも消さない。
func (r *Recorder) removeUnrecorded(ctx context.Context, logger *slog.Logger, c *chunk) {
	if err := r.store.Remove(kago.TimeshiftPoolID, c.rel, c.id); err != nil {
		logger.WarnContext(ctx, "failed to remove the timeshift chunk that has no record", slog.String("path", c.rel), slog.Any("error", err))
	}
}

// createChunk は、タイムシフトのディレクトリの、サービスのディレクトリにチャンクのファイルを作り、インデックスを作って、DB に記録する。
// ファイル名は、チャンクの開始の UTC にする。
// DB に届かなければ、ファイルは残して書き続け、記録は pending に積んで後から書く (#1073)。
func (r *Recorder) createChunk(ctx context.Context, logger *slog.Logger, pending *pendingWrites, serviceID int64, now time.Time) (*chunk, error) {
	file, rel, err := r.store.Create(kago.TimeshiftPoolID, strconv.FormatInt(serviceID, 10), now.UTC().Format(chunkTimeLayout)+chunkExt)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errChunkStorage, err)
	}
	// インデックスは、データディレクトリの、チャンクの ID のディレクトリに置く。作れなくても、録り続ける。
	chunkID := id.New()
	analyzer, indexFile, indexErr := recording.CreateIndex(
		r.store, chunkID, r.logos.Observe, r.lineups.Observe, r.terrestrial.Observe, r.activities.Observe,
	)
	if indexErr != nil {
		logger.WarnContext(ctx, "failed to create the index; recording without it", slog.String("path", rel), slog.Any("error", indexErr))
	}
	c := &chunk{
		id: chunkID, rel: rel, file: file, indexFile: indexFile, analyzer: analyzer, startedAt: now, size: 0,
		mu: sync.Mutex{}, closed: false, discarded: false,
	}
	params := sqlc.InsertTimeshiftChunkParams{ID: chunkID, ServiceID: serviceID, Path: rel, Size: 0, StartedAt: now, Now: now}
	err = r.writeOrDefer(ctx, logger, pending, func(ctx context.Context, q *sqlc.Queries) error {
		return q.InsertTimeshiftChunk(ctx, params)
	}, func() {
		// 記録を書かずに破棄したら、チャンクを閉じてから消す。もう閉じていれば、ここで消す (#1722)。
		if c.markDiscarded() {
			r.removeUnrecorded(ctx, logger, c)
		}
	})
	if err != nil {
		_ = c.file.Close()
		if c.indexFile != nil {
			_ = c.indexFile.Close()
		}
		// DB に記録のないチャンクのファイルは、破棄のジョブが unrecordedAfter を待ってから消すので、インデックスとともに先に消しておく (#2311)。
		r.removeUnrecorded(ctx, logger, c)

		return nil, fmt.Errorf("failed to save the timeshift chunk: %w", err)
	}

	return c, nil
}

// write は、チャンクのファイルとパーサーに p を書く。
func (c *chunk) write(p []byte) error {
	n, err := c.file.Write(p)
	c.size += int64(n)
	if err != nil {
		return fmt.Errorf("failed to write the timeshift chunk: %w", err)
	}
	// パーサーは、エラーを返さない。インデックスの書き込みのエラーは、パーサーの中に残る。
	_, _ = c.analyzer.Write(p)

	return nil
}

// closeChunk は、チャンクのファイルとインデックスを書き終え、DB に大きさと終わりの時刻を記録する。
// 閉じられなくても、次のチャンクに書き続けるので、ログに残すだけにする。
// 作った記録を破棄していたチャンクは、記録せずにファイルとインデックスを消し、false を返す。録れた最後の時刻にはしない (#1722)。
func (r *Recorder) closeChunk(ctx context.Context, logger *slog.Logger, pending *pendingWrites, c *chunk, endedAt time.Time) bool {
	errs := []error{}
	if err := c.file.Sync(); err != nil {
		errs = append(errs, fmt.Errorf("failed to sync the timeshift chunk: %w", err))
	}
	if err := c.file.Close(); err != nil {
		errs = append(errs, fmt.Errorf("failed to close the timeshift chunk: %w", err))
	}
	if c.indexFile != nil {
		if err := c.indexFile.Sync(); err != nil {
			errs = append(errs, fmt.Errorf("failed to sync the index file: %w", err))
		}
		if err := c.indexFile.Close(); err != nil {
			errs = append(errs, fmt.Errorf("failed to close the index file: %w", err))
		}
	}
	if c.markClosed() {
		r.removeUnrecorded(ctx, logger, c)

		return false
	}
	params := sqlc.CloseTimeshiftChunkParams{Size: c.size, EndedAt: &endedAt, ID: c.id}
	err := r.writeOrDefer(ctx, logger, pending, func(ctx context.Context, q *sqlc.Queries) error {
		_, err := q.CloseTimeshiftChunk(ctx, params)

		return err
	}, nil)
	if err != nil {
		errs = append(errs, fmt.Errorf("failed to save the timeshift chunk size: %w", err))
	}
	// DB に届かない間は、ロゴは書かずにバッファしておく。
	if !pending.waiting() {
		logoCtx, cancel := context.WithTimeout(ctx, databaseTimeout)
		r.logos.Flush(logoCtx, sqlc.New(r.pool))
		r.lineups.Flush(logoCtx, sqlc.New(r.pool))
		r.terrestrial.Flush(logoCtx, sqlc.New(r.pool))
		r.activities.Flush(logoCtx, sqlc.New(r.pool))
		cancel()
	}
	if err := errors.Join(errs...); err != nil {
		logger.WarnContext(ctx, "failed to close the timeshift chunk", slog.String("chunk_id", c.id.String()), slog.Any("error", err))
	}

	return true
}

// programTracker は、EIT[p/f] の放送中の番組を追い、替わった時刻を timeshift_programs に記録する。
// チャンクを替えるたびと、つなぎ直すたびにパーサーは替わるので、放送中の番組は、ここで持ち続ける。
type programTracker struct {
	recorder  *Recorder
	logger    *slog.Logger
	serviceID int64
	// sid は、EIT[p/f] の service_id。ok が false なら、サービスの ID が EIT の範囲に収まらないので、追わない。
	sid uint16
	ok  bool
	// current は、放送中として記録している番組の eventId。まだなければ nil。
	current *uint16
	// pending は、DB に届かずに記録できなかった書き込み。番組の切り替わりも、届くようになってから書く (#1073)。
	pending *pendingWrites
}

// newProgramTracker は、programTracker を返す。放送中として記録している番組があれば、その続きから追う。
// 引き継いだ mikan が、同じ番組を 2 つの行に分けないようにする。
func (r *Recorder) newProgramTracker(ctx context.Context, logger *slog.Logger, serviceID int64, pending *pendingWrites) (*programTracker, error) {
	sid, ok := ts.BroadcastServiceID(serviceID)
	t := &programTracker{recorder: r, logger: logger, serviceID: serviceID, sid: sid, ok: ok, current: nil, pending: pending}
	dbCtx, cancel := context.WithTimeout(ctx, databaseTimeout)
	defer cancel()
	program, err := sqlc.New(r.pool).GetOpenTimeshiftProgram(dbCtx, serviceID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return nil, fmt.Errorf("failed to get the timeshift program on air: %w", err)
	case program.EventID >= 0 && program.EventID <= 0xFFFF:
		t.current = new(uint16(program.EventID))
	}

	return t, nil
}

// observe は、パーサーの EIT[p/f] の放送中の番組が替わっていたら、前の番組を now で閉じ、新しい番組を now から始める。
// 番組名は programs から引き、なければ空にする。記録できなくても、録り続ける。
func (t *programTracker) observe(ctx context.Context, analyzer *ts.Analyzer, now time.Time) {
	if !t.ok {
		return
	}
	pf := analyzer.PresentFollowing(t.sid)
	if pf == nil || pf.Present == nil || (t.current != nil && *t.current == *pf.Present) {
		return
	}
	// 記録できなくても、同じ番組で何度もやり直さないよう、替わったものとする。DB に届かなければ、届いてから書く。
	t.current = new(*pf.Present)
	eventID := int64(*pf.Present)
	err := t.recorder.writeOrDefer(ctx, t.logger, t.pending, func(ctx context.Context, q *sqlc.Queries) error {
		// DB に届かないときだけ、やめて後から書き直す。ほかのエラーは、今までどおりログに残して進める。
		if _, err := q.EndTimeshiftProgram(ctx, sqlc.EndTimeshiftProgramParams{EndedAt: &now, ServiceID: t.serviceID}); database.IsUnavailable(err) {
			return fmt.Errorf("failed to end the timeshift program: %w", err)
		} else if err != nil {
			t.logger.WarnContext(ctx, "failed to end the timeshift program", slog.Any("error", err))
		}
		name := ""
		program, err := q.GetProgramForReservation(ctx, sqlc.GetProgramForReservationParams{ServiceID: t.serviceID, EventID: eventID})
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case database.IsUnavailable(err):
			return fmt.Errorf("failed to get the program name: %w", err)
		case err != nil:
			t.logger.WarnContext(ctx, "failed to get the program name", slog.Any("error", err))
		default:
			name = program.Name
		}
		err = q.StartTimeshiftProgram(ctx, sqlc.StartTimeshiftProgramParams{ServiceID: t.serviceID, StartedAt: now, EventID: eventID, Name: name})
		if err != nil {
			return fmt.Errorf("failed to record the timeshift program: %w", err)
		}

		return nil
	}, nil)
	if err != nil {
		t.logger.WarnContext(ctx, "failed to record the timeshift program", slog.Any("error", err))
	}
}

// endAtLastChunk は、放送中として記録している番組を、サービスのチャンクの最後の終わりで閉じる。DB に届かなければ、後から書く。
func (t *programTracker) endAtLastChunk(ctx context.Context) {
	err := t.recorder.writeOrDefer(ctx, t.logger, t.pending, func(ctx context.Context, q *sqlc.Queries) error {
		_, err := q.EndTimeshiftProgramAtLastChunk(ctx, t.serviceID)

		return err
	}, nil)
	if err != nil {
		t.logger.WarnContext(ctx, "failed to end the timeshift program", slog.Any("error", err))
	}
}

// end は、放送中として記録している番組を now で閉じる。DB に届かなければ、後から書く。
// 積んだ番組の始まりより先に閉じないよう、積んだ書き込みが残っていれば、その後ろに積む。
func (t *programTracker) end(ctx context.Context, now time.Time) {
	err := t.recorder.writeOrDefer(ctx, t.logger, t.pending, func(ctx context.Context, q *sqlc.Queries) error {
		_, err := q.EndTimeshiftProgram(ctx, sqlc.EndTimeshiftProgramParams{EndedAt: &now, ServiceID: t.serviceID})

		return err
	}, nil)
	if err != nil {
		t.logger.WarnContext(ctx, "failed to end the timeshift program", slog.Any("error", err))
	}
}
