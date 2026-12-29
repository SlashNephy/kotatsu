package library_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/library"
)

// externalPool は、ディスクが外れることのあるプール。
const externalPool = "external"

// poolState は、externalPool のディレクトリの状態。
type poolState int

const (
	// poolEmpty は、空のマウントポイントだけが残っている状態。
	poolEmpty poolState = iota
	// poolAbsent は、設定したディレクトリがない状態。
	poolAbsent
	// poolInUse は、ほかのファイルがある状態。
	poolInUse
	// poolUnconfigured は、このインスタンスの設定にプールがない状態。
	poolUnconfigured
)

// withExternalPool は、状態 state の externalPool も設定した library に差し替える。poolID のプールには、いつもほかの録画のファイルがある。
func (f *fixture) withExternalPool(t *testing.T, state poolState) {
	t.Helper()

	require.NoError(t, os.WriteFile(filepath.Join(f.dir, "ほかの録画.m2ts"), []byte("ts"), 0o600))
	pools := map[string]string{poolID: f.dir}
	external := filepath.Join(t.TempDir(), "external")
	switch state {
	case poolEmpty:
		require.NoError(t, os.Mkdir(external, 0o755))
		pools[externalPool] = external
	case poolAbsent:
		pools[externalPool] = external
	case poolInUse:
		require.NoError(t, os.Mkdir(external, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(external, "ほかの録画.m2ts"), []byte("ts"), 0o600))
		pools[externalPool] = external
	case poolUnconfigured:
	}
	store := kago.New(pools, nil).WithDataDir(f.dataRoot).WithTimeshiftDir(f.timeshiftRoot)
	f.library = library.New(f.clock, audit.NewRecorder(f.clock), store, slog.New(slog.DiscardHandler))
}

// TestMissingInUnavailablePool は、ディレクトリが空か開けないプールのセグメントを、見つからないとはみなさず、頼まれても記録を消さないことを確認する (#3225)。
// ディスクが外れているだけなら、つなぎ直せばファイルは戻るが、消した記録と生成ファイルは戻らない。ほかのプールの見つからないセグメントは、今までどおり扱う。
func TestMissingInUnavailablePool(t *testing.T) {
	t.Parallel()

	inMain := func(exists bool) segment { return segment{pool: poolID, path: segmentA, exists: exists} }
	inExternal := segment{pool: externalPool, path: segmentB, exists: false}
	kept := &library.CleanUpResult{Deleted: false, PrunedSegments: 0}
	tests := []struct {
		name     string
		state    poolState
		segments []segment
		// wantUnavailable は、中を確認できないプールとして返すもの。
		wantUnavailable []string
		// wantMissing は、見つからない録画として返すセグメントの数。0 なら返さない。
		wantMissing int
		want        *library.CleanUpResult
		wantFiles   int
		wantActions []string
	}{
		{
			name: "空のプールにすべてある", state: poolEmpty, segments: []segment{inExternal},
			wantUnavailable: []string{externalPool}, wantMissing: 0, want: kept, wantFiles: 1, wantActions: []string{},
		},
		{
			name: "ディレクトリのないプールにすべてある", state: poolAbsent, segments: []segment{inExternal},
			wantUnavailable: []string{externalPool}, wantMissing: 0, want: kept, wantFiles: 1, wantActions: []string{},
		},
		{
			name: "空のプールに一部があり、残りは見つかる", state: poolEmpty, segments: []segment{inMain(true), inExternal},
			wantUnavailable: []string{externalPool}, wantMissing: 0, want: kept, wantFiles: 2, wantActions: []string{},
		},
		{
			name: "空のプールに一部があり、残りは見つからない", state: poolEmpty, segments: []segment{inMain(false), inExternal},
			wantUnavailable: []string{externalPool}, wantMissing: 1, want: &library.CleanUpResult{Deleted: false, PrunedSegments: 1}, wantFiles: 1,
			wantActions: []string{"recording.missing_segments_removed"},
		},
		{
			name: "空のプールがあっても、ほかのプールの録画は見つからない", state: poolEmpty, segments: []segment{inMain(false)},
			wantUnavailable: []string{}, wantMissing: 1, want: &library.CleanUpResult{Deleted: true, PrunedSegments: 0}, wantFiles: 0, wantActions: []string{deletedAction},
		},
		{
			name: "ほかのファイルがあるプールで、録画のファイルだけがない", state: poolInUse, segments: []segment{inExternal},
			wantUnavailable: []string{}, wantMissing: 1, want: &library.CleanUpResult{Deleted: true, PrunedSegments: 0}, wantFiles: 0, wantActions: []string{deletedAction},
		},
		{
			name: "設定にないプールにすべてある", state: poolUnconfigured, segments: []segment{inExternal},
			wantUnavailable: []string{}, wantMissing: 0, want: kept, wantFiles: 1, wantActions: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.withExternalPool(t, tt.state)
			recordingID := f.segmented(t, time.Hour, false, tt.segments...)

			wantMissing := []*library.MissingRecording{}
			if tt.wantMissing > 0 {
				wantMissing = append(wantMissing, &library.MissingRecording{
					RecordingID: recordingID, Segments: len(tt.segments), MissingSegments: tt.wantMissing, DeletesRecording: tt.want.Deleted,
				})
			}
			missing, err := f.library.FindMissing(t.Context(), f.pool)
			require.NoError(t, err)
			assert.Equal(t, wantMissing, missing, domain.InvariantUnavailablePoolKept)
			unavailable, err := f.library.UnavailablePools(t.Context(), f.pool)
			require.NoError(t, err)
			assert.Equal(t, tt.wantUnavailable, unavailable)

			inserter, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
			require.NoError(t, err)
			got, err := f.library.CleanUpMissing(t.Context(), f.pool, inserter, audit.User(f.userID), recordingID)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantFiles, f.files(t, recordingID), domain.InvariantUnavailablePoolKept)
			assert.Equal(t, tt.wantActions, f.actions(t, recordingID))
			// 記録が残るセグメントの生成ファイルは、データディレクトリに残る。
			entries, err := os.ReadDir(f.dataRoot)
			require.NoError(t, err)
			assert.Len(t, entries, tt.wantFiles)
		})
	}
}

// TestCleanUpMissingKeepsVideoInUnavailablePool は、セグメントが 1 つも見つからず、変換した動画のプールの中を確認できないとき、
// 動画が残っているとみなして録画を残すことを確認する (#3225、#3301)。プールの中を確認でき、動画がなければ、録画ごと消す。
func TestCleanUpMissingKeepsVideoInUnavailablePool(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		state poolState
		want  *library.CleanUpResult
	}{
		{name: "空のプール", state: poolEmpty, want: &library.CleanUpResult{Deleted: false, PrunedSegments: 1}},
		{name: "ディレクトリのないプール", state: poolAbsent, want: &library.CleanUpResult{Deleted: false, PrunedSegments: 1}},
		{name: "設定にないプール", state: poolUnconfigured, want: &library.CleanUpResult{Deleted: false, PrunedSegments: 1}},
		{name: "ほかのファイルがあるプール", state: poolInUse, want: &library.CleanUpResult{Deleted: true, PrunedSegments: 0}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.withExternalPool(t, tt.state)
			recordingID := f.segmented(t, time.Hour, false, segment{pool: poolID, path: segmentA, exists: false})
			f.addOther(t, recordingID, segment{pool: externalPool, path: "a.720p.mp4", exists: false})

			missing, err := f.library.FindMissing(t.Context(), f.pool)
			require.NoError(t, err)
			require.Len(t, missing, 1)
			assert.Equal(t, tt.want.Deleted, missing[0].DeletesRecording, domain.InvariantRemainingVideoKept)

			inserter, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
			require.NoError(t, err)
			got, err := f.library.CleanUpMissing(t.Context(), f.pool, inserter, audit.User(f.userID), recordingID)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got, domain.InvariantRemainingVideoKept)
		})
	}
}
