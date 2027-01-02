package capacity_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/capacity"
)

const (
	mib = int64(1) << 20
	gib = int64(1) << 30
	// recordingRate は、1 つの録画が 1 秒に書く大きさ (地上波の約 17 Mbps)。
	recordingRate = 2_200_000
)

// release は、消したファイルの大きさが、時刻 at に空きへ戻ることを表す。
type release struct {
	at    time.Time
	bytes int64
}

// simDisk は、消したファイルの空きが遅れて戻り、録画の書き込みで空きが減り続けるファイルシステムをまねる。
type simDisk struct {
	f    *fixture
	size int64
	// writers は、録画中の録画の数。どれも recordingRate で書く。
	writers int64
	// writtenSince は、録画中の録画が書き始めた時刻。
	writtenSince time.Time
	// releaseAt は、大きさ bytes のファイルを時刻 now に消したとき、空きへ戻る時刻を返す。戻らないなら false を返す。
	releaseAt func(now time.Time, bytes int64) (time.Time, bool)
	// files は、前に計測したときにあったファイルの大きさ。
	files map[string]int64
	// held は、消しても空きへ戻っていない大きさ。
	held     int64
	releases []release
	// last は、前に計測した空き容量。
	last int64
	// masked は、ファイルを消した直後の計測で、空きが増えていなかった回数。
	masked int
}

// random は、種から決まった順に数を返す乱数 (SplitMix64)。
type random uint64

func (r *random) intN(n int64) int64 {
	*r += 0x9E3779B97F4A7C15
	z := uint64(*r)
	z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
	z = (z ^ (z >> 27)) * 0x94D049BB133111EB

	return int64((z^(z>>31))>>1) % n
}

// newSimulation は、空き容量を simDisk で計測するフィクスチャを作る。容量の管理が待つ間は、時計を進める。
func newSimulation(t *testing.T, size int64) *simDisk {
	t.Helper()

	d := &simDisk{size: size, files: map[string]int64{}, releaseAt: func(now time.Time, _ int64) (time.Time, bool) { return now, true }}
	d.f = newFixtureWithFreeSpace(t, d.freeSpace)
	d.writtenSince = d.f.clock.Now()
	d.f.wait = func(_ context.Context, wait time.Duration) error {
		d.f.clock.Advance(wait)

		return nil
	}

	return d
}

func (d *simDisk) freeSpace(dir string) (uint64, error) {
	now := d.f.clock.Now()
	files := map[string]int64{}
	used := int64(0)
	err := filepath.WalkDir(dir, func(name string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		files[name] = info.Size()
		used += info.Size()

		return nil
	})
	if err != nil {
		return 0, err
	}
	deleted := false
	for name, bytes := range d.files {
		if _, ok := files[name]; ok {
			continue
		}
		deleted = true
		d.held += bytes
		if at, ok := d.releaseAt(now, bytes); ok {
			d.releases = append(d.releases, release{at: at, bytes: bytes})
		}
	}
	d.files = files
	pending := []release{}
	for _, r := range d.releases {
		if r.at.After(now) {
			pending = append(pending, r)

			continue
		}
		d.held -= r.bytes
	}
	d.releases = pending
	free := max(d.size-used-d.held-d.writers*recordingRate*int64(now.Sub(d.writtenSince).Seconds()), 0)
	if deleted && free <= d.last {
		d.masked++
	}
	d.last = free

	return uint64(free), nil
}

// add は、大きさ bytes の、終わった録画を足す。ファイルは、大きさだけを持つスパースファイルにする。
func (d *simDisk) add(t *testing.T, bytes int64) {
	t.Helper()

	recordingID, now := id.New(), d.f.clock.Now()
	path := recordingID.String() + ".m2ts"
	_, err := d.f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, recorded_from, created_at, updated_at) VALUES ($1, NULL, $2, NULL, $3, '', $4, $4, 'completed', false, $4, $4, $4)`,
		recordingID, serviceID, path, now)
	require.NoError(t, err)
	file, err := os.Create(filepath.Join(d.f.dir, path))
	require.NoError(t, err)
	require.NoError(t, file.Truncate(bytes))
	require.NoError(t, file.Close())
	_, err = d.f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'segment', $3, $4, $5, $6, $6, $6)`, id.New(), recordingID, poolID, path, bytes, now)
	require.NoError(t, err)
}

// run は、確認を 1 回流し、次の確認の時刻まで時計を進めて、結果を返す。
func (d *simDisk) run(t *testing.T) *capacity.PoolResult {
	t.Helper()

	next := d.f.clock.Now().Add(capacity.CheckInterval)
	results := d.f.runOnce(t)
	require.Len(t, results, 1)
	if now := d.f.clock.Now(); now.Before(next) {
		d.f.clock.Advance(next.Sub(now))
	}

	return results[0]
}

// never は、消したファイルの空きが戻らない (スナップショットなど) ことを表す。
func never(time.Time, int64) (time.Time, bool) { return time.Time{}, false }

// TestRunOnceStopsFutileDeletions は、消しても空きが増えないプールで、3 件で消すのをやめ、間隔を延ばしながら 1 件ずつ試すことを確認する (no-futile-deletion)。
func TestRunOnceStopsFutileDeletions(t *testing.T) {
	t.Parallel()

	const count = 40
	d := newSimulation(t, 400*gib)
	d.releaseAt = never
	for range count {
		d.add(t, 4*gib)
	}
	d.f.setThreshold(t, 300*gib)
	started := d.f.clock.Now()
	// lostUntil は、elapsed まで確認を続け、それまでに失った録画の数を返す。
	lostUntil := func(elapsed time.Duration) int {
		for d.f.clock.Now().Sub(started) < elapsed {
			result := d.run(t)
			assert.True(t, result.Low)
		}

		return count - len(d.f.names(t))
	}

	assert.Equal(t, 3, lostUntil(30*time.Minute), domain.InvariantNoFutileDeletion)
	// 止めてから 30 分後に 1 件目を試し、間隔を倍に延ばす。6 時間に延びるまでの 1 日で、試すのは 7 件まで。
	day := lostUntil(24 * time.Hour)
	assert.LessOrEqual(t, day, 10, domain.InvariantNoFutileDeletion)
	assert.Greater(t, day, 3)
	// その後は 6 時間ごとに 1 件。
	assert.LessOrEqual(t, lostUntil(72*time.Hour), day+8, domain.InvariantNoFutileDeletion)

	// 消したときだけ通知し、止めた回からは、止めていることを伝える。
	events := d.f.storageLowEvents(t)
	require.Len(t, events, count-len(d.f.names(t)))
	for i, event := range events {
		assert.Equal(t, i >= 2, event["deletionPaused"], "event %d", i)
	}
}

// TestRunOnceResumesDeletions は、消すのをやめたプールで、また消し始める条件を確認する。
func TestRunOnceResumesDeletions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// change は、消すのをやめた後に起きること。
		change func(t *testing.T, d *simDisk)
		// wantDeleted は、次の確認で消す録画の数。
		wantDeleted int
		wantPaused  bool
	}{
		{name: "何も変わらない", change: func(*testing.T, *simDisk) {}, wantDeleted: 0, wantPaused: true},
		{
			name: "スナップショットを消して、消した分の空きが戻る",
			change: func(_ *testing.T, d *simDisk) {
				d.held, d.releaseAt = 0, func(now time.Time, _ int64) (time.Time, bool) { return now, true }
			},
			// 空きは 20 + 12 GiB。閾値の 50 GiB まで、4 GiB の録画を 5 件消す。
			wantDeleted: 5, wantPaused: false,
		},
		{
			name: "ほかの書き込みで空きが減った後に、消した分の空きが戻る",
			change: func(t *testing.T, d *simDisk) {
				t.Helper()
				d.add(t, 10*gib)
				require.True(t, d.run(t).Paused)
				d.held -= 7 * gib
			},
			wantDeleted: 1, wantPaused: false,
		},
		{
			name:        "消した分の半分に満たない空きが戻る",
			change:      func(_ *testing.T, d *simDisk) { d.held -= 5 * gib },
			wantDeleted: 0, wantPaused: true,
		},
		{
			name:        "管理者がプールの設定を保存する",
			change:      func(t *testing.T, d *simDisk) { t.Helper(); d.f.setThreshold(t, 50*gib) },
			wantDeleted: 1, wantPaused: false,
		},
		{
			name: "間隔が過ぎ、試した 1 件で空きが増える",
			change: func(_ *testing.T, d *simDisk) {
				d.releaseAt = func(now time.Time, _ int64) (time.Time, bool) { return now, true }
				d.f.clock.Advance(30 * time.Minute)
			},
			// 空きは 20 GiB。閾値の 50 GiB まで、4 GiB の録画を 8 件消す。
			wantDeleted: 8, wantPaused: false,
		},
		{
			name:        "間隔が過ぎ、試した 1 件でも空きが増えない",
			change:      func(_ *testing.T, d *simDisk) { d.f.clock.Advance(30 * time.Minute) },
			wantDeleted: 1, wantPaused: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			d := newSimulation(t, 100*gib)
			d.releaseAt = never
			for range 20 {
				d.add(t, 4*gib)
			}
			d.f.setThreshold(t, 50*gib)
			for range 3 {
				assert.Equal(t, 1, d.run(t).Deleted)
			}
			require.True(t, d.run(t).Paused)

			tt.change(t, d)
			result := d.run(t)
			assert.Equal(t, tt.wantDeleted, result.Deleted, domain.InvariantNoFutileDeletion)
			assert.Equal(t, tt.wantPaused, result.Paused, domain.InvariantNoFutileDeletion)
		})
	}
}

// TestRunOnceKeepsPausedAfterRestart は、消すのをやめたことを DB に残し、nekonote を起動し直しても消さないことを確認する。
func TestRunOnceKeepsPausedAfterRestart(t *testing.T) {
	t.Parallel()

	d := newSimulation(t, 100*gib)
	d.releaseAt = never
	for range 20 {
		d.add(t, 4*gib)
	}
	d.f.setThreshold(t, 50*gib)
	for range 10 {
		// 起動した直後にも確認するので、間隔を空けずに確認する。
		d.f.restart()
		d.f.runOnce(t)
	}
	assert.Len(t, d.f.names(t), 17, domain.InvariantNoFutileDeletion)
}

// TestRunOnceCountsInterruptedDeletions は、空きが増えるのを待つ間に nekonote が止まることが続いても、消し続けないことを確認する。
func TestRunOnceCountsInterruptedDeletions(t *testing.T) {
	t.Parallel()

	d := newSimulation(t, 100*gib)
	d.releaseAt = never
	for range 20 {
		d.add(t, 4*gib)
	}
	d.f.setThreshold(t, 50*gib)
	d.f.wait = func(context.Context, time.Duration) error { return context.Canceled }
	for range 10 {
		d.f.restart()
		_, _ = d.f.manager.RunOnce(t.Context())
	}
	assert.Len(t, d.f.names(t), 17, domain.InvariantNoFutileDeletion)
}

// TestRunOnceCountsSmallDeletionsBySize は、空きの増え方が見えにくい小さな録画では、件数ではなく大きさの合計で、消すのをやめることを確認する。
func TestRunOnceCountsSmallDeletionsBySize(t *testing.T) {
	t.Parallel()

	d := newSimulation(t, 100*gib)
	d.releaseAt = never
	for range 10 {
		d.add(t, 100*mib)
	}
	d.add(t, 90*gib)
	d.f.setThreshold(t, 50*gib)
	// 768 MiB に達する 8 件目で止める。
	for range 7 {
		assert.False(t, d.run(t).Paused)
	}
	assert.True(t, d.run(t).Paused, domain.InvariantNoFutileDeletion)
	assert.Zero(t, d.run(t).Deleted, domain.InvariantNoFutileDeletion)
}

// assertMasked は、消した直後の計測だけでは増えて見えない場面が、模擬で実際に起きていることを確認する。
// masked は、組ごとの、そのような削除の数。DB がなくて飛ばした組 (-1) があれば、確認しない。
func assertMasked(t *testing.T, masked []int) {
	t.Helper()

	if slices.Contains(masked, -1) {
		return
	}
	total := 0
	for _, n := range masked {
		total += n
	}
	assert.Greater(t, total, 100)
	t.Logf("the free space did not grow right after %d deletions", total)
}

// TestRunOnceKeepsDeletingWhileRecording は、録画の書き込みで空きが減り続け、消した空きが遅れて戻る普通の環境では、
// 消すのをやめないことを、乱数で作った録画と書き込みで確認する。
func TestRunOnceKeepsDeletingWhileRecording(t *testing.T) {
	t.Parallel()

	const (
		seeds     = 24
		slot      = 30 * time.Minute
		days      = 2
		threshold = 60 * gib
	)
	// masked は、組ごとの、消した直後に空きが増えて見えなかった削除の数。終わりまで流していない組は -1 のままにする。
	masked := slices.Repeat([]int{-1}, seeds)
	t.Cleanup(func() { assertMasked(t, masked) })
	for seed := range uint64(seeds) {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) {
			t.Parallel()

			r := new(random(seed))
			d := newSimulation(t, 400*gib)
			// 空きの戻り方。すぐ、ZFS (約 5 秒ごと)、btrfs (約 30 秒ごと)。視聴者が開いているファイルは、見終わるまで戻らない。
			commit := []time.Duration{0, 5 * time.Second, 30 * time.Second}[seed%3]
			// closedAt は、2 人の視聴者がそれぞれ、開いたファイルを閉じる時刻。
			closedAt := [2]time.Time{}
			d.releaseAt = func(now time.Time, _ int64) (time.Time, bool) {
				at := now
				if commit > 0 {
					at = now.Truncate(commit).Add(commit)
				}
				if viewer := r.intN(16); viewer < 2 && !closedAt[viewer].After(now) {
					at = at.Add(time.Duration(r.intN(120)) * time.Minute)
					closedAt[viewer] = at
				}

				return at, true
			}
			size := func() int64 {
				switch r.intN(4) {
				case 0:
					// 5 分の番組か、途中で失敗した録画。
					return 1 + r.intN(600*mib)
				default:
					return recordingRate * 1800 * (1 + r.intN(4))
				}
			}
			for used := int64(0); used < 330*gib; {
				bytes := size()
				d.add(t, bytes)
				d.f.clock.Advance(time.Second)
				used += bytes
			}
			d.f.setThreshold(t, threshold)

			deleted := 0
			for range days * 24 * int(time.Hour/slot) {
				d.writers, d.writtenSince = r.intN(9), d.f.clock.Now()
				for range int(slot / capacity.CheckInterval) {
					result := d.run(t)
					deleted += result.Deleted
					require.False(t, result.Paused, "%s: paused after %d deletions", domain.InvariantNoFutileDeletion, deleted)
				}
				// 録画を終え、書いた分がファイルになる。
				elapsed := int64(d.f.clock.Now().Sub(d.writtenSince).Seconds())
				for range d.writers {
					d.add(t, recordingRate*elapsed)
				}
				d.writers = 0
			}
			assert.Greater(t, deleted, 20)
			masked[seed] = d.masked
		})
	}
}

// TestRunOnceCountsGrowthDespiteWrites は、消した空きが戻るまでの間に、録画の書き込みで空きが減っても、計測のたびに増えた分だけを足して
// 空きが増えたとみなし、消し続けることを確認する。消す前と後の空き容量の差は、消したファイルの大きさの半分に届かない。
func TestRunOnceCountsGrowthDespiteWrites(t *testing.T) {
	t.Parallel()

	const (
		commit = 30 * time.Second
		size   = 600 * mib
	)
	d := newSimulation(t, 100*gib)
	d.releaseAt = func(now time.Time, _ int64) (time.Time, bool) { return now.Truncate(commit).Add(commit), true }
	for range 40 {
		d.add(t, size)
	}
	d.add(t, 60*gib)
	d.f.setThreshold(t, 50*gib)
	d.writers, d.writtenSince = 8, d.f.clock.Now()
	require.Less(t, size-d.writers*recordingRate*int64(commit.Seconds()), size/2)

	for range 3 {
		result := d.run(t)
		assert.False(t, result.Paused, domain.InvariantNoFutileDeletion)
		assert.Greater(t, result.Deleted, 1)
	}
}

// TestRunOnceFinishesBeforeNextCheck は、空きが遅れて戻るプールで多くの録画を消すときも、ジョブの時間の上限までに確認を終え、
// 残りを次の確認で消すことを確認する。
func TestRunOnceFinishesBeforeNextCheck(t *testing.T) {
	t.Parallel()

	d := newSimulation(t, 400*gib)
	d.releaseAt = func(now time.Time, _ int64) (time.Time, bool) {
		return now.Truncate(30 * time.Second).Add(30 * time.Second), true
	}
	for range 80 {
		d.add(t, 4*gib)
	}
	// 空きは 80 GiB。閾値まで、4 GiB の録画を 20 件消す。
	d.f.setThreshold(t, 160*gib)
	deleted := 0
	for range 5 {
		started := d.f.clock.Now()
		results := d.f.runOnce(t)
		require.Len(t, results, 1)
		assert.Less(t, d.f.clock.Now().Sub(started), new(capacity.CheckWorker).Timeout(nil))
		assert.False(t, results[0].Paused, domain.InvariantNoFutileDeletion)
		deleted += results[0].Deleted
	}
	assert.Equal(t, 20, deleted)
}

// TestSaveStoragePoolUnfreedKeepsNewerSettings は、確認の途中で管理者がプールの設定を保存したら、消すのをやめた記録を書かないことを確認する。
func TestSaveStoragePoolUnfreedKeepsNewerSettings(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.setThreshold(t, 1)
	old := f.clock.Now()
	f.clock.Advance(time.Second)
	f.setThreshold(t, 2)
	now := f.clock.Now()
	require.NoError(t, sqlc.New(f.pool).SaveStoragePoolUnfreed(t.Context(), sqlc.SaveStoragePoolUnfreedParams{
		Bytes: 3 * gib, CountedBytes: 768 * mib, At: &now, FreeBytes: new(gib), PausedAt: &now, ID: poolID, SettingsUpdatedAt: old,
	}))
	assert.Equal(t, 1, f.countPools(t, "deletion_paused_at IS NULL AND unfreed_bytes = 0"))
}
