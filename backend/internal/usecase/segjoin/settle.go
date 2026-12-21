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

// errBusy は、録画のファイルをほかのジョブが読んでいるか、つないでいる途中で、名前を確定できないことを表す。
var errBusy = errors.New("the recording files are in use")

// settleUndoTimeout は、名前を確定できなかったときに、移したファイルを元に戻すまでの時間の上限。
const settleUndoTimeout = 30 * time.Second

// SettleArgs は、録画のセグメントの名前を確定させる (kago.PartSuffix を外す) ジョブの引数 (設計書 5.2、#2449)。
// 録画を終えた mikan が確定できなかったときと、失敗にした録画のために、録画の完了と失敗のイベントで投入する。
type SettleArgs struct {
	RecordingID uuid.UUID `json:"recordingId"`
}

var _ river.JobArgsWithInsertOpts = new(SettleArgs)

func (SettleArgs) Kind() string { return "recording_settle" }

func (SettleArgs) InsertOpts() river.InsertOpts {
	// 確定するまで、名前に .part が付いたままになるので、つないだファイルへの置き換えと同じく、諦めずにやり直す。
	return river.InsertOpts{Queue: jobs.QueueMedia, MaxAttempts: finalizeMaxAttempts, UniqueOpts: river.UniqueOpts{ByArgs: true}}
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

// Work は、録画ごとの advisory lock を取ってから、名前を確定させる。ほかのジョブが録画のファイルを読んでいる間と、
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

// Settlement は、名前を確定させて移したファイルの記録。確定させたトランザクションの結果を Resolve に渡し、失敗していれば元の名前に戻す。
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
// (設計書 5.2、#2449)。録画のファイルを読むジョブと同じ録画ごとのロックを、トランザクションの終わりまで取る。取れないときと、
// つなぐ途中で、つないだファイルへの置き換えが終わっていないときは、何も移さずにエラーを返す。置き換えのジョブか、
// 確定させるジョブ (SettleArgs) が確定させる。名前を確定させるファイルが見つからなければ、ログに残して飛ばす。
// エラーを返しても、それまでに移したファイルは Settlement に残すので、tx の結果を Resolve に渡す。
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

	return settlement.Resolve(ctx, pool, logger, err)
}

// Resolve は、名前を確定させたトランザクションが返したエラー err (database.BeginFunc のもの) を受け取り、確定していなければ、
// 移したファイルを元の名前に戻す。返すのは、確定していれば nil、していなければその原因。
//
// コミットを送った後に接続が切れて、結果が分からなければ、db で記録のパスを読んで確認する (#2968)。確認せずに戻すと、
// 記録は確定した名前なのに、ファイルは元の名前になり、録画を開けなくなる。確認もできなければ、戻さずに残す。
// 確定していないのに残しても、再生は確定した名前で開き直せるが、確定しているのに戻すと、どこからも開けないためである。
func (s *Settlement) Resolve(ctx context.Context, db txBeginner, logger *slog.Logger, err error) error {
	if err == nil || s == nil || len(s.moved) == 0 {
		return err
	}
	resolved := database.ResolveCommit(ctx, err, func(ctx context.Context) (bool, error) {
		return PathCommitted(ctx, db, s.moved[0].fileID, s.moved[0].to)
	})
	switch _, unknown := errors.AsType[*database.CommitUnknownError](resolved); {
	case resolved == nil:
		logger.WarnContext(ctx, "the recording file names were settled although the commit returned an error", slog.Any("error", err))
	case unknown:
		logger.ErrorContext(ctx, "failed to check whether the recording file names were settled; keeping the settled names", slog.Any("error", err))
	default:
		s.undo(ctx, logger)
	}

	return resolved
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

const (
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
