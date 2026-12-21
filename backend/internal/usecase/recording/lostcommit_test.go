package recording_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
)

// assertSegmentsExist は、録画 recordingID のセグメントの記録のパスに、ファイルがあることを確認し、セグメントの数を返す。
func (f *fixture) assertSegmentsExist(t *testing.T, dir string, recordingID uuid.UUID) int {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT path FROM recording_files WHERE recording_id = $1 AND kind = 'segment'", recordingID)
	require.NoError(t, err)
	defer rows.Close()
	n := 0
	for rows.Next() {
		var path string
		require.NoError(t, rows.Scan(&path))
		assert.FileExists(t, filepath.Join(dir, path))
		n++
	}
	require.NoError(t, rows.Err())

	return n
}

// TestRecorderFinishesOnceWhenCommitResponseIsLost は、録画を終えるコミットの直後に接続が切れても、録画のファイルと記録のパスが
// 食い違わず、完了を 1 度だけ通知することを確認する (#2968)。食い違うと、完了した録画を開けない。
func TestRecorderFinishesOnceWhenCommitResponseIsLost(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// segments は、録画のセグメントの数。2 つなら、つなぐジョブが後で名前を確定させるので、録画を終えるときは確定させない。
		segments int
		// delivered なら、確定した後に応答だけが失われる。そうでなければ、確定する前に切れる。
		delivered bool
	}{
		{name: "確定した後に応答が失われた", segments: 1, delivered: true},
		{name: "確定する前に切れた", segments: 1, delivered: false},
		{name: "つなぐ録画で、確定した後に応答が失われた", segments: 2, delivered: true},
		{name: "つなぐ録画で、確定する前に切れた", segments: 2, delivered: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			data, err := os.ReadFile("../../../testdata/ts/test.ts")
			require.NoError(t, err)
			f := newFixture(t)
			reservationID := f.reserve(t, 0)
			var stream recording.StreamOpener = onceStream{data: data}
			if tt.segments == 2 {
				stream = flakyStream{head: data[:188*1000], data: data, opened: new(atomic.Int32), reopen: func() { f.clock.Advance(time.Second) }}
			}
			lossy := databasetest.NewLostCommit(t, f.pool, "name: FinishRecording ", tt.delivered)
			recorder, dir := f.newRecorderOn(t, lossy.Pool, stream, nil, nil, slog.New(slog.DiscardHandler))
			_, done := f.session(t, recorder, reservationID)
			f.clock.Advance(plannedStart().Sub(f.clock.Now()))
			require.Eventually(t, func() bool { return f.segments(t, reservationID) == tt.segments }, waitTimeout, 10*time.Millisecond)
			f.clock.Advance(time.Hour)
			require.NoError(t, wait(t, done))
			require.True(t, lossy.Lost())

			var recordingID uuid.UUID
			var state domain.RecordingState
			require.NoError(t, f.pool.QueryRow(t.Context(), "SELECT id, state FROM recordings WHERE reservation_id = $1", reservationID).Scan(&recordingID, &state))
			assert.NotEqual(t, domain.RecordingStateRecording, state)
			assert.Equal(t, tt.segments, f.assertSegmentsExist(t, dir, recordingID))
			completed := 0
			for _, e := range f.events(t) {
				if e.Kind == string(domain.NotificationKindRecordingCompleted) {
					completed++
				}
			}
			assert.Equal(t, 1, completed)
		})
	}
}

// TestPromoteWorkerKeepsFilesWhenCommitResponseIsLost は、昇格を終えるコミットの直後に接続が切れても、確定した録画のファイルを消さず、
// 確定していなければ消してやり直せることを確認する (#2968)。
func TestPromoteWorkerKeepsFilesWhenCommitResponseIsLost(t *testing.T) {
	t.Parallel()

	for name, delivered := range map[string]bool{"確定した後に応答が失われた": true, "確定する前に切れた": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			data, err := os.ReadFile("../../../testdata/ts/test.ts")
			require.NoError(t, err)
			f := newFixture(t)
			lossy := databasetest.NewLostCommit(t, f.pool, "name: DeleteTimeshiftPromotion ", delivered)
			dir := t.TempDir()
			timeshift := &timeshiftStore{store: nil, dir: t.TempDir()}
			timeshift.store = kago.New(map[string]string{poolID: dir}, func(string) (uint64, error) { return 1 << 40, nil }).
				WithDataDir(t.TempDir()).WithTimeshiftDir(timeshift.dir)
			// 穴を空けて、2 つのセグメントに分ける。つなぐジョブが後で名前を確定させるので、昇格では名前を確定させない。
			from, to := programStart().Add(-time.Minute), programStart().Add(10*time.Minute)
			f.addChunk(t, timeshift, grService(0), chunk{start: from.Add(-time.Minute), end: new(from.Add(4 * time.Minute))}, data)
			f.addChunk(t, timeshift, grService(0), chunk{start: from.Add(6 * time.Minute), end: new(to.Add(time.Minute))}, data)
			recordingID := f.insertPromotion(t)
			worker := recording.NewPromoteWorker(lossy.Pool, f.clock, timeshift.store, nil, time.UTC, slog.New(slog.DiscardHandler))
			work := func() error {
				return worker.Work(t.Context(), &river.Job[recording.PromoteArgs]{
					JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: 5, CreatedAt: f.clock.Now()}, Args: recording.PromoteArgs{RecordingID: recordingID},
				})
			}

			err = work()
			require.True(t, lossy.Lost())
			if !delivered {
				require.Error(t, err)
				files, globErr := filepath.Glob(filepath.Join(dir, "*"))
				require.NoError(t, globErr)
				assert.Empty(t, files, "the files of the failed attempt are removed")
				err = work()
			}
			require.NoError(t, err)
			assert.Equal(t, string(domain.RecordingStatePartial), f.promotedOf(t, recordingID).state)
			assert.Equal(t, 2, f.assertSegmentsExist(t, dir, recordingID))
		})
	}
}
