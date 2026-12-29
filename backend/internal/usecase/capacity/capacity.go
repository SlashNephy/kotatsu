// Package capacity は、保存先プールの容量を管理する (設計書 6.1)。
//
// nekonote の定期ジョブが、各プールの容量と空き容量を計測して DB に残す。空き容量が閾値を下回ったら、保護されていない古い録画から消し、
// 空き容量の不足を通知する。録画を消しても、重複の回避に使う録画履歴は残す。
package capacity

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/library"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
)

const (
	// CheckInterval は、空き容量を確認する間隔 (付録 A)。
	CheckInterval = 5 * time.Minute
	// maxDeletionsPerPool は、1 回の確認で 1 つのプールから消す録画の数の上限。容量の計算を誤っても、録画を一度に消しすぎないようにする。
	maxDeletionsPerPool = 50
	// auditRole は、容量の管理で録画を消す操作者のロール。
	auditRole = "nekonote"
	// segmentKind は、録画ファイル (セグメント) の種類。
	segmentKind = "segment"
	// otherKind は、録画ファイルのうち、インポートした MP4 のような TS 以外のファイルの種類。
	otherKind = "other"
)

// Manager は、保存先プールの容量を管理する。
type Manager struct {
	pool    *pgxpool.Pool
	clock   clock.Clock
	store   *kago.Store
	library *library.Library
	logger  *slog.Logger
	// wait は、録画を消した後に空きが増えるのを待つ処理。テストで差し替える。
	wait func(ctx context.Context, d time.Duration) error
}

// NewManager は Manager を返す。store は、このインスタンスにマウントされたプール。
func NewManager(pool *pgxpool.Pool, clk clock.Clock, store *kago.Store, recorder audit.Recorder, logger *slog.Logger) *Manager {
	return &Manager{pool: pool, clock: clk, store: store, library: library.New(clk, recorder, store, logger), logger: logger, wait: sleep}
}

// PoolResult は、1 つのプールの確認の結果。
type PoolResult struct {
	PoolID string
	// FreeBytes は、確認を終えたときの空き容量。
	FreeBytes uint64
	// Deleted は、消した録画の数。
	Deleted int
	// Low は、録画を消しても、空き容量が閾値を下回ったままかどうか。
	Low bool
	// Paused は、消しても空きが増えないので、自動削除を止めているかどうか。
	Paused bool
}

// RunOnce は、このインスタンスにマウントされたプールを、1 回ずつ確認する。
// どのプールも容量と空き容量を計測して DB に残し (#957)、容量の閾値を設定したプールでは、下回っていれば古い録画を消す。
// 返すのは、閾値を設定したプールの結果。
func (m *Manager) RunOnce(ctx context.Context) ([]*PoolResult, error) {
	q := sqlc.New(m.pool)
	rows, err := q.ListStoragePools(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list storage pools: %w", err)
	}
	settings := make(map[string]*sqlc.StoragePool, len(rows))
	for i := range rows {
		settings[rows[i].ID] = &rows[i]
	}
	mounted := m.store.PoolIDs()
	results := []*PoolResult{}
	errs := []error{}
	// nekonote はどれもすべてのプールをマウントするので、マウントされていないプールは、設定から外したもの。
	// 前に計測した値を残すと、/metrics に古い値が出続けるので、消す。
	if err := q.ClearUnmountedStoragePoolMeasurements(ctx, mounted); err != nil {
		errs = append(errs, fmt.Errorf("failed to clear the measurements of unmounted storage pools: %w", err))
	}
	started := m.clock.Now()
	for i, id := range mounted {
		var free uint64
		if row, ok := settings[id]; ok && row.MinFreeBytes > 0 {
			// 前のプールで時間を使い切っても、後のプールで消せるよう、消す時間をプールの数で分ける。
			result, err := m.check(ctx, row, mounted, started.Add(maxDeletionTime*time.Duration(i+1)/time.Duration(len(mounted))))
			if err != nil {
				errs = append(errs, fmt.Errorf("pool %s: %w", id, err))

				continue
			}
			results = append(results, result)
			// 録画を消した後の空き容量を残す。
			free = result.FreeBytes
		} else if free, err = m.store.PoolFreeSpace(id); err != nil {
			errs = append(errs, fmt.Errorf("pool %s: %w", id, err))

			continue
		}
		if err := m.record(ctx, id, free); err != nil {
			errs = append(errs, fmt.Errorf("pool %s: %w", id, err))
		}
	}

	return results, errors.Join(errs...)
}

// record は、プールの容量と、空き容量 free を計測した値として DB に残す。容量を測れなければ、前の値を残したままにする。
func (m *Manager) record(ctx context.Context, poolID string, free uint64) error {
	total, err := m.store.PoolTotalSpace(poolID)
	if err != nil {
		return err
	}
	err = sqlc.New(m.pool).RecordStoragePoolMeasurement(ctx, sqlc.RecordStoragePoolMeasurementParams{
		ID: poolID, Now: m.clock.Now(), TotalBytes: clampBytes(total), FreeBytes: clampBytes(free),
	})
	if err != nil {
		return fmt.Errorf("failed to record the measurement: %w", err)
	}

	return nil
}

// clampBytes は、ファイルシステムから計測した大きさを、DB に残す形にする。
func clampBytes(bytes uint64) int64 {
	return int64(min(bytes, math.MaxInt64))
}

// check は、プールの空き容量が閾値を下回っていれば、保護されていない古い録画から消し、空き容量の不足を通知する。
// 消しても空きが増えないことが続いたら、自動削除を止める (no-futile-deletion)。
// deadline を過ぎたら、続きは次の確認で消す。
func (m *Manager) check(ctx context.Context, row *sqlc.StoragePool, mounted []string, deadline time.Time) (*PoolResult, error) {
	threshold := uint64(max(row.MinFreeBytes, 0))
	free, err := m.store.PoolFreeSpace(row.ID)
	if err != nil {
		return nil, err
	}
	result := &PoolResult{PoolID: row.ID, FreeBytes: free, Deleted: 0, Low: false, Paused: false}
	state := unfreedOf(row)
	if err := m.settle(ctx, row, state, free); err != nil {
		return nil, err
	}
	waiting := state.waiting(m.clock.Now())
	// skipped は、録画ファイルが見つからないか、消せずに飛ばした録画の数。次の候補を読むときに、その分だけずらす。
	skipped := int32(0)
	// 候補を読んでから消すまでに保護されたなどで消せなかったときも、読み直しが続かないよう、試す回数にも上限を設ける。
	for attempts := 0; !waiting && free < threshold && m.clock.Now().Before(deadline) && attempts < 2*maxDeletionsPerPool && result.Deleted < maxDeletionsPerPool && skipped < maxDeletionsPerPool; attempts++ {
		candidates, err := sqlc.New(m.pool).ListDeletableRecordings(ctx, sqlc.ListDeletableRecordingsParams{
			PoolID: row.ID, Mounted: mounted, MaxCount: 1, Skip: skipped,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to list deletable recordings: %w", err)
		}
		if len(candidates) == 0 {
			break
		}
		// このプールに録画ファイルが 1 つも見つからない録画は、消してもこのプールの空きが増えない。プールの実体がマウントされず、
		// 空のディレクトリを計測しているときに、録画の記録を消し続けないよう、消さない (#513)。
		// ほかのプールのファイルは数えない。数えると、セグメントがプールにまたがる録画を、ほかのプールのファイルごと消してしまう (#2307)。
		// インポートしたファイル (external) も、録画を消しても残すので数えない。
		// 続けて上限まで見つからなければ、マウントされていないとみなして、この回はやめる。
		// 録画ファイルを消せない録画も、記録だけを消すことになるので、同じく飛ばす。
		found, size, err := m.hasFiles(ctx, candidates[0].ID, row.ID)
		if errors.Is(err, errNotRemovable) {
			m.logger.WarnContext(ctx, "skipped a recording whose files cannot be removed; check the permissions and the mount options of the storage pool",
				slog.String("recording_id", candidates[0].ID.String()), slog.String("pool_id", row.ID), slog.Any("error", err))
			skipped++

			continue
		}
		if err != nil {
			return nil, err
		}
		if !found {
			m.logger.WarnContext(ctx, "skipped a recording whose files are not found in the storage pool; the pool may not be mounted",
				slog.String("recording_id", candidates[0].ID.String()), slog.String("pool_id", row.ID))
			skipped++

			continue
		}
		deleted, err := m.delete(ctx, candidates[0].ID, row.ID)
		if err != nil {
			return nil, err
		}
		if !deleted {
			continue
		}
		result.Deleted++
		var grew bool
		if free, grew, err = m.judge(ctx, row, state, free, size); err != nil {
			return nil, err
		}
		// 消しても空きが増えなければ (スナップショットや、ファイルを開いたままの視聴者)、録画を次々に消さないよう、この回はやめる (#513)。
		if !grew {
			break
		}
	}
	result.FreeBytes = free
	result.Low = free < threshold
	result.Paused = state.paused()

	return result, m.report(ctx, row, result)
}

// delete は、録画を消す (library.Delete)。候補に選んだ後に保護されたか、録画を始めたか、ほかで消されたなら、消さずに false を返す。
func (m *Manager) delete(ctx context.Context, recordingID uuid.UUID, poolID string) (bool, error) {
	err := m.library.Delete(ctx, m.pool, audit.System(auditRole), recordingID, "storage_low")
	if errors.Is(err, library.ErrProtected) || errors.Is(err, library.ErrRecording) || errors.Is(err, library.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	m.logger.InfoContext(ctx, "deleted a recording to free up the storage pool",
		slog.String("recording_id", recordingID.String()), slog.String("pool_id", poolID))

	return true, nil
}

// report は、録画を消したか、消しても空き容量が閾値を下回ったままになったときに、空き容量の不足を通知する。
// 下回ったままの間は、確認するたびに通知しないよう、下回り始めたときだけ通知する。
func (m *Manager) report(ctx context.Context, row *sqlc.StoragePool, result *PoolResult) error {
	return pgx.BeginFunc(ctx, m.pool, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		newlyLow := false
		if result.Low {
			n, err := q.MarkStoragePoolLow(ctx, sqlc.MarkStoragePoolLowParams{Now: new(m.clock.Now()), ID: row.ID})
			if err != nil {
				return fmt.Errorf("failed to record the low storage: %w", err)
			}
			newlyLow = n > 0
		} else if err := q.ClearStoragePoolLow(ctx, row.ID); err != nil {
			return fmt.Errorf("failed to clear the low storage: %w", err)
		}
		if result.Deleted == 0 && !newlyLow {
			return nil
		}

		return notification.Emit(ctx, tx, m.clock, domain.NotificationKindStorageLow, map[string]any{
			"poolId": row.ID, "freeBytes": result.FreeBytes, "minFreeBytes": row.MinFreeBytes,
			"deletedRecordings": result.Deleted, "stillLow": result.Low, "deletionPaused": result.Paused,
		})
	})
}

// CheckArgs は、空き容量を確認するジョブの引数。
type CheckArgs struct{}

var _ river.JobArgs = new(CheckArgs)

func (CheckArgs) Kind() string { return "storage_capacity_check" }

// CheckWorker は、空き容量を確認するジョブを実行する。
type CheckWorker struct {
	river.WorkerDefaults[CheckArgs]

	manager *Manager
}

var _ river.Worker[CheckArgs] = new(CheckWorker)

// NewCheckWorker は CheckWorker を返す。
func NewCheckWorker(manager *Manager) *CheckWorker {
	return &CheckWorker{WorkerDefaults: river.WorkerDefaults[CheckArgs]{}, manager: manager}
}

func (w *CheckWorker) Work(ctx context.Context, _ *river.Job[CheckArgs]) error {
	results, err := w.manager.RunOnce(ctx)
	deleted := 0
	for _, result := range results {
		deleted += result.Deleted
	}
	if recordErr := river.RecordOutput(ctx, map[string]int{"pools": len(results), "deleted": deleted}); recordErr != nil {
		return errors.Join(err, fmt.Errorf("failed to record the job output: %w", recordErr))
	}

	return err
}

// Timeout は、ジョブの時間の上限を返す。消した空きが遅れて戻るプールでは、録画を 1 件消すたびに待つので、確認の間隔まで延ばす。
func (w *CheckWorker) Timeout(*river.Job[CheckArgs]) time.Duration {
	return CheckInterval
}

// CheckPeriodicJob は、空き容量を CheckInterval ごとに確認する定期ジョブを返す。
func CheckPeriodicJob() *river.PeriodicJob {
	return river.NewPeriodicJob(
		river.PeriodicInterval(CheckInterval),
		func() (river.JobArgs, *river.InsertOpts) {
			return CheckArgs{}, nil
		},
		&river.PeriodicJobOpts{ID: "storage_capacity_check", RunOnStart: true},
	)
}

// errNotRemovable は、録画ファイルを消せないことを表す。
var errNotRemovable = errors.New("the recording files cannot be removed")

// hasFiles は、録画の録画ファイル (セグメントと、TS 以外のファイル) のうち、プール poolID に見つかるものがあるかと、その大きさの合計を返す。
// 録画を消しても残すインポートしたファイル (external) は数えない。見つかったファイルのうち、消せないものがあれば errNotRemovable を返す。
func (m *Manager) hasFiles(ctx context.Context, recordingID uuid.UUID, poolID string) (bool, int64, error) {
	files, err := sqlc.New(m.pool).ListRecordingFiles(ctx, recordingID)
	if err != nil {
		return false, 0, fmt.Errorf("failed to list the recording files: %w", err)
	}
	found, size := false, int64(0)
	for i := range files {
		if files[i].PoolID != poolID || files[i].External || (files[i].Kind != segmentKind && files[i].Kind != otherKind) {
			continue
		}
		path, err := m.store.Path(files[i].PoolID, files[i].Path)
		if err != nil {
			continue
		}
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrPermission) {
			// ディレクトリに入る権限がなければ、あるかどうかも分からず、消せもしない。
			return true, 0, fmt.Errorf("%w: %w", errNotRemovable, err)
		}
		if err != nil {
			continue
		}
		found = true
		size += info.Size()
		if err := m.store.CheckRemovable(files[i].PoolID, files[i].Path); err != nil {
			return true, 0, fmt.Errorf("%w: %w", errNotRemovable, err)
		}
	}

	return found, size, nil
}
