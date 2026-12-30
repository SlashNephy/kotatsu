package timeshift

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
)

// PruneInterval は、保持時間を過ぎたチャンクを破棄する間隔 (付録 A)。
const PruneInterval = time.Minute

// prunedRetention は、破棄したチャンクが録っていた範囲の記録を、残ったチャンクより前にさかのぼって残す時間 (付録 A)。
// 同じ起点から続けて見る時間より十分に長くする。
const prunedRetention = 24 * time.Hour

// abandonedAfter は、担当の行のないサービスの書きかけのチャンクを、録る mikan がいないとみなすまでの、書き込みのない時間 (付録 A)。
// 担当の行が消えたことに気づいた mikan が自分で閉じる間と、次に録り始めた mikan が書いている間は、触らないようにする。
const abandonedAfter = 2 * time.Minute

// unrecordedAfter は、DB に記録のないチャンクのファイルを消すまでの、最後に書いてからの時間 (付録 A)。
// DB に届かない間のチャンクは、mikan が記録を保持していて、DB に届くようになってから書く (#1073)。
// 保持時間の上限より長く待てば、後から記録されても、保持時間を過ぎているので、消して困るチャンクはない。
const unrecordedAfter = MaxRetention

// chunkFile は、チャンクのファイルの、タイムシフト用のディレクトリからの相対パスの形。サービスのディレクトリの中の、チャンクの開始の UTC の名前。
// 同じ名前のファイルがあったときの連番 (kago.SequencedName) も含める。
var chunkFile = regexp.MustCompile(`^[0-9]+/[0-9]{8}T[0-9]{6}Z( \([0-9]+\))?\.m2ts$`)

// PruneArgs は、保持時間を過ぎたチャンクを破棄するジョブの引数。
type PruneArgs struct{}

var _ river.JobArgs = new(PruneArgs)

func (PruneArgs) Kind() string { return "timeshift_prune" }

// PruneWorker は、保持時間を過ぎたチャンクを破棄するジョブを実行する。
// チャンクのファイル、インデックス、DB の行の順に消し、再生できる範囲の外になった番組の行も消す。
// DB に記録のないチャンクのファイルも、最後に書いてから unrecordedAfter を過ぎたら消す。
// 担当の行のないサービスに、abandonedAfter の間書き込みのない書きかけのチャンクや放送中のままの番組が残っていれば、先に閉じる。
type PruneWorker struct {
	river.WorkerDefaults[PruneArgs]

	pool   *pgxpool.Pool
	clock  clock.Clock
	store  *kago.Store
	logger *slog.Logger
}

var _ river.Worker[PruneArgs] = new(PruneWorker)

// NewPruneWorker は PruneWorker を返す。store は、このインスタンスにマウントされたプール。
func NewPruneWorker(pool *pgxpool.Pool, clk clock.Clock, store *kago.Store, logger *slog.Logger) *PruneWorker {
	return &PruneWorker{WorkerDefaults: river.WorkerDefaults[PruneArgs]{}, pool: pool, clock: clk, store: store, logger: logger}
}

func (w *PruneWorker) Work(ctx context.Context, _ *river.Job[PruneArgs]) error {
	pruned, err := w.RunOnce(ctx)
	if recordErr := river.RecordOutput(ctx, map[string]int{"pruned": pruned}); recordErr != nil {
		return errors.Join(err, fmt.Errorf("failed to record the job output: %w", recordErr))
	}

	return err
}

// RunOnce は、保持時間を過ぎたチャンクを破棄し、破棄したチャンクの数を返す。
// タイムシフトのディレクトリを設定していなければ、何もしない。
func (w *PruneWorker) RunOnce(ctx context.Context) (int, error) {
	if !w.store.HasTimeshiftDir() {
		return 0, nil
	}
	now := w.clock.Now()
	q := sqlc.New(w.pool)
	errs := []error{}
	// 録る mikan のいない書きかけを先に閉じる。外したチャンネルのものは、設定がないので、閉じたこの回で破棄する。
	abandoned, err := q.ListAbandonedTimeshiftServices(ctx)
	if err != nil {
		return 0, fmt.Errorf("failed to list abandoned timeshift services: %w", err)
	}
	for _, serviceID := range abandoned {
		closed, err := closeStale(ctx, q, w.store, serviceID, now.Add(-abandonedAfter))
		if err != nil {
			errs = append(errs, fmt.Errorf("service %d: %w", serviceID, err))

			continue
		}
		if closed {
			w.logger.InfoContext(ctx, "closed the abandoned timeshift chunks", slog.Int64("service_id", serviceID))
		}
	}
	expired, err := q.ListExpiredTimeshiftChunks(ctx, now)
	if err != nil {
		return 0, fmt.Errorf("failed to list expired timeshift chunks: %w", err)
	}
	pruned := 0
	for i := range expired {
		removed, err := w.prune(ctx, &expired[i])
		if err != nil {
			errs = append(errs, fmt.Errorf("chunk %s: %w", expired[i].ID, err))

			continue
		}
		if removed {
			pruned++
		}
	}
	// 番組の行は、チャンクを破棄した後に、全サービスでまとめて整理する。外したチャンネルの行も残さない。
	if _, err := q.DeleteStaleTimeshiftPrograms(ctx, now); err != nil {
		errs = append(errs, fmt.Errorf("failed to delete old timeshift programs: %w", err))
	}
	if _, err := q.DeleteStalePrunedTimeshiftChunks(ctx, sqlc.DeleteStalePrunedTimeshiftChunksParams{Now: now, KeptSeconds: int64(prunedRetention.Seconds())}); err != nil {
		errs = append(errs, fmt.Errorf("failed to delete the old records of pruned timeshift chunks: %w", err))
	}
	if err := w.removeUnrecorded(ctx, q, now.Add(-unrecordedAfter)); err != nil {
		errs = append(errs, fmt.Errorf("failed to remove the unrecorded timeshift chunks: %w", err))
	}
	if pruned > 0 {
		w.logger.InfoContext(ctx, "pruned timeshift chunks", slog.Int("count", pruned))
	}

	return pruned, errors.Join(errs...)
}

// prune は、チャンク chunk のファイルとインデックスと行を消し、消したら true を返す。
// 一覧を読んだ後に、チャンクを含む番組の昇格がコミットされていることがあるので、昇格と待ち合わせてから、重ならないかを確認し直す (#2309)。
// 重なれば、消さずに false を返す。ファイルがもうなくても、行は消す。ファイルを消せなければ、行を残して次の周期でやり直す。
func (w *PruneWorker) prune(ctx context.Context, chunk *sqlc.ListExpiredTimeshiftChunksRow) (bool, error) {
	removed := false
	err := pgx.BeginFunc(ctx, w.pool, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if err := q.LockTimeshiftPromotions(ctx, chunk.ServiceID); err != nil {
			return fmt.Errorf("failed to lock the timeshift promotions: %w", err)
		}
		promoting, err := q.IsTimeshiftChunkPromoting(ctx, chunk.ID)
		if err != nil {
			return fmt.Errorf("failed to check the timeshift promotions: %w", err)
		}
		if promoting {
			return nil
		}
		// 前後の途切れを再生の時間に残していたかは、インデックスを消す前に確認する。インデックスを読めなくても、チャンクは破棄する。
		// DB から読めなければ、記録を残せないので、ファイルを消さずに次の周期でやり直す。
		before, after, err := stream.NewTimeshiftSource(tx, w.store, 0).KeepsGapsAround(ctx, chunk.ServiceID, chunk.ID, chunk.StartedAt, chunk.EndedAt)
		if errors.Is(err, stream.ErrTimeshiftIndex) {
			w.logger.WarnContext(ctx, "failed to check the gaps around the timeshift chunk", slog.String("chunk_id", chunk.ID.String()), slog.Any("error", err))
		} else if err != nil {
			return err
		}
		if err := w.store.Remove(kago.TimeshiftPoolID, chunk.Path, chunk.ID); err != nil {
			return err
		}
		// 残ったチャンクの再生の位置がずれないように、録っていた範囲を残す。
		if err := q.RecordPrunedTimeshiftChunk(ctx, sqlc.RecordPrunedTimeshiftChunkParams{GapBeforeKept: before, GapAfterKept: after, ID: chunk.ID}); err != nil {
			return fmt.Errorf("failed to record the range of the chunk: %w", err)
		}
		if _, err := q.DeleteTimeshiftChunk(ctx, chunk.ID); err != nil {
			return fmt.Errorf("failed to delete the row: %w", err)
		}
		removed = true

		return nil
	})

	return removed, err
}

// removeUnrecorded は、before より前に書き終えた、DB に記録のないチャンクのファイルを消す (#3299)。
// mikan が記録を書く前に落ちたときに残る。タイムシフト用のディレクトリは DB にないファイルの探索も見ないので、残すと誰にも消されない。
// 名前がチャンクの形でないファイルは、Kotatsu が書いたものではないかもしれないので残す。
func (w *PruneWorker) removeUnrecorded(ctx context.Context, q *sqlc.Queries, before time.Time) error {
	result, err := w.store.ScanOwn(kago.TimeshiftPoolID)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to scan the timeshift directory: %w", err)
	}
	// 読む権限のないディレクトリのチャンクは消せないので、ログに残す。ほかのディレクトリのチャンクは消す。
	for _, dir := range result.Unreadable {
		w.logger.WarnContext(ctx, "cannot read a timeshift directory; the unrecorded chunks in it are not removed",
			slog.String("path", dir.Path), slog.Any("error", dir.Err))
	}
	old := []string{}
	for _, entry := range result.Entries {
		if entry.ModifiedAt.Before(before) && chunkFile.MatchString(entry.Path) {
			old = append(old, entry.Path)
		}
	}
	if len(old) == 0 {
		return nil
	}
	paths, err := q.ListRecordedTimeshiftChunkPaths(ctx, old)
	if err != nil {
		return fmt.Errorf("failed to list the recorded chunks: %w", err)
	}
	recorded := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		recorded[path] = struct{}{}
	}
	errs := []error{}
	for _, path := range old {
		if _, ok := recorded[path]; ok {
			continue
		}
		if err := w.store.Remove(kago.TimeshiftPoolID, path, uuid.Nil()); err != nil {
			errs = append(errs, err)

			continue
		}
		w.logger.InfoContext(ctx, "removed an unrecorded timeshift chunk", slog.String("path", path))
	}

	return errors.Join(errs...)
}

// PrunePeriodicJob は、保持時間を過ぎたチャンクを PruneInterval ごとに破棄する定期ジョブを返す。
func PrunePeriodicJob() *river.PeriodicJob {
	return river.NewPeriodicJob(
		river.PeriodicInterval(PruneInterval),
		func() (river.JobArgs, *river.InsertOpts) {
			return PruneArgs{}, nil
		},
		&river.PeriodicJobOpts{ID: "timeshift_prune", RunOnStart: true},
	)
}
