package library

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
)

const (
	// renameCheckDelay は、名前を付け直してから、記録とファイルが食い違っていないかを確認するまでの時間。
	// 付け直しがコミットの結果を確認し終える (database.ResolveCommitTimeout) まで待つ。
	renameCheckDelay = 5 * time.Minute
	// renameCheckTimeout は、確認するジョブの時間の上限。ファイルがあるかを見るだけなので、短くする。
	renameCheckTimeout = time.Minute
	// renameCheckSnooze は、プールがマウントされていないか、つないでいる途中のときに、確認し直すまでの時間。
	renameCheckSnooze = 5 * time.Minute
)

// JobInserter は、ジョブを投入する。*river.Client が満たす。
type JobInserter interface {
	InsertManyTx(ctx context.Context, tx pgx.Tx, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error)
}

// RenameCheckArgs は、名前を付け直した録画の、記録とファイルが食い違っていれば合わせるジョブの引数 (#3035)。
type RenameCheckArgs struct {
	RecordingID uuid.UUID     `json:"recordingId"`
	Files       []*RenameFile `json:"files"`
}

var _ river.JobArgsWithInsertOpts = new(RenameCheckArgs)

func (RenameCheckArgs) Kind() string { return "recording_rename_check" }

func (RenameCheckArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: jobs.QueueMedia}
}

// ScheduleRenameCheck は、計画 plan のとおりに付け直す前に、後で食い違いを確認するジョブを予約する。
// 付け直しの途中でプロセスが落ちるか、DB に届かなくなっても残るよう、付け直しのトランザクションとは別に、先に確定させる。
func ScheduleRenameCheck(ctx context.Context, db Database, inserter JobInserter, clk clock.Clock, plan *RenamePlan) error {
	args := RenameCheckArgs{RecordingID: plan.RecordingID, Files: plan.Files}
	opts := &river.InsertOpts{ScheduledAt: clk.Now().Add(renameCheckDelay)}
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		_, err := inserter.InsertManyTx(ctx, tx, []river.InsertManyParams{{Args: args, InsertOpts: opts}})

		return err
	})
	if err != nil {
		return fmt.Errorf("failed to schedule the check of the renamed recording files: %w", err)
	}

	return nil
}

// RenameCheckWorker は、名前を付け直した録画の、記録のパスにファイルがなく、移した先の名前にあれば、記録を合わせる (#3035)。
type RenameCheckWorker struct {
	river.WorkerDefaults[RenameCheckArgs]

	db     Database
	store  *kago.Store
	logger *slog.Logger
	hooks  []RenamedHook
}

var _ river.Worker[RenameCheckArgs] = new(RenameCheckWorker)

// NewRenameCheckWorker は RenameCheckWorker を返す。hooks は、記録を合わせたときに呼ぶ。
func NewRenameCheckWorker(db Database, store *kago.Store, logger *slog.Logger, hooks ...RenamedHook) *RenameCheckWorker {
	return &RenameCheckWorker{WorkerDefaults: river.WorkerDefaults[RenameCheckArgs]{}, db: db, store: store, logger: logger, hooks: hooks}
}

func (w *RenameCheckWorker) Timeout(*river.Job[RenameCheckArgs]) time.Duration {
	return renameCheckTimeout
}

func (w *RenameCheckWorker) Work(ctx context.Context, job *river.Job[RenameCheckArgs]) error {
	err := pgx.BeginFunc(ctx, w.db, func(tx pgx.Tx) error { return w.check(ctx, tx, &job.Args) })
	switch {
	case errors.Is(err, ErrNotFound):
		// 確認する前に録画を消していれば、合わせる記録がない。
		return nil
	case errors.Is(err, ErrBusy), errors.Is(err, kago.ErrPoolNotMounted):
		return river.JobSnooze(renameCheckSnooze)
	default:
		return err
	}
}

// check は、付け直しの計画のファイルのうち、記録が付け直す前のパスのままのものを、adoptRenamed で移した先に合わせる。
func (w *RenameCheckWorker) check(ctx context.Context, tx pgx.Tx, args *RenameCheckArgs) error {
	q := sqlc.New(tx)
	if _, err := lock(ctx, q, args.RecordingID); err != nil {
		return err
	}
	if err := checkNotJoining(ctx, tx, args.RecordingID); err != nil {
		return err
	}
	recorded, err := recordedFiles(ctx, q, args.RecordingID)
	if err != nil {
		return err
	}
	// movedTo は、セグメントを移した先。記録が既に移した先になっているセグメントも含め、変換した MP4 を探せるようにする。
	movedTo := map[uuid.UUID]string{}
	adopted := false
	for _, file := range args.Files {
		current, ok := recorded[file.FileID]
		if !ok {
			continue
		}
		if current.Path != file.From {
			movedTo[file.FileID] = current.Path

			continue
		}
		to, err := adoptRenamed(ctx, q, w.store, file, current.Size, movedTo)
		if err != nil {
			return err
		}
		if to == "" {
			continue
		}
		movedTo[file.FileID] = to
		adopted = true
		if err := q.SetRecordingFilePath(ctx, sqlc.SetRecordingFilePathParams{Path: to, ID: file.FileID}); err != nil {
			return fmt.Errorf("failed to update the recording file path: %w", err)
		}
		w.logger.InfoContext(ctx, "matched the record to the recording file already renamed",
			slog.String("recording_id", args.RecordingID.String()), slog.String("from", file.From), slog.String("to", to))
	}

	return notifyRenamed(ctx, tx, args.RecordingID, adopted, w.hooks)
}

// adoptLimit は、記録のパスにないファイルを、移す先の名前で探すときに試す連番の数。
const adoptLimit = 100

// adoptRenamed は、計画のファイル file が記録のパスになく、付け直しで移した先の名前にあれば、そのパスを返す。なければ空を返す (#3035)。
// ハードリンクを作れないファイルシステムでは、名前を変えてから記録を書き換えるので、その間にプロセスが落ちるか、
// 確定したかどうかを確認できないと、この状態で残る。ほかの録画のファイルを取らないよう、どの記録も使っていない名前で、
// 記録した大きさ size と同じファイルだけを、そのファイルとみなす。
func adoptRenamed(
	ctx context.Context, q *sqlc.Queries, store *kago.Store, file *RenameFile, size int64, movedTo map[uuid.UUID]string,
) (string, error) {
	// プールのディレクトリごと見えないときは、マウントされるのを待たせるため、先に確認する。
	if err := store.CheckMounted(file.PoolID); err != nil {
		return "", err
	}
	if exists, err := store.Exists(file.PoolID, file.From); err != nil || exists {
		return "", err
	}
	for _, to := range renamedCandidates(file, movedTo) {
		info, err := store.Stat(file.PoolID, to)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("failed to look for the renamed recording file: %w", err)
		}
		if !info.Mode().IsRegular() || size == 0 || info.Size() != size {
			continue
		}
		_, err = q.GetRecordingFileOwner(ctx, sqlc.GetRecordingFileOwnerParams{PoolID: file.PoolID, Path: to})
		if errors.Is(err, pgx.ErrNoRows) {
			return to, nil
		}
		if err != nil {
			return "", fmt.Errorf("failed to look up the owner of the renamed recording file: %w", err)
		}
	}

	return "", nil
}

// renamedCandidates は、計画のファイル file を移した先でありうるパスを返す。セグメントは、移す先がふさがっていると連番を進めるので、
// 続く連番も含める。変換した MP4 は、最初のセグメントを移した先 (movedTo) から決まる。
func renamedCandidates(file *RenameFile, movedTo map[uuid.UUID]string) []string {
	if file.Preset != "" {
		if segment, ok := movedTo[file.Segment]; ok {
			return []string{domain.TranscodedPath(segment, file.Preset)}
		}

		return []string{}
	}
	first := max(file.Sequence, 1)
	paths := make([]string, 0, adoptLimit)
	for n := first; n < first+adoptLimit; n++ {
		paths = append(paths, path.Join(file.Dir, kago.SequencedName(file.Name, n)))
	}

	return paths
}

// recordedFiles は、録画 recordingID のファイルの記録を、ファイルの ID ごとに返す。
func recordedFiles(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID) (map[uuid.UUID]*sqlc.RecordingFile, error) {
	files, err := q.ListRecordingFiles(ctx, recordingID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recording files: %w", err)
	}
	recorded := make(map[uuid.UUID]*sqlc.RecordingFile, len(files))
	for i := range files {
		recorded[files[i].ID] = &files[i]
	}

	return recorded, nil
}
