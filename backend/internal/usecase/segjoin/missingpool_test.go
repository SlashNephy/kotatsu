package segjoin_test

import (
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
)

// hidePool は、プールのディレクトリを見えなくする。マウントポイントの中のディレクトリをプールにしていると (設計書 5.6)、
// マウントが外れている間は、ディレクトリごとなくなる。返した関数で元に戻す。
func hidePool(t *testing.T, dir string) func() {
	t.Helper()

	hidden := dir + ".unmounted"
	require.NoError(t, os.Rename(dir, hidden))

	return func() {
		t.Helper()

		require.NoError(t, os.Rename(hidden, dir))
	}
}

// TestFinalizeWaitsForMissingPoolDirectory は、設定にあるプールのディレクトリが見えない間は、置き換えずに待ち、見えるようになったら
// 置き換えることを確認する (設計書 5.4)。成功として終えると、つないだファイルに置き換わらず、録画の後半を失う。
func TestFinalizeWaitsForMissingPoolDirectory(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	require.NoError(t, f.join(t, recordingID))
	queued := f.jobs(t)
	require.Contains(t, queued, kindFinalize)

	restore := hidePool(t, f.dir)
	err := f.finalize(t, queued[kindFinalize])
	restore()
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
	assert.FileExists(t, filepath.Join(f.dir, paths[1]))
	assert.FileExists(t, filepath.Join(f.dir, paths[0]+".joining"))
	assert.NotContains(t, f.jobs(t), kindAnalyze)

	require.NoError(t, f.finalize(t, queued[kindFinalize]))
	joined, err := os.ReadFile(filepath.Join(f.dir, kago.TrimPart(paths[0])))
	require.NoError(t, err)
	assert.Equal(t, f.original, joined)
	assert.NoFileExists(t, filepath.Join(f.dir, paths[1]))
	assert.Contains(t, f.jobs(t), kindAnalyze)
}

// TestFinalizeKeepsSegmentsWithoutJoinedFile は、つないだファイルが見つからず、置き換わってもいなければ、つないだ元のセグメントを
// 消さずに、エラーでやり直すことを確認する。マウントポイントそのものをプールにしていて、マウントが外れている間も、この状態に見える。
func TestFinalizeKeepsSegmentsWithoutJoinedFile(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	require.NoError(t, f.join(t, recordingID))
	queued := f.jobs(t)
	require.Contains(t, queued, kindFinalize)
	joining := filepath.Join(f.dir, paths[0]+".joining")
	require.NoError(t, os.Rename(joining, joining+".hidden"))

	require.Error(t, f.finalize(t, queued[kindFinalize]))
	assert.FileExists(t, filepath.Join(f.dir, paths[0]))
	assert.FileExists(t, filepath.Join(f.dir, paths[1]))
	assert.NotContains(t, f.jobs(t), kindAnalyze)
}

// TestFinalizeAgain は、置き換えて名前を確定させた後に、もう一度実行しても成功することを確認する。
// ジョブが終わったことを記録する前に nekonote が落ちると、やり直す。
func TestFinalizeAgain(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	require.NoError(t, f.join(t, recordingID))
	queued := f.jobs(t)
	require.Contains(t, queued, kindFinalize)

	require.NoError(t, f.finalize(t, queued[kindFinalize]))
	require.NoError(t, f.finalize(t, queued[kindFinalize]))
	joined, err := os.ReadFile(filepath.Join(f.dir, kago.TrimPart(paths[0])))
	require.NoError(t, err)
	assert.Equal(t, f.original, joined)

	// 名前を移した後、記録を書き換える前に落ちても、やり直して記録を合わせる。
	_, err = f.pool.Exec(t.Context(), "UPDATE recording_files SET path = $1 WHERE recording_id = $2", paths[0], recordingID)
	require.NoError(t, err)
	require.NoError(t, f.finalize(t, queued[kindFinalize]))
	files := f.files(t, recordingID)
	require.Len(t, files, 1)
	assert.Contains(t, files[0], kago.TrimPart(paths[0])+" ")
}

// TestSettleWaitsForMissingPoolDirectory は、プールのディレクトリが見えない間は、名前を確定させるジョブを終えずに待つことを確認する (設計書 5.2)。
func TestSettleWaitsForMissingPoolDirectory(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original)[:1])
	worker := segjoin.NewSettleWorker(f.pool, f.store, slog.New(slog.DiscardHandler))
	settle := func() error {
		return worker.Work(t.Context(), &river.Job[segjoin.SettleArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.SettleArgs{RecordingID: recordingID}})
	}

	restore := hidePool(t, f.dir)
	err := settle()
	restore()
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)

	require.NoError(t, settle())
	assert.FileExists(t, filepath.Join(f.dir, kago.TrimPart(paths[0])))
}
