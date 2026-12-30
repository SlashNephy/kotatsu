package library_test

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/library"
	"github.com/SlashNephy/kotatsu/internal/usecase/thumbnail"
)

// segmentA と segmentB は、テストの録画のセグメントのファイル名。
const (
	segmentA = "a.m2ts"
	segmentB = "b.m2ts"
)

// segment は、テストの録画のセグメント。exists なら、ファイルを作る。
type segment struct {
	pool   string
	path   string
	exists bool
}

// segmented は、セグメント segments を持つ録画を作る。各セグメントには、データディレクトリにインデックスも置く。
func (f *fixture) segmented(t *testing.T, ago time.Duration, protected bool, segments ...segment) uuid.UUID {
	t.Helper()

	recordingID := id.New()
	at := f.clock.Now().Add(-ago)
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, recorded_from, created_at, updated_at)
		VALUES ($1, NULL, $2, NULL, '録画', '', $3, $3, 'completed', $4, $3, $3, $3)`, recordingID, serviceID, at, protected)
	require.NoError(t, err)
	for i, s := range segments {
		if s.exists {
			require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(f.dir, s.path)), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, s.path), []byte("ts"), 0o600))
		}
		started := at.Add(time.Duration(i) * time.Minute)
		// 生成ファイルは、セグメントのファイルがなくても、データディレクトリに残っている。
		segmentID := id.New()
		require.NoError(t, os.MkdirAll(filepath.Join(f.dataRoot, segmentID.String()), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(f.dataRoot, kago.IndexLocation(segmentID).Path), []byte("index"), 0o600))
		_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
			VALUES ($1, $2, 'segment', $3, $4, 2, $5, $5, $5)`, segmentID, recordingID, s.pool, s.path, started)
		require.NoError(t, err)
	}

	return recordingID
}

func (f *fixture) files(t *testing.T, recordingID uuid.UUID) int {
	t.Helper()

	var n int
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM recording_files WHERE recording_id = $1", recordingID).Scan(&n))

	return n
}

// TestFindMissing は、セグメントのファイルが見つからない録画だけを、新しい順に返し、
// マウントしていないプールのセグメントは見つからないとはみなさないことを確認する。
func TestFindMissing(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	present := f.segmented(t, 3*time.Hour, false, segment{pool: poolID, path: "present.m2ts", exists: true})
	allGone := f.segmented(t, 2*time.Hour, false, segment{pool: poolID, path: "gone.m2ts", exists: false})
	partial := f.segmented(t, time.Hour, false,
		segment{pool: poolID, path: "partial1.m2ts", exists: true}, segment{pool: poolID, path: "partial2.m2ts", exists: false})
	unmounted := f.segmented(t, 4*time.Hour, false, segment{pool: "remote", path: "remote.m2ts", exists: false})

	got, err := f.library.FindMissing(t.Context(), f.pool)
	require.NoError(t, err)
	assert.Equal(t, []*library.MissingRecording{
		{RecordingID: partial, Segments: 2, MissingSegments: 1, DeletesRecording: false},
		{RecordingID: allGone, Segments: 1, MissingSegments: 1, DeletesRecording: true},
	}, got)
	assert.NotContains(t, []uuid.UUID{got[0].RecordingID, got[1].RecordingID}, present)
	assert.NotContains(t, []uuid.UUID{got[0].RecordingID, got[1].RecordingID}, unmounted)
}

// TestCleanUpMissingRecordsGaps は、記録を消したセグメントの時間を、録画の途切れた区間に足すことを確認する。
// 足さないと、その後の CM の区間、字幕、実況の位置が、消したセグメントの長さだけずれる。
func TestCleanUpMissingRecordsGaps(t *testing.T) {
	t.Parallel()

	const (
		partial    = "partial"
		withErrors = "completed_with_errors"
	)
	// span は、録画の始まりからの分。
	type span struct{ from, to int }
	type file struct {
		span

		exists bool
	}
	tests := []struct {
		name      string
		state     string
		gaps      []span
		files     []file
		want      []span
		wantState string
	}{
		{name: "先頭", state: completed, files: []file{{span{0, 10}, false}, {span{10, 30}, true}}, want: []span{{0, 10}}, wantState: partial},
		{name: "途中", state: withErrors, files: []file{{span{0, 10}, true}, {span{10, 20}, false}, {span{20, 30}, true}}, want: []span{{10, 20}}, wantState: partial},
		{name: "末尾", state: completed, files: []file{{span{0, 10}, true}, {span{10, 30}, false}}, want: []span{{10, 30}}, wantState: partial},
		{
			name: "前からある途切れた区間とつながる", state: partial, gaps: []span{{10, 12}},
			files: []file{{span{0, 10}, true}, {span{12, 20}, false}, {span{20, 30}, true}}, want: []span{{10, 20}}, wantState: partial,
		},
		{
			name: "前からある途切れた区間と離れている", state: partial, gaps: []span{{20, 22}},
			files: []file{{span{0, 5}, false}, {span{5, 20}, true}, {span{22, 30}, true}}, want: []span{{0, 5}, {20, 22}}, wantState: partial,
		},
		{
			name: "引き継ぎで重なった分は残るセグメントにある", state: completed,
			files: []file{{span{0, 12}, true}, {span{10, 20}, false}, {span{18, 30}, true}}, want: []span{{12, 18}}, wantState: partial,
		},
		{
			name: "残るセグメントに含まれていれば変えない", state: completed,
			files: []file{{span{0, 30}, true}, {span{10, 20}, false}}, want: []span{}, wantState: completed,
		},
		{
			name: "消した複数のセグメントが重なるか隣り合う", state: completed,
			files: []file{{span{0, 10}, false}, {span{8, 15}, false}, {span{15, 20}, false}, {span{20, 30}, true}}, want: []span{{0, 20}}, wantState: partial,
		},
		{
			name: "残るセグメントが、消したセグメントの途中にある", state: completed,
			files: []file{{span{0, 30}, false}, {span{10, 20}, true}}, want: []span{{0, 10}, {20, 30}}, wantState: partial,
		},
		{
			name: "中止した録画の状態は変えない", state: "stopped",
			files: []file{{span{0, 10}, false}, {span{10, 30}, true}}, want: []span{{0, 10}}, wantState: "stopped",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			from := f.clock.Now().Add(-time.Hour).Truncate(time.Second)
			at := func(minute int) time.Time { return from.Add(time.Duration(minute) * time.Minute) }
			type gap struct {
				From time.Time `json:"from"`
				To   time.Time `json:"to"`
			}
			gapsOf := func(spans []span) []gap {
				gaps := make([]gap, 0, len(spans))
				for _, s := range spans {
					gaps = append(gaps, gap{From: at(s.from).UTC(), To: at(s.to).UTC()})
				}

				return gaps
			}
			segments := make([]segment, 0, len(tt.files))
			for i, file := range tt.files {
				segments = append(segments, segment{pool: poolID, path: fmt.Sprintf("%d.m2ts", i), exists: file.exists})
			}
			recordingID := f.segmented(t, time.Hour, false, segments...)
			_, err := f.pool.Exec(t.Context(), "UPDATE recordings SET state = $2, gaps = $3, recorded_from = $4 WHERE id = $1", recordingID, tt.state, gapsOf(tt.gaps), from)
			require.NoError(t, err)
			for i, file := range tt.files {
				_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET started_at = $3, ended_at = $4 WHERE recording_id = $1 AND path = $2",
					recordingID, segments[i].path, at(file.from), at(file.to))
				require.NoError(t, err)
			}

			inserter, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
			require.NoError(t, err)
			_, err = f.library.CleanUpMissing(t.Context(), f.pool, inserter, audit.User(f.userID), recordingID)
			require.NoError(t, err)

			got, state := []gap{}, ""
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT gaps, state FROM recordings WHERE id = $1", recordingID).Scan(&got, &state))
			for i := range got {
				got[i] = gap{From: got[i].From.UTC(), To: got[i].To.UTC()}
			}
			assert.Equal(t, gapsOf(tt.want), got)
			assert.Equal(t, tt.wantState, state)
		})
	}
}

// TestCleanUpMissing は、セグメントが 1 つも見つからない録画は消し、一部だけなら見つからないセグメントとインデックスの記録だけを消し、
// 監査ログに残すことを確認する。保護した録画は消さない。画像は最初のセグメントに置くので、一部を消したら作り直すジョブを投入する。
func TestCleanUpMissing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		protected   bool
		segments    []segment
		want        *library.CleanUpResult
		wantErr     error
		wantFiles   int
		wantActions []string
		// wantImages は、代表画像とプレビュー画像を作り直すかどうか。
		wantImages bool
	}{
		{
			name:     "すべて見つからなければ録画を消す",
			segments: []segment{{pool: poolID, path: segmentA, exists: false}, {pool: poolID, path: segmentB, exists: false}},
			want:     &library.CleanUpResult{Deleted: true, PrunedSegments: 0}, wantFiles: 0, wantActions: []string{deletedAction},
		},
		{
			name:     "一部だけなら、見つからないセグメントの記録だけを消す",
			segments: []segment{{pool: poolID, path: segmentA, exists: true}, {pool: poolID, path: segmentB, exists: false}},
			want:     &library.CleanUpResult{Deleted: false, PrunedSegments: 1}, wantFiles: 1, wantActions: []string{"recording.missing_segments_removed"},
			wantImages: true,
		},
		{
			name:     "見つかれば何もしない",
			segments: []segment{{pool: poolID, path: segmentA, exists: true}},
			want:     &library.CleanUpResult{Deleted: false, PrunedSegments: 0}, wantFiles: 1, wantActions: []string{},
		},
		{
			name: "保護した録画は消さない", protected: true,
			segments: []segment{{pool: poolID, path: segmentA, exists: false}},
			wantErr:  library.ErrProtected, wantFiles: 1, wantActions: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			// プールが空だと、ディスクが外れているかもしれないので、見つからないとはみなさない (TestMissingInUnavailablePool)。
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, "ほかの録画.m2ts"), []byte("ts"), 0o600))
			recordingID := f.segmented(t, time.Hour, tt.protected, tt.segments...)
			actor := audit.User(f.userID)
			inserter, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
			require.NoError(t, err)
			got, err := f.library.CleanUpMissing(t.Context(), f.pool, inserter, actor, recordingID)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.want, got)
			}
			assert.Equal(t, tt.wantFiles, f.files(t, recordingID))
			assert.Equal(t, tt.wantActions, f.actions(t, recordingID))
			var images bool
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT EXISTS (SELECT 1 FROM river_job WHERE kind = $1 AND args->>'recordingId' = $2)",
				thumbnail.GenerateArgs{}.Kind(), recordingID.String()).Scan(&images))
			assert.Equal(t, tt.wantImages, images)
			// 記録が残るセグメントの生成ファイルだけが、データディレクトリに残る。
			entries, err := os.ReadDir(f.dataRoot)
			require.NoError(t, err)
			assert.Len(t, entries, tt.wantFiles)
		})
	}
}

// TestCleanUpMissingImportSources は、録画ごと消したときだけ、プールにある TS からインポートした記録を消すことを確認する (#3302、設計書 6.5)。
// ほかの録画ソフトからインポートした記録と、ほかの録画の記録は残す。
func TestCleanUpMissingImportSources(t *testing.T) {
	t.Parallel()

	const filesSource = "files"
	tests := []struct {
		name     string
		source   string
		segments []segment
		// other なら、録画に、変換した動画も残っている。
		other bool
		want  int
	}{
		{name: "プールにある TS から", source: filesSource, segments: []segment{{pool: poolID, path: segmentA, exists: false}}, want: 0},
		{name: "EPGStation から", source: "epgstation", segments: []segment{{pool: poolID, path: segmentA, exists: false}}, want: 1},
		{
			name: "録画が残る", source: filesSource,
			segments: []segment{{pool: poolID, path: segmentA, exists: true}, {pool: poolID, path: segmentB, exists: false}}, want: 1,
		},
		{
			name: "セグメントはすべてなく、変換した動画が残る", source: filesSource,
			segments: []segment{{pool: poolID, path: segmentA, exists: false}}, other: true, want: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, "ほかの録画.m2ts"), []byte("ts"), 0o600))
			recordingID, otherID := f.segmented(t, time.Hour, false, tt.segments...), id.New()
			if tt.other {
				f.addOther(t, recordingID, segment{pool: poolID, path: "変換.mp4", exists: true})
			}
			for i, target := range []uuid.UUID{recordingID, otherID} {
				_, err := f.pool.Exec(t.Context(), `INSERT INTO import_sources (source, kind, source_id, target_id, created_at)
					VALUES ($1, 'recorded', $2, $3, $4)`, tt.source, i, target, f.clock.Now())
				require.NoError(t, err)
			}
			inserter, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
			require.NoError(t, err)
			_, err = f.library.CleanUpMissing(t.Context(), f.pool, inserter, audit.User(f.userID), recordingID)
			require.NoError(t, err)

			count := func(target uuid.UUID) int {
				var n int
				require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM import_sources WHERE target_id = $1", target).Scan(&n))

				return n
			}
			assert.Equal(t, tt.want, count(recordingID))
			assert.Equal(t, 1, count(otherID))
		})
	}
}

// addOther は、録画 recordingID に、その他のファイルを足す。exists なら、ファイルも作る。
func (f *fixture) addOther(t *testing.T, recordingID uuid.UUID, other segment) {
	t.Helper()

	if other.exists {
		require.NoError(t, os.WriteFile(filepath.Join(f.dir, other.path), []byte("other"), 0o600))
	}
	at := f.clock.Now()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
		VALUES ($1, $2, 'other', $3, $4, 5, $5, $5, $5)`, id.New(), recordingID, other.pool, other.path, at)
	require.NoError(t, err)
}

// TestCleanUpMissingKeepsRemainingVideo は、セグメントが 1 つも見つからなくても、その他のファイルに動画が残っていれば、
// 録画を残してセグメントの記録だけを消し、動画が残っていなければ、録画ごと消すことを確認する (#3301)。
// 一覧に出す「録画ごと消すかどうか」が、片付けた結果と一致することも確認する。
func TestCleanUpMissingKeepsRemainingVideo(t *testing.T) {
	t.Parallel()

	const (
		mp4    = "a.720p.mp4"
		pruned = "recording.missing_segments_removed"
	)
	gone := []segment{{pool: poolID, path: segmentA, exists: false}, {pool: poolID, path: segmentB, exists: false}}
	tests := []struct {
		name     string
		segments []segment
		others   []segment
		// wantDeleted は、録画ごと消すかどうか。wantPruned は、記録を消すセグメントの数。
		wantDeleted bool
		wantPruned  int
		wantAction  string
	}{
		{
			name: "MP4 が残っていれば録画を残す", segments: gone,
			others:      []segment{{pool: poolID, path: mp4, exists: true}},
			wantDeleted: false, wantPruned: 2, wantAction: pruned,
		},
		{
			name: "MP4 も見つからなければ録画ごと消す", segments: gone,
			others:      []segment{{pool: poolID, path: mp4, exists: false}},
			wantDeleted: true, wantPruned: 0, wantAction: deletedAction,
		},
		{
			name: "MP4 の 1 つが残っていれば録画を残す", segments: gone,
			others:      []segment{{pool: poolID, path: mp4, exists: false}, {pool: poolID, path: "a.1080p.mp4", exists: true}},
			wantDeleted: false, wantPruned: 2, wantAction: pruned,
		},
		{
			name: "動画でないファイルだけなら録画ごと消す", segments: gone,
			others:      []segment{{pool: poolID, path: "a.chapter", exists: true}, {pool: poolID, path: "a.srt", exists: true}},
			wantDeleted: true, wantPruned: 0, wantAction: deletedAction,
		},
		{
			name: "MP4 のプールをマウントしていなければ、見つからないとはみなさず録画を残す", segments: gone,
			others:      []segment{{pool: "remote", path: mp4, exists: false}},
			wantDeleted: false, wantPruned: 2, wantAction: pruned,
		},
		{
			name:        "一部のセグメントだけが見つからないときの動きは変わらない",
			segments:    []segment{{pool: poolID, path: segmentA, exists: true}, {pool: poolID, path: segmentB, exists: false}},
			others:      []segment{{pool: poolID, path: mp4, exists: true}},
			wantDeleted: false, wantPruned: 1, wantAction: pruned,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			// プールが空だと、ディスクが外れているかもしれないので、見つからないとはみなさない (TestMissingInUnavailablePool)。
			require.NoError(t, os.WriteFile(filepath.Join(f.dir, "ほかの録画.m2ts"), []byte("ts"), 0o600))
			recordingID := f.segmented(t, time.Hour, false, tt.segments...)
			for _, other := range tt.others {
				f.addOther(t, recordingID, other)
			}

			found, err := f.library.FindMissing(t.Context(), f.pool)
			require.NoError(t, err)
			require.Len(t, found, 1)
			assert.Equal(t, tt.wantDeleted, found[0].DeletesRecording, domain.InvariantRemainingVideoKept)

			inserter, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
			require.NoError(t, err)
			got, err := f.library.CleanUpMissing(t.Context(), f.pool, inserter, audit.User(f.userID), recordingID)
			require.NoError(t, err)
			assert.Equal(t, &library.CleanUpResult{Deleted: tt.wantDeleted, PrunedSegments: tt.wantPruned}, got, domain.InvariantRemainingVideoKept)
			assert.Equal(t, []string{tt.wantAction}, f.actions(t, recordingID))

			// 残した録画には、その他のファイルの記録がすべて残り、片付けた後は一覧に出ない。
			wantFiles := 0
			if !tt.wantDeleted {
				wantFiles = len(tt.segments) - tt.wantPruned + len(tt.others)
			}
			assert.Equal(t, wantFiles, f.files(t, recordingID))
			found, err = f.library.FindMissing(t.Context(), f.pool)
			require.NoError(t, err)
			assert.Empty(t, found)
			for _, other := range tt.others {
				if other.exists {
					assert.FileExists(t, filepath.Join(f.dir, other.path))
				}
			}
		})
	}
}

// TestCleanUpMissingKeepsStateOfRemainingVideo は、動画が残る録画では、途切れた区間と状態を変えず、画像を作り直すジョブも投入せず、
// セグメントの生成ファイルは消すことを確認する。MP4 には録画の全体が入っているので、全体を途切れた区間にすると、見られない録画に見える。
func TestCleanUpMissingKeepsStateOfRemainingVideo(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID := f.segmented(t, time.Hour, false, segment{pool: poolID, path: segmentA, exists: false})
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET ended_at = started_at + interval '30 minutes' WHERE recording_id = $1", recordingID)
	require.NoError(t, err)
	f.addOther(t, recordingID, segment{pool: poolID, path: "a.720p.mp4", exists: true})

	inserter, err := jobs.NewClient(f.pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)
	_, err = f.library.CleanUpMissing(t.Context(), f.pool, inserter, audit.User(f.userID), recordingID)
	require.NoError(t, err)

	var gaps, state string
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT gaps::text, state FROM recordings WHERE id = $1", recordingID).Scan(&gaps, &state))
	assert.Equal(t, "[]", gaps)
	assert.Equal(t, completed, state)
	var images int
	require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT count(*) FROM river_job WHERE kind = $1", thumbnail.GenerateArgs{}.Kind()).Scan(&images))
	assert.Zero(t, images)
	entries, err := os.ReadDir(f.dataRoot)
	require.NoError(t, err)
	assert.Empty(t, entries)
}
