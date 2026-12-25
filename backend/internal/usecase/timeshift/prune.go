package timeshift

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
)

// PruneInterval は、保持時間を過ぎたチャンクを破棄する間隔 (付録 A)。
const PruneInterval = time.Minute

// prunedRetention は、破棄したチャンクが録っていた範囲の記録を、残ったチャンクより前にさかのぼって残す時間 (付録 A)。
// 同じ起点から続けて見る時間より十分に長くする。
const prunedRetention = 24 * time.Hour

// abandonedAfter は、担当の行のないサービスの書きかけのチャンクを、録る mikan がいないとみなすまでの、書き込みのない時間 (付録 A)。
// 担当の行が消えたことに気づいた mikan が自分で閉じる間と、次に録り始めた mikan が書いている間は、触らないようにする。
const abandonedAfter = 2 * time.Minute

// PruneArgs は、保持時間を過ぎたチャンクを破棄するジョブの引数。
type PruneArgs struct{}

var _ river.JobArgs = new(PruneArgs)

func (PruneArgs) Kind() string { return "timeshift_prune" }

// PruneWorker は、保持時間を過ぎたチャンクを破棄するジョブを実行する。
// チャンクのファイル、インデックス、DB の行の順に消し、再生できる範囲の外になった番組の行も消す。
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
		if err := w.store.Remove(kago.TimeshiftPoolID, chunk.Path, chunk.ID); err != nil {
			return err
		}
		// 残ったチャンクの再生の位置がずれないように、録っていた範囲を残す。
		if err := q.RecordPrunedTimeshiftChunk(ctx, chunk.ID); err != nil {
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
