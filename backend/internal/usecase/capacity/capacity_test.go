package capacity_test

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/capacity"
)

const (
	poolID = "main"
	// subPoolID は、newFixtureWithSubPool で足す、もう 1 つのプール。閾値は設定しない。
	subPoolID = "sub"
	serviceID = 3273601024
	// diskSize は、プールのファイルシステムの大きさ。空き容量は、これから録画ファイルの大きさを引いたもの。
	diskSize = 10 << 20
	// fileSize は、録画ファイル 1 つの大きさ。
	fileSize = 1 << 20
)

type fixture struct {
	pool  *pgxpool.Pool
	clock *clocktest.Fake
	dir   string
	// dataRoot は、データディレクトリ。
	dataRoot string
	// subDir は、subPoolID のプールのディレクトリ。newFixtureWithSubPool で作ったときだけ設定する。
	subDir  string
	store   *kago.Store
	manager *capacity.Manager
	// wait は、容量の管理が、消した後に空きが増えるのを待つ処理。何もしなければ、待たずに計測し直す。
	wait func(ctx context.Context, d time.Duration) error
	// segmentIDs は、recording で作ったセグメントのファイルの ID を、録画の名前で検索する。
	segmentIDs map[string]uuid.UUID
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	return newFixtureWithFreeSpace(t, nil)
}

// newFixtureWithSubPool は、プール poolID に加えて、閾値を設定しないプール subPoolID をマウントしたフィクスチャを作る。
func newFixtureWithSubPool(t *testing.T) *fixture {
	t.Helper()

	return newFixtureWithPools(t, nil, true)
}

// newFixtureWithFreeSpace は、空き容量を freeSpace で計測するフィクスチャを作る。nil なら、ディスクの大きさから録画ファイルの大きさを差し引く。
func newFixtureWithFreeSpace(t *testing.T, freeSpace kago.FreeSpaceFunc) *fixture {
	t.Helper()

	return newFixtureWithPools(t, freeSpace, false)
}

// newFixtureWithPools は、空き容量を freeSpace で計測するフィクスチャを作る。withSubPool なら、プール subPoolID もマウントする。
func newFixtureWithPools(t *testing.T, freeSpace kago.FreeSpaceFunc, withSubPool bool) *fixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	clk := clocktest.NewFake(time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))
	_, err = pool.Exec(t.Context(), "INSERT INTO channel_types (type, display_name, sort_order) VALUES ('GR', '地上波', 10)")
	require.NoError(t, err)
	_, err = pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel, created_at, updated_at)
		VALUES ($1, 32736, 1024, 'こたつテスト1', 'こたつテスト1', 1, 'GR', '27', $2, $2)`, serviceID, clk.Now())
	require.NoError(t, err)

	dir := t.TempDir()
	// 空き容量は、ディスクの大きさから、プールにある録画ファイルの大きさの合計を引いたものとする。インデックスは小さいので数えない。
	usedSpace := func(path string) (uint64, error) {
		var used int64
		err := filepath.WalkDir(path, func(name string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || filepath.Ext(name) != ".m2ts" {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			used += info.Size()

			return nil
		})

		return uint64(max(diskSize-used, 0)), err
	}
	if freeSpace == nil {
		freeSpace = usedSpace
	}
	dataRoot := t.TempDir()
	pools := map[string]string{poolID: dir}
	subDir := ""
	if withSubPool {
		subDir = t.TempDir()
		pools[subPoolID] = subDir
	}
	store := kago.New(pools, freeSpace).
		WithTotalSpace(func(string) (uint64, error) { return diskSize, nil }).
		WithDataDir(dataRoot)

	f := &fixture{pool: pool, clock: clk, dir: dir, dataRoot: dataRoot, subDir: subDir, store: store, manager: nil, wait: nil, segmentIDs: map[string]uuid.UUID{}}
	f.wait = func(context.Context, time.Duration) error { return nil }
	f.restart()

	return f
}

// restart は、nekonote を起動し直したときと同じく、Manager を作り直す。空きが増えるのを待つ間は、wait を呼ぶ。
func (f *fixture) restart() {
	f.manager = capacity.NewManager(f.pool, f.clock, f.store, audit.NewRecorder(f.clock), slog.New(slog.DiscardHandler))
	f.manager.SetWait(func(ctx context.Context, d time.Duration) error { return f.wait(ctx, d) })
}

// countPools は、条件 where に合うプールの設定の行を数える。
func (f *fixture) countPools(t *testing.T, where string) int {
	t.Helper()

	var n int
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM storage_pools WHERE "+where).Scan(&n))

	return n
}

// recording は、録画と、その録画ファイルと、データディレクトリのインデックスを作る。古い順に作るよう、作るたびに時計を進める。
func (f *fixture) recording(t *testing.T, name, state string, protected bool) uuid.UUID {
	t.Helper()

	recordingID := id.New()
	now := f.clock.Now()
	f.clock.Advance(time.Hour)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, recorded_from, created_at, updated_at)
		VALUES ($1, NULL, $2, NULL, $3, '', $4, $4, $5, $6, $4, $4, $4)`, recordingID, serviceID, name, now, state, protected)
	require.NoError(t, err)

	path := name + ".m2ts"
	require.NoError(t, os.WriteFile(filepath.Join(f.dir, path), make([]byte, fileSize), 0o600))
	segmentID := id.New()
	f.segmentIDs[name] = segmentID
	index := kago.IndexLocation(segmentID)
	require.NoError(t, os.Mkdir(filepath.Join(f.dataRoot, segmentID.String()), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(f.dataRoot, index.Path), []byte("index"), 0o600))
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'segment', $3, $4, $5, $6, $6, $6)`, segmentID, recordingID, poolID, path, fileSize, now)
	require.NoError(t, err)

	return recordingID
}

// subPoolSegment は、録画 recordingID に、プール subPoolID のセグメントのファイルを足す。セグメントの ID を返す。
func (f *fixture) subPoolSegment(t *testing.T, recordingID uuid.UUID, name string) uuid.UUID {
	t.Helper()

	path := name + ".m2ts"
	require.NoError(t, os.WriteFile(filepath.Join(f.subDir, path), make([]byte, fileSize), 0o600))
	segmentID := id.New()
	now := f.clock.Now()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'segment', $3, $4, $5, $6, $6, $6)`, segmentID, recordingID, subPoolID, path, fileSize, now)
	require.NoError(t, err)

	return segmentID
}

// setThreshold は、プール poolID に閾値を設定し、古い順に消すようにする。
func (f *fixture) setThreshold(t *testing.T, minFreeBytes int64) {
	t.Helper()

	f.configure(t, minFreeBytes, domain.DeletionOrderOldestFirst)
}

// configure は、プール poolID の閾値と、録画を消す順を設定する。
func (f *fixture) configure(t *testing.T, minFreeBytes int64, order domain.DeletionOrder) {
	t.Helper()

	_, err := sqlc.New(f.pool).UpsertStoragePool(t.Context(), sqlc.UpsertStoragePoolParams{ID: poolID, Priority: 0, MinFreeBytes: minFreeBytes, DeletionOrder: order, Now: f.clock.Now()})
	require.NoError(t, err)
}

// measured は、容量の管理が計測して残したプールの値。計測していなければ、どれも nil。
type measured struct {
	total, free *int64
	at          *time.Time
}

// measurement は、プール id の、容量の管理が計測して残した値を返す (#957)。設定の行がなければ nil。
func (f *fixture) measurement(t *testing.T, id string) *measured {
	t.Helper()

	var m measured
	err := f.pool.QueryRow(t.Context(), "SELECT total_bytes, free_bytes, measured_at FROM storage_pools WHERE id = $1", id).Scan(&m.total, &m.free, &m.at)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	require.NoError(t, err)

	return &m
}

// assertMeasured は、プール id の容量が diskSize で、空き容量が free で、今の時刻に計測したと残っていることを確認する。
func (f *fixture) assertMeasured(t *testing.T, id string, free int64) {
	t.Helper()

	m := f.measurement(t, id)
	require.NotNil(t, m)
	assert.Equal(t, new(int64(diskSize)), m.total)
	assert.Equal(t, new(free), m.free)
	require.NotNil(t, m.at)
	assert.True(t, m.at.Equal(f.clock.Now()))
}

func (f *fixture) names(t *testing.T) []string {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT name FROM recordings ORDER BY recorded_from")
	require.NoError(t, err)
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)

	return names
}

func (f *fixture) storageLowEvents(t *testing.T) []map[string]any {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT payload FROM notification_events WHERE kind = 'storage_low' ORDER BY occurred_at, id")
	require.NoError(t, err)
	payloads, err := pgx.CollectRows(rows, pgx.RowTo[map[string]any])
	require.NoError(t, err)

	return payloads
}

func (f *fixture) runOnce(t *testing.T) []*capacity.PoolResult {
	t.Helper()

	results, err := f.manager.RunOnce(t.Context())
	require.NoError(t, err)

	return results
}

// TestRunOnceDeletesOldRecordings は、空き容量が閾値を下回ったら、保護されていない古い録画から、閾値を上回るまで消し、
// 消したことを監査ログに残して、空き容量の不足を通知することを確認する (設計書 6.1)。
func TestRunOnceDeletesOldRecordings(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.recording(t, "保護した録画", "completed", true)
	oldest := f.recording(t, "最も古い録画", "completed", false)
	f.recording(t, "失敗した録画", "failed", false)
	f.recording(t, "録画中の録画", "recording", false)
	f.recording(t, "新しい録画", "completed", false)
	// 録画ファイルは 5 つで、空き容量は 5 MiB。閾値を 6.5 MiB にすると、保護されていない古い録画を 2 つ消せば足りる。
	f.setThreshold(t, 6<<20+512<<10)

	results := f.runOnce(t)
	require.Len(t, results, 1)
	assert.Equal(t, &capacity.PoolResult{PoolID: poolID, FreeBytes: 7 << 20, Deleted: 2, Low: false}, results[0])
	assert.Equal(t, []string{"保護した録画", "録画中の録画", "新しい録画"}, f.names(t))
	// 計測した値は、録画を消した後の空き容量を残す (#957)。
	f.assertMeasured(t, poolID, 7<<20)
	// 録画ファイルと、生成ファイルのディレクトリを消す。
	_, err := os.Stat(filepath.Join(f.dir, "最も古い録画.m2ts"))
	require.ErrorIs(t, err, fs.ErrNotExist)
	_, err = os.Stat(filepath.Join(f.dataRoot, f.segmentIDs["最も古い録画"].String()))
	require.ErrorIs(t, err, fs.ErrNotExist)

	var actorRole, reason string
	require.NoError(t, f.pool.QueryRow(t.Context(),
		"SELECT actor_role, summary->>'reason' FROM audit_events WHERE action = 'recording.deleted' AND target_id = $1", oldest.String()).Scan(&actorRole, &reason))
	assert.Equal(t, "nekonote", actorRole)
	assert.Equal(t, "storage_low", reason)
	events := f.storageLowEvents(t)
	require.Len(t, events, 1)
	assert.Equal(t, map[string]any{
		"poolId": poolID, "freeBytes": float64(7 << 20), "minFreeBytes": float64(6<<20 + 512<<10), "deletedRecordings": float64(2), "stillLow": false, "deletionPaused": false,
	}, events[0])
}

// TestRunOnceKeepsRecordingsOfExternalFiles は、プールにあった TS をインポートしたファイル (external) しか持たない録画は、
// 消しても空かないので消さず、次に古い録画を消すことを確認する (#1734)。
func TestRunOnceKeepsRecordingsOfExternalFiles(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.recording(t, "取り込んだ録画", "completed", false)
	f.recording(t, "最も古い録画", "completed", false)
	f.recording(t, "新しい録画", "completed", false)
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET external = true WHERE id = $1", f.segmentIDs["取り込んだ録画"])
	require.NoError(t, err)
	// 録画ファイルは 3 つで、空き容量は 7 MiB。閾値を 7.5 MiB にすると、録画を 1 つ消せば足りる。
	f.setThreshold(t, 7<<20+512<<10)

	results := f.runOnce(t)
	require.Len(t, results, 1)
	assert.Equal(t, &capacity.PoolResult{PoolID: poolID, FreeBytes: 8 << 20, Deleted: 1, Low: false}, results[0])
	assert.Equal(t, []string{"取り込んだ録画", "新しい録画"}, f.names(t))
	_, err = os.Stat(filepath.Join(f.dir, "取り込んだ録画.m2ts"))
	require.NoError(t, err)
}

// TestRunOnceSkipsPools は、閾値を設定していないプールと、空き容量が閾値以上のプールでは、何も消さず、通知しないことを確認する。
func TestRunOnceSkipsPools(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		threshold *int64
	}{
		{name: "閾値を設定していない", threshold: nil},
		{name: "閾値が 0", threshold: new(int64(0))},
		{name: "空き容量が閾値以上", threshold: new(int64(9 << 20))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.recording(t, "録画", "completed", false)
			if tt.threshold != nil {
				f.setThreshold(t, *tt.threshold)
			}
			for _, result := range f.runOnce(t) {
				assert.Zero(t, result.Deleted)
				assert.False(t, result.Low)
			}
			assert.Equal(t, []string{"録画"}, f.names(t))
			assert.Empty(t, f.storageLowEvents(t))
			// 閾値がなくても、容量と空き容量は計測して残す。設定の行がなければ、既定値で作る (#957)。
			f.assertMeasured(t, poolID, diskSize-fileSize)
		})
	}
}

// TestRunOnceClearsMeasurementsOfUnmountedPools は、このインスタンスにマウントされていないプールの、前に計測した値を消すことを確認する (#957)。
// nekonote はどれもすべてのプールをマウントするので、マウントされていないプールは、設定から外したもの。
// 古い値を残すと、/metrics に、計測した時刻が古いままのプールが出続ける。
func TestRunOnceClearsMeasurementsOfUnmountedPools(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO storage_pools (id, priority, min_free_bytes, updated_at, total_bytes, free_bytes, measured_at)
		VALUES ('removed', 0, 1024, $1, 100, 50, $1)`, f.clock.Now().Add(-time.Hour))
	require.NoError(t, err)

	f.runOnce(t)
	assert.Equal(t, &measured{total: nil, free: nil, at: nil}, f.measurement(t, "removed"))
	// 設定は残す。
	var threshold int64
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT min_free_bytes FROM storage_pools WHERE id = 'removed'").Scan(&threshold))
	assert.EqualValues(t, 1024, threshold)
	f.assertMeasured(t, poolID, diskSize)
}

// TestRunOnceKeepsMeasurementWhenMeasuringFails は、空き容量を測れなければ、前に計測した値と時刻を書き換えず、エラーを返すことを確認する (#957)。
// 時刻が古いままになるので、/metrics から測れていないことが分かる。
func TestRunOnceKeepsMeasurementWhenMeasuringFails(t *testing.T) {
	t.Parallel()

	f := newFixtureWithFreeSpace(t, func(string) (uint64, error) { return 0, errors.New("statfs failed") })
	before := f.clock.Now().Add(-time.Hour)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO storage_pools (id, priority, min_free_bytes, updated_at, total_bytes, free_bytes, measured_at)
		VALUES ($1, 0, 0, $2, 100, 50, $2)`, poolID, before)
	require.NoError(t, err)

	_, err = f.manager.RunOnce(t.Context())
	require.Error(t, err)
	m := f.measurement(t, poolID)
	require.NotNil(t, m)
	assert.Equal(t, new(int64(100)), m.total)
	assert.Equal(t, new(int64(50)), m.free)
	require.NotNil(t, m.at)
	assert.True(t, m.at.Equal(before))
}

// TestRunOnceReportsLowStorageOnce は、消せる録画がなく、空き容量が閾値を下回ったままのときは、下回り始めたときだけ通知することを確認する。
func TestRunOnceReportsLowStorageOnce(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	protected := f.recording(t, "保護した録画", "completed", true)
	f.setThreshold(t, 9<<20+512<<10)

	for range 2 {
		results := f.runOnce(t)
		require.Len(t, results, 1)
		assert.Equal(t, &capacity.PoolResult{PoolID: poolID, FreeBytes: 9 << 20, Deleted: 0, Low: true}, results[0])
	}
	events := f.storageLowEvents(t)
	require.Len(t, events, 1, "it is reported only when the pool becomes low")
	assert.Equal(t, true, events[0]["stillLow"])

	// 保護を外して空きができると、不足を解消したことにし、次に下回ったら、また通知する。
	_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET protected = false WHERE id = $1", protected)
	require.NoError(t, err)
	assert.Equal(t, 1, f.runOnce(t)[0].Deleted)
	f.recording(t, "新しい録画", "completed", true)
	f.runOnce(t)
	assert.Len(t, f.storageLowEvents(t), 3)
}

// TestDeleteSkipsRecordingsProtectedMeanwhile は、消す候補に選んだ後に保護されたか、録画を始めた録画を、消さずに数えないことを確認する。
func TestDeleteSkipsRecordingsProtectedMeanwhile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		change string
	}{
		{name: "保護された", change: "UPDATE recordings SET protected = true WHERE id = $1"},
		{name: "録画を始めた", change: "UPDATE recordings SET state = 'recording' WHERE id = $1"},
		{name: "ほかで消された", change: "DELETE FROM recordings WHERE id = $1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID := f.recording(t, "録画", "completed", false)
			_, err := f.pool.Exec(t.Context(), tt.change, recordingID)
			require.NoError(t, err)

			deleted, err := f.manager.Delete(t.Context(), recordingID, poolID, false)
			require.NoError(t, err)
			assert.False(t, deleted)
			_, err = os.Stat(filepath.Join(f.dir, "録画.m2ts"))
			require.NoError(t, err, "the file is kept")
		})
	}
}

// TestRunOnceKeepsRecordingsWithoutFiles は、録画ファイルが見つからない録画を、消しても空きが増えないので消さないことを確認する。
// プールの実体がマウントされず、空のディレクトリを計測しているときに、録画の記録を消し続けないようにする (#513)。
func TestRunOnceKeepsRecordingsWithoutFiles(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.recording(t, "古い録画", "completed", false)
	f.recording(t, "後の録画", "completed", false)
	// マウントに失敗して、プールのディレクトリが空になった。
	entries, err := os.ReadDir(f.dir)
	require.NoError(t, err)
	for _, entry := range entries {
		require.NoError(t, os.RemoveAll(filepath.Join(f.dir, entry.Name())))
	}
	f.setThreshold(t, diskSize+1)

	results := f.runOnce(t)
	require.Len(t, results, 1)
	assert.Equal(t, &capacity.PoolResult{PoolID: poolID, FreeBytes: diskSize, Deleted: 0, Low: true}, results[0])
	assert.Equal(t, []string{"古い録画", "後の録画"}, f.names(t))
}

// TestRunOnceStopsWhenFreeSpaceDoesNotGrow は、録画を消しても空き容量が増えなければ、その回は消すのをやめることを確認する。
// スナップショットがあるときや、ファイルを開いたままの視聴者がいるときに、録画を次々に消さないようにする (#513)。
func TestRunOnceStopsWhenFreeSpaceDoesNotGrow(t *testing.T) {
	t.Parallel()

	f := newFixtureWithFreeSpace(t, func(string) (uint64, error) { return 1 << 20, nil })
	f.recording(t, "古い録画", "completed", false)
	f.recording(t, "次の録画", "completed", false)
	f.recording(t, "後の録画", "completed", false)
	f.setThreshold(t, 2<<20)

	results := f.runOnce(t)
	require.Len(t, results, 1)
	assert.Equal(t, &capacity.PoolResult{PoolID: poolID, FreeBytes: 1 << 20, Deleted: 1, Low: true}, results[0])
	assert.Equal(t, []string{"次の録画", "後の録画"}, f.names(t))
}

// TestRunOnceSkipsRecordingsWithoutFilesAndDeletesNext は、録画ファイルが見つからない録画を飛ばし、その次に古い録画から消すことを確認する。
// インポートした MP4 のような「その他のファイル」も、録画ファイルとして数える。
func TestRunOnceSkipsRecordingsWithoutFilesAndDeletesNext(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.recording(t, "見つからない録画", "completed", false)
	require.NoError(t, os.Remove(filepath.Join(f.dir, "見つからない録画.m2ts")))
	imported := f.recording(t, "取り込んだ録画", "completed", false)
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET kind = 'other' WHERE recording_id = $1 AND kind = 'segment'", imported)
	require.NoError(t, err)
	f.recording(t, "次の録画", "completed", false)
	f.recording(t, "最後の録画", "completed", false)
	// 録画ファイルは 3 つで、空き容量は 7 MiB。閾値を 8.5 MiB にすると、見つかる録画を古い順に 2 つ消せば足りる。
	f.setThreshold(t, 8<<20+512<<10)

	results := f.runOnce(t)
	require.Len(t, results, 1)
	assert.Equal(t, &capacity.PoolResult{PoolID: poolID, FreeBytes: 9 << 20, Deleted: 2, Low: false}, results[0])
	assert.Equal(t, []string{"見つからない録画", "最後の録画"}, f.names(t))
}

// TestRunOnceKeepsRecordingsWithUnremovableFiles は、ファイルを消せない録画 (ディレクトリに書き込む権限がないか、読み取り専用で
// マウントされている) の記録を消さず、消せる録画から消すことを確認する。録画の記録だけを消すと、空きは増えないまま、
// 確認するたびに次に古い録画の記録を失う。
func TestRunOnceKeepsRecordingsWithUnremovableFiles(t *testing.T) {
	t.Parallel()

	if os.Geteuid() <= 0 {
		t.Skip("the permissions of a directory do not restrict root, and Windows does not have them")
	}
	f := newFixture(t)
	readOnly := filepath.Join(f.dir, "消せない")
	require.NoError(t, os.Mkdir(readOnly, 0o755))
	f.recording(t, "消せない/古い録画", "completed", false)
	f.recording(t, "消せない/次の録画", "completed", false)
	f.recording(t, "消せる録画", "completed", false)
	require.NoError(t, os.Chmod(readOnly, 0o555))
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0o755) })
	f.setThreshold(t, diskSize)

	for _, deleted := range []int{1, 0} {
		results := f.runOnce(t)
		require.Len(t, results, 1)
		assert.Equal(t, &capacity.PoolResult{PoolID: poolID, FreeBytes: diskSize - 2*fileSize, Deleted: deleted, Low: true}, results[0])
		assert.Equal(t, []string{"消せない/古い録画", "消せない/次の録画"}, f.names(t))
	}
}

// TestRunOnceKeepsRecordingsWithUnreadableDirectory は、ファイルの 1 つが、入る権限のないディレクトリにある録画を消さないことを確認する。
// あるかどうかも分からないファイルを、ないものとして数えると、ほかのファイルと録画の記録だけを消し、そのファイルを残す。
func TestRunOnceKeepsRecordingsWithUnreadableDirectory(t *testing.T) {
	t.Parallel()

	if os.Geteuid() <= 0 {
		t.Skip("the permissions of a directory do not restrict root, and Windows does not have them")
	}
	f := newFixtureWithFreeSpace(t, func(string) (uint64, error) { return 0, nil })
	hidden := filepath.Join(f.dir, "入れない")
	require.NoError(t, os.Mkdir(hidden, 0o755))
	recordingID := f.recording(t, "録画", "completed", false)
	require.NoError(t, os.WriteFile(filepath.Join(hidden, "録画.mp4"), []byte("mp4"), 0o600))
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'other', $3, '入れない/録画.mp4', 3, $4, $4, $4)`, id.New(), recordingID, poolID, f.clock.Now())
	require.NoError(t, err)
	require.NoError(t, os.Chmod(hidden, 0o600))
	t.Cleanup(func() { _ = os.Chmod(hidden, 0o755) })
	f.setThreshold(t, diskSize)

	f.runOnce(t)

	assert.Equal(t, []string{"録画"}, f.names(t))
	assert.FileExists(t, filepath.Join(f.dir, "録画.m2ts"))
}

// TestRunOnceKeepsRecordingsWithoutFilesInPool は、セグメントがほかのプールにもまたがる録画を、閾値を下回ったプールにファイルが見つかるときだけ消すことを確認する (#2307)。
// ほかのプールのファイルだけが見つかる録画を消しても、閾値を下回ったプールの空きは増えず、ほかのプールのファイルと録画の記録を失う。
// 録画を消しても残すインポートしたファイル (external) も、見つかったファイルとして数えない。
func TestRunOnceKeepsRecordingsWithoutFilesInPool(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// removeFile は、閾値を下回ったプールの録画ファイルを外から消すかどうか。
		removeFile bool
		// externalFile は、閾値を下回ったプールにインポートしたファイル (external) を足すかどうか。
		externalFile bool
		threshold    int64
		want         *capacity.PoolResult
		wantNames    []string
	}{
		{
			name:       "閾値を下回ったプールのファイルが見つからない",
			removeFile: true,
			// ファイルが見つからないので、空き容量はディスクの大きさのまま。録画を消そうとするよう、それより大きくする。
			threshold: diskSize + 1,
			want:      &capacity.PoolResult{PoolID: poolID, FreeBytes: diskSize, Deleted: 0, Low: true},
			wantNames: []string{"またがる録画"},
		},
		{
			name:         "閾値を下回ったプールにインポートしたファイルだけが見つかる",
			removeFile:   true,
			externalFile: true,
			// インポートしたファイルが 1 つあるので、空き容量はディスクの大きさより 1 MiB 小さい。
			threshold: diskSize,
			want:      &capacity.PoolResult{PoolID: poolID, FreeBytes: diskSize - fileSize, Deleted: 0, Low: true},
			wantNames: []string{"またがる録画"},
		},
		{
			name:       "閾値を下回ったプールのファイルが見つかる",
			removeFile: false,
			// 録画ファイルが 1 つあるので、空き容量はディスクの大きさより 1 MiB 小さい。録画を消せば足りる。
			threshold: diskSize,
			want:      &capacity.PoolResult{PoolID: poolID, FreeBytes: diskSize, Deleted: 1, Low: false},
			wantNames: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixtureWithSubPool(t)
			recordingID := f.recording(t, "またがる録画", "completed", false)
			subSegmentID := f.subPoolSegment(t, recordingID, "またがる録画の続き")
			if tt.removeFile {
				require.NoError(t, os.Remove(filepath.Join(f.dir, "またがる録画.m2ts")))
			}
			if tt.externalFile {
				require.NoError(t, os.WriteFile(filepath.Join(f.dir, "取り込んだファイル.m2ts"), make([]byte, fileSize), 0o600))
				_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at, external)
					VALUES ($1, $2, 'segment', $3, '取り込んだファイル.m2ts', $4, $5, $5, $5, true)`, id.New(), recordingID, poolID, fileSize, f.clock.Now())
				require.NoError(t, err)
			}
			f.setThreshold(t, tt.threshold)

			results := f.runOnce(t)
			require.Len(t, results, 1)
			assert.Equal(t, tt.want, results[0])
			assert.Equal(t, tt.wantNames, f.names(t))
			_, err := os.Stat(filepath.Join(f.subDir, "またがる録画の続き.m2ts"))
			var count int
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM recording_files WHERE id = $1", subSegmentID).Scan(&count))
			if tt.removeFile {
				// ほかのプールのファイルと、その記録は残す。
				require.NoError(t, err)
				assert.Equal(t, 1, count)
			} else {
				require.ErrorIs(t, err, fs.ErrNotExist)
				assert.Equal(t, 0, count)
			}
		})
	}
}
