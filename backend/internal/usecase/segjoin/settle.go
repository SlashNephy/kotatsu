package segjoin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
)

// errBusy は、録画ファイルをほかのジョブが読んでいるか、つないでいる途中で、名前を確定できないことを表す。
var errBusy = errors.New("the recording files are in use")

// settleUndoTimeout は、名前を確定できなかったときに、移したファイルを元に戻すまでの時間の上限。
const settleUndoTimeout = 30 * time.Second

// SettleArgs は、録画のセグメントの名前を確定させる (kago.PartSuffix を外す) ジョブの引数 (設計書 5.2、#2449)。
// 録画を終えた mikan が確定できなかったときと、失敗にした録画のために、録画の完了、中止、失敗のイベントで投入する。
type SettleArgs struct {
	RecordingID uuid.UUID `json:"recordingId"`
}

var _ river.JobArgsWithInsertOpts = new(SettleArgs)

func (SettleArgs) Kind() string { return "recording_settle" }

func (SettleArgs) InsertOpts() river.InsertOpts {
	// 回数を使い切っても、名前が確定していなければ、定期ジョブ (SweepWorker) が投入し直す。
	return river.InsertOpts{Queue: jobs.QueueMedia, MaxAttempts: settleMaxAttempts, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

// SettleWorker は、録画のセグメントの名前を確定させる。
type SettleWorker struct {
	river.WorkerDefaults[SettleArgs]

	pool   txBeginner
	conns  connAcquirer
	store  *kago.Store
	logger *slog.Logger
}

var _ river.Worker[SettleArgs] = new(SettleWorker)

// NewSettleWorker は SettleWorker を返す。
func NewSettleWorker(db interface {
	txBeginner
	connAcquirer
}, store *kago.Store, logger *slog.Logger,
) *SettleWorker {
	return &SettleWorker{WorkerDefaults: river.WorkerDefaults[SettleArgs]{}, pool: db, conns: db, store: store, logger: logger}
}

func (w *SettleWorker) Timeout(*river.Job[SettleArgs]) time.Duration {
	return finalizeTimeout
}

// Work は、録画ごとの advisory lock を取ってから、名前を確定させる。ほかのジョブが録画ファイルを読んでいる間と、
// つないでいる途中は、後でやり直す。つなぐときは、つないだファイルへの置き換えのジョブが確定させる。
func (w *SettleWorker) Work(ctx context.Context, job *river.Job[SettleArgs]) error {
	conn, err := w.conns.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("failed to acquire a connection: %w", err)
	}
	defer conn.Release()
	key := job.Args.RecordingID.String()
	locked, err := sqlc.New(conn).TryLockRecordingJoin(ctx, key)
	if err != nil {
		return fmt.Errorf("failed to lock the recording: %w", err)
	}
	if !locked {
		return river.JobSnooze(finalizeLockedSnooze)
	}
	defer func() {
		if _, err := sqlc.New(conn).UnlockRecordingJoin(context.WithoutCancel(ctx), key); err != nil {
			// 接続を閉じれば、ロックも外れる。
			_ = conn.Conn().Close(context.WithoutCancel(ctx))
		}
	}()
	pending, err := FinalizePending(ctx, conn, job.Args.RecordingID)
	if err != nil {
		return err
	}
	if pending {
		return river.JobSnooze(finalizeLockedSnooze)
	}
	err = settle(ctx, w.pool, w.store, w.logger, job.Args.RecordingID)
	if errors.Is(err, kago.ErrPoolNotMounted) {
		return river.JobSnooze(unmountedSnooze)
	}

	return err
}

// Settlement は、名前を確定させて移したファイルの記録。確定させたトランザクションの結果を Conclude に渡し、失敗していれば元の名前に戻す。
type Settlement struct {
	store *kago.Store
	moved []*settled
}

// settled は、名前を確定させて移したファイル。
type settled struct {
	fileID   uuid.UUID
	poolID   string
	from, to string
}

// SettleInTx は、トランザクション tx の中で、録画 recordingID のセグメントの名前から kago.PartSuffix を外し、記録のパスを書き換える
// (設計書 5.2、#2449)。録画ファイルを読むジョブと同じ録画ごとのロックを、トランザクションの終わりまで取る。取れないときと、
// つなぐ途中で、つないだファイルへの置き換えが終わっていないときは、何も移さずにエラーを返す。置き換えのジョブか、
// 確定させるジョブ (SettleArgs) が確定させる。名前を確定させるファイルが見つからなければ、ログに残して飛ばす。
// エラーを返しても、それまでに移したファイルは Settlement に残すので、tx の結果を Conclude に渡す。
func SettleInTx(ctx context.Context, tx pgx.Tx, store *kago.Store, logger *slog.Logger, recordingID uuid.UUID) (*Settlement, error) {
	settlement := &Settlement{store: store, moved: []*settled{}}
	locked, err := sqlc.New(tx).TryLockRecordingJoinXact(ctx, recordingID.String())
	if err != nil {
		return settlement, fmt.Errorf("failed to lock the recording: %w", err)
	}
	if !locked {
		return settlement, errBusy
	}
	pending, err := FinalizePending(ctx, tx, recordingID)
	if err != nil {
		return settlement, err
	}
	if pending {
		return settlement, errBusy
	}

	return settlement, settlement.settle(ctx, tx, logger, recordingID)
}

// settle は、録画ごとのロックを取らずに、SettleInTx と同じく名前を確定させる。ロックは、呼ぶ側が持つ。
// 確定できなければ、移したファイルを元に戻す。
func settle(ctx context.Context, pool txBeginner, store *kago.Store, logger *slog.Logger, recordingID uuid.UUID) error {
	settlement := &Settlement{store: store, moved: []*settled{}}
	err := database.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return settlement.settle(ctx, tx, logger, recordingID)
	})
	if len(settlement.moved) > 0 {
		moved := settlement.moved[0]
		err = database.ResolveCommit(ctx, database.ResolveCommitTimeout, err, func(ctx context.Context) (bool, error) {
			return PathCommitted(ctx, pool, moved.fileID, moved.to)
		})
	}
	settlement.Conclude(ctx, logger, err)

	return err
}

// Conclude は、名前を確定させたトランザクションの結果 err (database.ResolveCommit が返したもの) を受け取り、
// 確定していなければ、移したファイルを元の名前に戻す。
//
// 確定したかどうかが分からないまま (database.CommitUnknownError) なら、戻さずに残す (#2968)。確定しているのに戻すと、
// 記録は確定した名前なのに、ファイルは元の名前になり、録画を開けなくなる。確定していなければ、次に確定させるときに、
// 移した先のファイルを見つけて記録を合わせる (adopt)。
func (s *Settlement) Conclude(ctx context.Context, logger *slog.Logger, err error) {
	if err == nil || s == nil || len(s.moved) == 0 {
		return
	}
	if _, unknown := errors.AsType[*database.CommitUnknownError](err); unknown {
		logger.ErrorContext(ctx, "failed to check whether the recording file names were settled; keeping the settled names", slog.Any("error", err))

		return
	}
	s.undo(ctx, logger)
}

// PathCommitted は、ファイル fileID の記録のパスが path になっているかどうかを返す。記録がなければ false を返す。
// 書き換えたトランザクションがまだ終わっていなければ、終わるのを待つ。
func PathCommitted(ctx context.Context, db txBeginner, fileID uuid.UUID, path string) (bool, error) {
	recorded := ""
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var err error
		recorded, err = sqlc.New(tx).LockRecordingFilePath(ctx, fileID)

		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to read the path of the recording file: %w", err)
	}

	return recorded == path, nil
}

// undo は、記録を書き換えられなかったファイルを、元の名前に戻す。戻せなければ、ログに残す。
func (s *Settlement) undo(ctx context.Context, logger *slog.Logger) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleUndoTimeout)
	defer cancel()
	for _, file := range s.moved {
		if err := s.store.Restore(file.poolID, file.to, file.from); err != nil {
			logger.ErrorContext(ctx, "failed to restore a recording file after failing to settle it",
				slog.String("from", file.to), slog.String("to", file.from), slog.Any("error", err))
		}
	}
	s.moved = []*settled{}
}

// settle は、録画のセグメントの名前を確定させて、記録を書き換える。
func (s *Settlement) settle(ctx context.Context, tx pgx.Tx, logger *slog.Logger, recordingID uuid.UUID) error {
	q := sqlc.New(tx)
	files, err := q.ListRecordingFiles(ctx, recordingID)
	if err != nil {
		return fmt.Errorf("failed to list the recording files: %w", err)
	}
	for i := range files {
		file := &files[i]
		if file.Kind != kindSegment || !kago.IsPart(file.Path) {
			continue
		}
		to, err := s.store.Settle(file.PoolID, file.Path)
		if errors.Is(err, os.ErrNotExist) {
			// プールのディレクトリごと見えないだけなら、飛ばさずに、マウントされるのを待つ。
			if err := s.store.CheckMounted(file.PoolID); err != nil {
				return err
			}
			adopted, err := s.adopt(ctx, q, logger, file)
			if err != nil {
				return err
			}
			if adopted {
				continue
			}
			logger.WarnContext(ctx, "the recording file to settle was not found",
				slog.String("recording_id", recordingID.String()), slog.String("path", file.Path))

			continue
		}
		if err != nil {
			return err
		}
		s.moved = append(s.moved, &settled{fileID: file.ID, poolID: file.PoolID, from: file.Path, to: to})
		if err := q.SetRecordingFilePath(ctx, sqlc.SetRecordingFilePathParams{Path: to, ID: file.ID}); err != nil {
			return fmt.Errorf("failed to record the settled path: %w", err)
		}
	}

	return nil
}

// adopt は、ファイル file が記録のパスになく、確定した名前にあれば (adoptable)、記録をその名前に合わせ、合わせたかどうかを返す。
func (s *Settlement) adopt(ctx context.Context, q *sqlc.Queries, logger *slog.Logger, file *sqlc.RecordingFile) (bool, error) {
	ok, err := adoptable(ctx, q, s.store, file)
	if err != nil || !ok {
		return false, err
	}
	to := kago.TrimPart(file.Path)
	if err := q.SetRecordingFilePath(ctx, sqlc.SetRecordingFilePathParams{Path: to, ID: file.ID}); err != nil {
		return false, fmt.Errorf("failed to record the settled path: %w", err)
	}
	logger.InfoContext(ctx, "matched the record to the recording file already settled",
		slog.String("recording_id", file.RecordingID.String()), slog.String("path", to))

	return true, nil
}

// adoptable は、記録のパスにないファイル file が、確定した名前にあるかどうかを返す。
// 名前を移した後、記録を書き換える前に mikan が落ちるか、確定したかどうかを確認できないと、この状態で残る (#2968)。
// ほかの録画のファイルを取らないよう、どの記録も使っていない名前で、書き終えたときの大きさと同じファイルだけを、そのファイルとみなす。
func adoptable(ctx context.Context, q *sqlc.Queries, store *kago.Store, file *sqlc.RecordingFile) (bool, error) {
	to := kago.TrimPart(file.Path)
	info, err := store.Stat(file.PoolID, to)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to look for the settled file: %w", err)
	}
	if file.Size == 0 || info.Size() != file.Size {
		return false, nil
	}
	_, err = q.GetRecordingFileOwner(ctx, sqlc.GetRecordingFileOwnerParams{PoolID: file.PoolID, Path: to})
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("failed to look up the owner of the settled file: %w", err)
	}

	return true, nil
}

// SettlePending は、録画ファイル files に、これから名前を確定させるセグメントがあるかどうかを返す (設計書 5.2)。
// 確定させると、連番が付いて名前が変わることもあるので、セグメントの名前からほかのファイルの名前を作るジョブは、録画ごとのロックを
// 取ったあとでこれを確認し、あれば後でやり直す。確定させるジョブが残っていなければ、定期ジョブ (SweepWorker) が投入する。
// ファイルが見つからないセグメントは、確定させるジョブが飛ばして .part のまま残すので、いつまでも待たないよう、数えない。
// マウントされていないプールのセグメントも、マウントされるまで確定しないので、数えない。
func SettlePending(ctx context.Context, db sqlc.DBTX, store *kago.Store, files []sqlc.RecordingFile) (bool, error) {
	for i := range files {
		file := &files[i]
		if file.Kind != kindSegment || !kago.IsPart(file.Path) {
			continue
		}
		pending, err := store.Exists(file.PoolID, file.Path)
		if err == nil && !pending {
			pending, err = adoptable(ctx, sqlc.New(db), store, file)
		}
		if err != nil && !errors.Is(err, kago.ErrPoolNotMounted) {
			return false, fmt.Errorf("failed to check whether the recording file is settled: %w", err)
		}
		if pending {
			return true, nil
		}
	}

	return false, nil
}

const (
	// settleMaxAttempts は、名前を確定させるジョブを試す回数。
	settleMaxAttempts = 25
	// SweepInterval は、名前が確定しないまま残った録画を探す間隔。
	SweepInterval = time.Hour
	// sweepAfter は、録画を終えてから、名前が確定しないまま残ったとみなすまでの時間。録画の完了のイベントを配信して、
	// つなぐジョブか確定させるジョブを投入するまでの間に、先に確定させないようにする。
	sweepAfter = time.Hour
	// sweepLimit は、1 回に確定させるジョブを投入する録画の数の上限。
	sweepLimit = 100
)

// SweepArgs は、名前が確定しないまま残った録画を探して、確定させるジョブを投入する定期ジョブの引数 (#2449)。
// 録画を終える記録が DB のエラーで状態だけになったとき (通知しないので、ジョブを投入しない) や、つなぐジョブがやり直しを
// 使い切ったときにも、名前が .part のまま残らないようにする。
type SweepArgs struct{}

var _ river.JobArgs = new(SweepArgs)

func (SweepArgs) Kind() string { return "recording_settle_sweep" }

// SweepWorker は、名前が確定しないまま残った録画を探して、確定させるジョブを投入する。
type SweepWorker struct {
	river.WorkerDefaults[SweepArgs]

	pool     txBeginner
	inserter Inserter
	clock    func() time.Time
}

var _ river.Worker[SweepArgs] = new(SweepWorker)

// NewSweepWorker は SweepWorker を返す。now は、今の時刻を返す。
func NewSweepWorker(pool txBeginner, inserter Inserter, now func() time.Time) *SweepWorker {
	return &SweepWorker{WorkerDefaults: river.WorkerDefaults[SweepArgs]{}, pool: pool, inserter: inserter, clock: now}
}

func (w *SweepWorker) Work(ctx context.Context, _ *river.Job[SweepArgs]) error {
	enqueued, err := w.RunOnce(ctx)
	if recordErr := river.RecordOutput(ctx, map[string]int{"enqueued": enqueued}); recordErr != nil {
		return errors.Join(err, fmt.Errorf("failed to record the job output: %w", recordErr))
	}

	return err
}

// RunOnce は、録画を終えてから sweepAfter が過ぎても、名前が確定していないセグメントのある録画に、確定させるジョブを投入し、
// 投入した数を返す。つなぐジョブ、つないだファイルへの置き換えのジョブ、確定させるジョブのどれかが終わっていない録画は、
// そのジョブが確定させるので、除く。
func (w *SweepWorker) RunOnce(ctx context.Context) (int, error) {
	enqueued := 0
	err := pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		// River のテーブルは sqlc のスキーマにないので、直接引く。
		rows, err := tx.Query(ctx, `SELECT r.id FROM recordings r
			WHERE r.state <> 'recording'
				AND coalesce(r.recorded_until, r.updated_at) < $1
				AND EXISTS (
					SELECT 1 FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment' AND f.path LIKE '%.part'
				)
				AND NOT EXISTS (
					SELECT 1 FROM river_job j
					WHERE j.kind = ANY($2::text[]) AND j.args->>'recordingId' = r.id::text
						AND j.state NOT IN ('completed', 'cancelled', 'discarded')
				)
			ORDER BY r.recorded_from DESC
			LIMIT $3`,
			w.clock().Add(-sweepAfter), []string{new(JoinArgs).Kind(), new(FinalizeArgs).Kind(), new(SettleArgs).Kind()}, sweepLimit)
		if err != nil {
			return fmt.Errorf("failed to list the recordings left unsettled: %w", err)
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return fmt.Errorf("failed to read the recordings left unsettled: %w", err)
		}
		if len(ids) == 0 {
			return nil
		}
		params := make([]river.InsertManyParams, 0, len(ids))
		for _, recordingID := range ids {
			params = append(params, river.InsertManyParams{Args: SettleArgs{RecordingID: recordingID}, InsertOpts: nil})
		}
		if _, err := w.inserter.InsertManyTx(ctx, tx, params); err != nil {
			return fmt.Errorf("failed to enqueue the settlement: %w", err)
		}
		enqueued = len(ids)

		return nil
	})

	return enqueued, err
}

// SweepPeriodicJob は、名前が確定しないまま残った録画を SweepInterval ごとに探す定期ジョブを返す。
func SweepPeriodicJob() *river.PeriodicJob {
	return river.NewPeriodicJob(
		river.PeriodicInterval(SweepInterval),
		func() (river.JobArgs, *river.InsertOpts) {
			return SweepArgs{}, nil
		},
		&river.PeriodicJobOpts{ID: "recording_settle_sweep", RunOnStart: true},
	)
}
