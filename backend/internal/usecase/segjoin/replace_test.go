package segjoin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
)

// TestFinalizeAgainKeepsFirstSegmentOfAnotherRecording は、置き換えを終えたジョブをやり直しても、最初のセグメントの名前を使い直した
// 別の録画のファイルを、つないでいる途中の一時ファイルで上書きしないことを確認する (設計書 0.7)。終えたジョブは、管理者が画面からやり直せる。
func TestFinalizeAgainKeepsFirstSegmentOfAnotherRecording(t *testing.T) {
	t.Parallel()

	const renamed = "録画/付け直した名前.m2ts"
	for name, missing := range map[string]bool{"名前を付け直した後": false, "録画ファイルを Kotatsu の外で消した後": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID, paths := f.recording(t, overlapping(f.original))
			require.NoError(t, f.join(t, recordingID))
			args := f.jobs(t)[kindFinalize]
			require.NoError(t, f.finalize(t, args))
			settled := filepath.Join(f.dir, kago.TrimPart(paths[0]))
			if missing {
				require.NoError(t, os.Remove(settled))
			} else {
				require.NoError(t, os.Rename(settled, filepath.Join(f.dir, renamed)))
				_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET path = $1 WHERE recording_id = $2", renamed, recordingID)
				require.NoError(t, err)
			}
			_, err := f.pool.Exec(t.Context(), "DELETE FROM river_job WHERE kind = $1", kindAnalyze)
			require.NoError(t, err)

			_, reused := f.recording(t, overlapping(f.original))
			require.Equal(t, paths, reused)
			first := filepath.Join(f.dir, reused[0])
			want, err := os.ReadFile(first)
			require.NoError(t, err)
			joining := filepath.Join(f.dir, segjoin.JoiningPath(reused[0]))
			require.NoError(t, os.WriteFile(joining, []byte("書きかけ"), 0o600))

			require.NoError(t, f.finalize(t, args), "the finished finalization does not retry forever")
			got, err := os.ReadFile(first)
			require.NoError(t, err)
			assert.True(t, bytes.Equal(want, got), domain.InvariantOwnFilesOnly)
			assert.FileExists(t, joining, domain.InvariantOwnFilesOnly)
			assert.FileExists(t, filepath.Join(f.dir, reused[1]), domain.InvariantOwnFilesOnly)
			// 名前を確定させた直後に落ちたときのために、解析は投入する。
			assert.Contains(t, f.jobs(t), kindAnalyze)
		})
	}
}

// TestFinalizeKeepsFilesWithoutRecord は、置き換えを待つ間に、録画を残して最初のセグメントの記録だけが消えたら、同じ名前を使い直した
// 別の録画のファイルを上書きせず、つないだファイルと元のセグメントを残して終えることを確認する (設計書 0.7)。
func TestFinalizeKeepsFilesWithoutRecord(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	require.NoError(t, f.join(t, recordingID))
	_, err := f.pool.Exec(t.Context(), "DELETE FROM recording_files WHERE recording_id = $1", recordingID)
	require.NoError(t, err)
	first := filepath.Join(f.dir, paths[0])
	require.NoError(t, os.WriteFile(first, []byte("別の録画"), 0o600))

	var logs bytes.Buffer
	require.NoError(t, f.finalizeLogging(t, slog.NewTextHandler(&logs, nil), f.jobs(t)[kindFinalize]))
	got, err := os.ReadFile(first)
	require.NoError(t, err)
	assert.True(t, bytes.Equal([]byte("別の録画"), got), domain.InvariantOwnFilesOnly)
	assert.FileExists(t, filepath.Join(f.dir, segjoin.JoiningPath(paths[0])))
	assert.FileExists(t, filepath.Join(f.dir, paths[1]))
	assert.Contains(t, logs.String(), "invariant="+string(domain.InvariantOwnFilesOnly))
}

// deletingDB は、at 回目にトランザクションを始める前に begin を呼ぶ DB。
type deletingDB struct {
	*pgxpool.Pool

	calls, at int
	begin     func()
}

func (db *deletingDB) Begin(ctx context.Context) (pgx.Tx, error) {
	if db.calls++; db.calls == db.at {
		db.begin()
	}

	return db.Pool.Begin(ctx)
}

// TestFinalizeDuringDeletion は、置き換えのジョブが動いている間に録画の削除が始まったら、終わるのを待ち、置き換えないことを確認する。
// 待たずに置き換えると、削除した後に同じ名前を使い直した別の録画のファイルを上書きしうる (設計書 0.7)。
func TestFinalizeDuringDeletion(t *testing.T) {
	t.Parallel()

	// 1 回目のトランザクションで記録を読み、2 回目で置き換える。
	for name, at := range map[string]int{"記録を読む前": 1, "置き換える直前": 2} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID, paths := f.recording(t, overlapping(f.original))
			require.NoError(t, f.join(t, recordingID))
			raw := f.jobs(t)[kindFinalize]
			first := filepath.Join(f.dir, paths[0])
			committed := make(chan error, 1)
			db := &deletingDB{Pool: f.pool, calls: 0, at: at, begin: func() {
				tx, err := f.pool.Begin(t.Context())
				require.NoError(t, err)
				_, err = tx.Exec(t.Context(), "DELETE FROM recordings WHERE id = $1", recordingID)
				require.NoError(t, err)
				require.NoError(t, os.WriteFile(first, []byte("別の録画"), 0o600))
				go func() {
					// 置き換えのジョブが、削除の終わりを待ち始めてから確定する。待たなければ、10 秒で確定する。
					blocked := false
					for deadline := time.Now().Add(10 * time.Second); !blocked && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
						_ = f.pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
							WHERE datname = current_database() AND wait_event_type = 'Lock')`).Scan(&blocked)
					}
					committed <- tx.Commit(t.Context())
				}()
			}}
			var args segjoin.FinalizeArgs
			require.NoError(t, json.Unmarshal(raw, &args))
			worker := segjoin.NewFinalizeWorker(db, f.store, f.inserter, slog.New(slog.DiscardHandler), time.Now)

			// 置き換える直前に消されたら、エラーで終えて、やり直したときに後片付けをする。
			_ = worker.Work(t.Context(), &river.Job[segjoin.FinalizeArgs]{JobRow: new(rivertype.JobRow), Args: args})
			require.NoError(t, <-committed)
			require.NoError(t, f.finalize(t, raw))
			got, err := os.ReadFile(first)
			require.NoError(t, err)
			assert.True(t, bytes.Equal([]byte("別の録画"), got), domain.InvariantOwnFilesOnly)
			assert.NoFileExists(t, filepath.Join(f.dir, segjoin.JoiningPath(paths[0])))
			assert.NoFileExists(t, filepath.Join(f.dir, paths[1]))
		})
	}
}

// TestFinalizeWithoutDataDirectory は、データディレクトリが見えなくても、置き換えと名前の確定を終えることを確認する。
// 生成ファイルを消せないだけなので、待つと、変換や解析が始まらない (設計書 5.4)。
func TestFinalizeWithoutDataDirectory(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	require.NoError(t, f.join(t, recordingID))
	hidePool(t, f.dataRoot)

	require.NoError(t, f.finalize(t, f.jobs(t)[kindFinalize]))
	joined, err := os.ReadFile(filepath.Join(f.dir, kago.TrimPart(paths[0])))
	require.NoError(t, err)
	assert.Equal(t, f.original, joined)
	assert.NoFileExists(t, filepath.Join(f.dir, paths[1]))
	assert.Contains(t, f.jobs(t), kindAnalyze)
}

// TestWaitForPoolWarnsOnce は、プールが見えるのを待つ間、待ち始めにだけ警告を出し、見えた後にまた外れたら、もう一度出すことを確認する。
func TestWaitForPoolWarnsOnce(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	join := segjoin.NewJoinWorker(f.pool, f.store, f.inserter, logger, window)
	runJoin := func() error {
		return join.Work(t.Context(), &river.Job[segjoin.JoinArgs]{JobRow: new(rivertype.JobRow), Args: segjoin.JoinArgs{RecordingID: recordingID}})
	}
	finalize := segjoin.NewFinalizeWorker(f.pool, f.store, f.inserter, logger, time.Now)
	runFinalize := func() error {
		var args segjoin.FinalizeArgs
		require.NoError(t, json.Unmarshal(f.jobs(t)[kindFinalize], &args))

		return finalize.Work(t.Context(), &river.Job[segjoin.FinalizeArgs]{JobRow: new(rivertype.JobRow), Args: args})
	}
	waitDetached := func(run func() error) {
		restore := hidePool(t, f.dir)
		defer restore()
		logs.Reset()
		for range 3 {
			var snooze *river.JobSnoozeError
			require.ErrorAs(t, run(), &snooze)
		}
		assert.Equal(t, 1, strings.Count(logs.String(), "level=WARN"), logs.String())
	}

	waitDetached(runJoin)
	require.NoError(t, runJoin())
	waitDetached(runFinalize)

	// 見えるようになったが、つないだファイルがまだ見つからない。
	joining := filepath.Join(f.dir, segjoin.JoiningPath(paths[0]))
	require.NoError(t, os.Rename(joining, joining+".hidden"))
	require.Error(t, runFinalize())
	require.NoError(t, os.Rename(joining+".hidden", joining))
	waitDetached(runFinalize)
	require.NoError(t, runFinalize())
}
