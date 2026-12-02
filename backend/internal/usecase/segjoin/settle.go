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

// Settlement は、名前を確定させて移したファイルの記録。確定させたトランザクションが失敗したら、Undo で元の名前に戻す。
type Settlement struct {
	store *kago.Store
	moved []*settled
}

// settled は、名前を確定させて移したファイル。
type settled struct {
	poolID   string
	from, to string
}

// SettleInTx は、トランザクション tx の中で、録画 recordingID のセグメントの名前から kago.PartSuffix を外し、記録のパスを書き換える
// (設計書 5.2、#2449)。録画のファイルを読むジョブと同じ録画ごとのロックを、トランザクションの終わりまで取る。取れないときと、
// つなぐ途中で、つないだファイルへの置き換えが終わっていないときは、何も移さずにエラーを返す。置き換えのジョブか、
// 確定させるジョブ (SettleArgs) が確定させる。名前を確定させるファイルが見つからなければ、ログに残して飛ばす。
// エラーを返しても、それまでに移したファイルは Settlement に残すので、tx を終えられなければ Undo で元に戻す。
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
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		return settlement.settle(ctx, tx, logger, recordingID)
	})
	if err != nil {
		settlement.Undo(ctx, logger)

		return err
	}

	return nil
}

// Undo は、記録を書き換えられなかったファイルを、元の名前に戻す。戻せなければ、ログに残す。
// 戻せなくても、記録は元の名前のままなので、次に確定させるときに、確定した名前のファイルを見つけて記録を書き換える (kago.Store.Settle)。
func (s *Settlement) Undo(ctx context.Context, logger *slog.Logger) {
	if s == nil {
		return
	}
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
		s.moved = append(s.moved, &settled{poolID: file.PoolID, from: file.Path, to: to})
		if err := q.SetRecordingFilePath(ctx, sqlc.SetRecordingFilePathParams{Path: to, ID: file.ID}); err != nil {
			return fmt.Errorf("failed to record the settled path: %w", err)
		}
	}

	return nil
}
