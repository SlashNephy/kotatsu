package capacity_test

import (
	"os"
	"path/filepath"
	"testing"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/capacity"
)

// candidateIDs は、プール id の削除候補の録画の ID を、消す順に返す。
func (f *fixture) candidateIDs(t *testing.T, id string, limit int32) []uuid.UUID {
	t.Helper()

	candidates, err := capacity.NewFinder(f.pool, f.store).List(t.Context(), id, limit)
	require.NoError(t, err)
	ids := make([]uuid.UUID, 0, len(candidates))
	for _, c := range candidates {
		assert.EqualValues(t, fileSize, c.Size)
		ids = append(ids, c.RecordingID)
	}

	return ids
}

// TestFinderListMatchesDeletion は、削除候補が、消さない録画 (保護したもの、録画中のもの、ファイルの見つからないもの、
// インポートしたファイルしか持たないもの) を除いて古い順に並び、空き容量が足りなくなったときに実際に消える録画と一致することを確認する (#3274)。
func TestFinderListMatchesDeletion(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	f.recording(t, "保護した録画", "completed", true)
	f.recording(t, "ファイルのない録画", "completed", false)
	require.NoError(t, os.Remove(filepath.Join(f.dir, "ファイルのない録画.m2ts")))
	f.recording(t, "取り込んだ録画", "completed", false)
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET external = true WHERE id = $1", f.segmentIDs["取り込んだ録画"])
	require.NoError(t, err)
	first := f.recording(t, "最も古い録画", "completed", false)
	f.recording(t, "録画中の録画", "recording", false)
	second := f.recording(t, "失敗した録画", "failed", false)
	third := f.recording(t, "残る録画", "completed", false)
	// 録画ファイルは 6 つで、空き容量は 4 MiB。閾値を 5.5 MiB にすると、録画を 2 つ消せば足りる。
	f.setThreshold(t, 5<<20+512<<10)

	assert.Equal(t, []uuid.UUID{first, second, third}, f.candidateIDs(t, poolID, 10))
	assert.Equal(t, []uuid.UUID{first, second}, f.candidateIDs(t, poolID, 2))

	results := f.runOnce(t)
	require.Len(t, results, 1)
	assert.Equal(t, 2, results[0].Deleted)
	assert.Equal(t, []string{"保護した録画", "ファイルのない録画", "取り込んだ録画", "録画中の録画", "残る録画"}, f.names(t))
	assert.Equal(t, []uuid.UUID{third}, f.candidateIDs(t, poolID, 10))
}

// TestFinderListReadsPastSkipped は、消せない録画を飛ばした分だけ続きを読み、求めた件数まで返すことを確認する (#3274)。
func TestFinderListReadsPastSkipped(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	for _, name := range []string{"ファイルのない録画1", "ファイルのない録画2", "ファイルのない録画3"} {
		f.recording(t, name, "completed", false)
		require.NoError(t, os.Remove(filepath.Join(f.dir, name+".m2ts")))
	}
	first := f.recording(t, "録画1", "completed", false)
	second := f.recording(t, "録画2", "completed", false)
	f.recording(t, "録画3", "completed", false)
	f.setThreshold(t, 1<<20)

	assert.Equal(t, []uuid.UUID{first, second}, f.candidateIDs(t, poolID, 2))
}

// TestFinderListWithoutDeletion は、録画を自動で消さないプールでは、削除候補を返さないことを確認する (#3274)。
func TestFinderListWithoutDeletion(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		threshold *int64
		pool      string
	}{
		{name: "閾値を設定していない", threshold: nil, pool: poolID},
		{name: "閾値が 0", threshold: new(int64(0)), pool: poolID},
		{name: "マウントしていないプール", threshold: new(int64(1 << 20)), pool: "unmounted"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.recording(t, "録画", "completed", false)
			if tt.threshold != nil {
				f.setThreshold(t, *tt.threshold)
			}

			assert.Empty(t, f.candidateIDs(t, tt.pool, 10))
		})
	}
}

// TestFinderListCountsOnlyThePool は、セグメントがプールにまたがる録画の大きさに、ほかのプールのファイルを数えないことを確認する (#2307)。
func TestFinderListCountsOnlyThePool(t *testing.T) {
	t.Parallel()

	f := newFixtureWithSubPool(t)
	recordingID := f.recording(t, "またがる録画", "completed", false)
	f.subPoolSegment(t, recordingID, "続き")
	f.setThreshold(t, 1<<20)

	assert.Equal(t, []uuid.UUID{recordingID}, f.candidateIDs(t, poolID, 10))
}
