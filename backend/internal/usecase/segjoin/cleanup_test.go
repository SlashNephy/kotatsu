package segjoin_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
)

const (
	// secondPool は、つなぐ録画の最後のセグメントを置く、poolID とは別のプール。
	secondPool = "second"
	// missingDirectory と emptyMountPoint は、ディスクが外れたときのプールの状態の、テストでの名前。
	missingDirectory = "ディレクトリがない"
	emptyMountPoint  = "空のマウントポイントが残る"
	// recordingKept と recordingDeleted は、つないだ後に録画が残っているか、消されたかの、テストでの名前。
	recordingKept    = "録画がある"
	recordingDeleted = "録画が消された"
)

// split は、書き終えてから 1 時間たった 3 つのセグメントに分かれた録画を作る。最後のセグメントだけを secondPool に置く。
// つないだ後の、置き換えのジョブの引数と、セグメントのパスと、secondPool のディレクトリを返す。
func (f *fixture) split(t *testing.T) (uuid.UUID, json.RawMessage, []string, string) {
	t.Helper()

	at := func(n int) int { return len(f.original) / ts.PacketSize * n / 3 * ts.PacketSize }
	recordingID, paths := f.recording(t, []segment{
		{data: f.original[:at(1)], start: 0, end: 20 * time.Second},
		{data: f.original[at(1):at(2)], start: 21 * time.Second, end: 40 * time.Second},
		{data: f.original[at(2):], start: 41 * time.Second, end: 60 * time.Second},
	})
	for _, path := range paths {
		written := time.Now().Add(-time.Hour)
		require.NoError(t, os.Chtimes(filepath.Join(f.dir, path), written, written))
	}
	second := filepath.Join(t.TempDir(), secondPool)
	require.NoError(t, os.Mkdir(second, 0o755))
	require.NoError(t, os.Rename(filepath.Join(f.dir, paths[2]), filepath.Join(second, "c.m2ts.part")))
	_, err := f.pool.Exec(t.Context(), "UPDATE recording_files SET pool_id = $1, path = 'c.m2ts.part' WHERE recording_id = $2 AND path = $3",
		secondPool, recordingID, paths[2])
	require.NoError(t, err)
	f.store = kago.New(map[string]string{poolID: f.dir, secondPool: second}, nil).WithDataDir(f.dataRoot)
	require.NoError(t, f.join(t, recordingID))
	args, ok := f.jobs(t)[kindFinalize]
	require.True(t, ok)

	return recordingID, args, paths, second
}

// deleteRecording は、録画の削除 (library.Library.Delete) と同じく、記録を消してから、記録にあった最初のセグメントを消す。
func (f *fixture) deleteRecording(t *testing.T, recordingID uuid.UUID, first string) {
	t.Helper()

	_, err := f.pool.Exec(t.Context(), "DELETE FROM recordings WHERE id = $1", recordingID)
	require.NoError(t, err)
	require.NoError(t, f.store.Remove(poolID, first, f.segmentIDs[first]))
}

// record は、poolID の path に書いている、録画中の録画を記録する。
func (f *fixture) record(t *testing.T, path string) {
	t.Helper()

	recordingID, now := id.New(), f.clock.Now()
	_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, start_at, end_at,
		state, protected, recorded_from, created_at, updated_at)
		VALUES ($1, NULL, $2, NULL, '録画', '', $3, $3, 'recording', false, $3, $3, $3)`, recordingID, serviceID, now)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, created_at)
		VALUES ($1, $2, 'segment', $3, $4, 0, $5, $5)`, id.New(), recordingID, poolID, path, now)
	require.NoError(t, err)
}

// chmod は、dir の権限を mode にし、元に戻す関数を返す。
func chmod(t *testing.T, dir string, mode os.FileMode) func() {
	t.Helper()

	require.NoError(t, os.Chmod(dir, mode))
	restore := func() { _ = os.Chmod(dir, 0o755) }
	t.Cleanup(restore)

	return restore
}

// skipWithoutPermissions は、権限を外しても操作できる環境では、テストを飛ばす。
func skipWithoutPermissions(t *testing.T) {
	t.Helper()

	// Windows の Geteuid は -1 を返し、root は権限を無視して操作できる。
	if os.Geteuid() <= 0 {
		t.Skip("the user can bypass the file permissions")
	}
}

// detach は、プールのディレクトリ dir を外れたディスクのマウントポイントに替え、元に戻す関数を返す。file が空でなければ、その名前のファイルを置く。
func detach(t *testing.T, dir, file string) func() {
	t.Helper()

	restore := hidePool(t, dir)
	require.NoError(t, os.Mkdir(dir, 0o755))
	if file != "" {
		require.NoError(t, os.WriteFile(filepath.Join(dir, file), nil, 0o600))
	}

	return func() {
		require.NoError(t, os.RemoveAll(dir))
		restore()
	}
}

// TestFinalizeKeepsReusedFiles は、置き換えのジョブがやり直されるまでに、消すセグメントの名前を別の録画が使い直したら、
// その録画のファイルを消さないことを確認する (設計書 0.7)。録画のファイルは DB に記録する前に作るので、記録がないときも確認する。
func TestFinalizeKeepsReusedFiles(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// deleted は、つないだ後に録画が消されたかどうか。
		deleted bool
		// broken は、1 回目に secondPool のファイルを消せないようにする。nil なら、1 回目で後片付けを終える。
		broken func(t *testing.T, second string) func()
	}{
		{name: "録画があり、終えた後にやり直す", deleted: false, broken: nil},
		{name: "録画が消され、終えた後にやり直す", deleted: true, broken: nil},
		{name: "録画があり、ほかのプールに書き込めない", deleted: false, broken: func(t *testing.T, second string) func() {
			t.Helper()

			return chmod(t, second, 0o555)
		}},
		{name: "録画が消され、ほかのプールに書き込めない", deleted: true, broken: func(t *testing.T, second string) func() {
			t.Helper()

			return chmod(t, second, 0o555)
		}},
		{name: "録画が消され、ほかのプールを開けない", deleted: true, broken: func(t *testing.T, second string) func() {
			t.Helper()

			return chmod(t, second, 0)
		}},
		{name: "録画が消され、ほかのプールを確認できない", deleted: true, broken: func(t *testing.T, second string) func() {
			t.Helper()

			return chmod(t, filepath.Dir(second), 0)
		}},
	}
	for _, tt := range tests {
		for name, recorded := range map[string]bool{"記録の前": false, "記録の後": true} {
			t.Run(tt.name+"/"+name+"/"+string(domain.InvariantOwnFilesOnly), func(t *testing.T) {
				t.Parallel()
				if tt.broken != nil {
					skipWithoutPermissions(t)
				}

				f := newFixture(t)
				recordingID, args, paths, second := f.split(t)
				if tt.deleted {
					f.deleteRecording(t, recordingID, paths[0])
				}
				if tt.broken != nil {
					tt.broken(t, second)
				}
				_ = f.finalize(t, args)

				require.NoFileExists(t, filepath.Join(f.dir, paths[1]))
				file, reused, err := f.store.CreatePart(poolID, filepath.Dir(paths[1]), kago.TrimPart(filepath.Base(paths[1])))
				require.NoError(t, err)
				require.Equal(t, paths[1], filepath.FromSlash(reused))
				_, err = file.Write(f.original[:len(f.original)/ts.PacketSize/3*ts.PacketSize])
				require.NoError(t, err)
				require.NoError(t, file.Close())
				if recorded {
					// 大きさと更新日時が同じでも、記録があれば消さない。
					written := time.Now().Add(-time.Hour)
					require.NoError(t, os.Chtimes(filepath.Join(f.dir, reused), written, written))
					f.record(t, reused)
				}

				_ = f.finalize(t, args)
				assert.FileExists(t, filepath.Join(f.dir, reused), domain.InvariantOwnFilesOnly)
			})
		}
	}
}

// TestFinalizeKeepsJoiningFileOfAnotherRecording は、消された録画の最初のセグメントの名前を別の録画が使い直し、つないでいたら、
// 消された録画の後片付けが、その録画のつないだファイルを消さないことを確認する (設計書 0.7)。
func TestFinalizeKeepsJoiningFileOfAnotherRecording(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	deletedID, paths := f.recording(t, overlapping(f.original))
	require.NoError(t, f.join(t, deletedID))
	stale := f.jobs(t)[kindFinalize]
	f.deleteRecording(t, deletedID, paths[0])

	half := len(f.original) / ts.PacketSize / 2 * ts.PacketSize
	recordingID, reused := f.recording(t, []segment{
		{data: f.original[:half/2/ts.PacketSize*ts.PacketSize], start: 0, end: 20 * time.Second},
		{data: f.original[half:], start: 40 * time.Second, end: 60 * time.Second},
	})
	require.Equal(t, paths, reused)
	require.NoError(t, f.join(t, recordingID))
	current := f.jobs(t)[kindFinalize]

	require.NoError(t, f.finalize(t, stale))
	assert.FileExists(t, filepath.Join(f.dir, segjoin.JoiningPath(paths[0])), domain.InvariantOwnFilesOnly)
	assert.FileExists(t, filepath.Join(f.dir, paths[1]), domain.InvariantOwnFilesOnly)
	require.NoError(t, f.finalize(t, current))
	files := f.files(t, recordingID)
	require.Len(t, files, 1)
	assert.Contains(t, files[0], kago.TrimPart(paths[0])+" ")
}

// TestJoinWaitsForAnotherJoinOfSamePath は、同じ名前の一時ファイルをほかのジョブが書いているか消している間は、つながずに待つことを確認する。
func TestJoinWaitsForAnotherJoinOfSamePath(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	conn, err := f.pool.Acquire(t.Context())
	require.NoError(t, err)
	defer conn.Release()
	key := poolID + "/" + filepath.ToSlash(segjoin.JoiningPath(paths[0]))
	_, err = conn.Exec(t.Context(), "SELECT pg_advisory_lock(hashtext('kotatsu.segjoin'), hashtext($1))", key)
	require.NoError(t, err)

	var snooze *river.JobSnoozeError
	require.ErrorAs(t, f.join(t, recordingID), &snooze)
	assert.NoFileExists(t, filepath.Join(f.dir, segjoin.JoiningPath(paths[0])))

	_, err = conn.Exec(t.Context(), "SELECT pg_advisory_unlock(hashtext('kotatsu.segjoin'), hashtext($1))", key)
	require.NoError(t, err)
	require.NoError(t, f.join(t, recordingID))
	require.NoError(t, f.finalize(t, f.jobs(t)[kindFinalize]))
}

// TestFinalizeEndsForDeletedRecordingOnBrokenPool は、つないだ後に録画が消されていたら、1 つのプールのファイルを消せなくても、
// 残りのファイルと生成ファイルを消して終え、消せなかったファイルだけをログに残すことを確認する (設計書 5.4)。
func TestFinalizeEndsForDeletedRecordingOnBrokenPool(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// hide は、プールのディレクトリ root の、dir にあるファイルを消せないようにし、元に戻す関数を返す。nil なら、プールを設定から外す。
		hide func(t *testing.T, root, dir string) func()
		// permission は、権限を外して作る状態かどうか。
		permission bool
	}{
		{name: "設定にない", permission: false, hide: nil},
		{name: missingDirectory, permission: false, hide: func(t *testing.T, root, _ string) func() {
			t.Helper()

			return hidePool(t, root)
		}},
		{name: emptyMountPoint, permission: false, hide: func(t *testing.T, root, _ string) func() {
			t.Helper()

			return detach(t, root, "")
		}},
		{name: "ほかのファイルのあるマウントポイントが残る", permission: false, hide: func(t *testing.T, root, _ string) func() {
			t.Helper()

			return detach(t, root, "other.txt")
		}},
		{name: "開けない", permission: true, hide: func(t *testing.T, root, _ string) func() {
			t.Helper()

			return chmod(t, root, 0)
		}},
		{name: "書き込めない", permission: true, hide: func(t *testing.T, _, dir string) func() {
			t.Helper()

			return chmod(t, dir, 0o555)
		}},
	}
	for _, tt := range tests {
		for _, broken := range []string{poolID, secondPool} {
			t.Run(tt.name+"/"+broken, func(t *testing.T) {
				t.Parallel()
				if tt.permission {
					skipWithoutPermissions(t)
				}

				f := newFixture(t)
				recordingID, args, paths, second := f.split(t)
				f.deleteRecording(t, recordingID, paths[0])
				mounts := map[string]string{poolID: f.dir, secondPool: second}
				files := map[string][]string{
					// 最初のセグメントは、録画を消したときに消えている。
					poolID:     {filepath.Join(f.dir, segjoin.JoiningPath(paths[0])), filepath.Join(f.dir, paths[1])},
					secondPool: {filepath.Join(second, "c.m2ts.part")},
				}
				restore := func() {}
				if tt.hide == nil {
					delete(mounts, broken)
					f.store = kago.New(mounts, nil).WithDataDir(f.dataRoot)
				} else {
					restore = tt.hide(t, mounts[broken], filepath.Dir(files[broken][0]))
				}

				var logs bytes.Buffer
				err := f.finalizeLogging(t, slog.NewTextHandler(&logs, nil), args)
				restore()
				require.NoError(t, err)
				want := files[broken]
				assert.ElementsMatch(t, want, existing(append(files[poolID], files[secondPool]...)))
				assert.Equal(t, len(want), strings.Count(logs.String(), "level=WARN"), logs.String())
				assert.Equal(t, len(want), strings.Count(logs.String(), "pool_id="+broken), logs.String())
				// 生成ファイルは、プールではなくデータディレクトリにあるので、プールが見えなくても消す。
				for _, path := range paths[1:] {
					assert.NoDirExists(t, filepath.Join(f.dataRoot, f.segmentIDs[path].String()))
				}
			})
		}
	}
}

// existing は、files のうち、あるファイルを返す。
func existing(files []string) []string {
	return slices.DeleteFunc(slices.Clone(files), func(file string) bool {
		_, err := os.Stat(file)

		return err != nil
	})
}

// TestFinalizeDoesNotLogRemovedFiles は、ファイルを消し終えた後にやり直しても、消したファイルを残したとログに出さないことを確認する。
// 消した後は、プールが空になって、外れているように見えることがある。
func TestFinalizeDoesNotLogRemovedFiles(t *testing.T) {
	t.Parallel()

	for name, deleted := range map[string]bool{recordingKept: false, recordingDeleted: true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			// データディレクトリには、ほかの録画の生成ファイルもある。
			require.NoError(t, os.Mkdir(filepath.Join(f.dataRoot, uuid.New().String()), 0o700))
			recordingID, args, paths, _ := f.split(t)
			if deleted {
				f.deleteRecording(t, recordingID, paths[0])
			}

			var logs bytes.Buffer
			for range 2 {
				require.NoError(t, f.finalizeLogging(t, slog.NewTextHandler(&logs, &slog.HandlerOptions{AddSource: false, Level: slog.LevelWarn, ReplaceAttr: nil}), args))
			}
			assert.Empty(t, logs.String())
		})
	}
}

// TestFinalizeRemovesFromRemainingPools は、録画があるときに、1 つのプールのファイルを消せなくても、残りのファイルを消してからやり直すことを確認する。
func TestFinalizeRemovesFromRemainingPools(t *testing.T) {
	t.Parallel()
	skipWithoutPermissions(t)

	f := newFixture(t)
	_, raw, paths, second := f.split(t)
	var args segjoin.FinalizeArgs
	require.NoError(t, json.Unmarshal(raw, &args))
	// 書き込めないプールのファイルを、先に消させる。
	slices.Reverse(args.Removed)
	raw, err := json.Marshal(args)
	require.NoError(t, err)
	restore := chmod(t, second, 0o555)

	require.Error(t, f.finalize(t, raw))
	assert.NoFileExists(t, filepath.Join(f.dir, paths[1]))

	restore()
	require.NoError(t, f.finalize(t, raw))
	assert.NoFileExists(t, filepath.Join(second, "c.m2ts.part"))
	assert.Contains(t, f.jobs(t), kindAnalyze)
}

// TestFinalizeWaitsForPoolFailingToStat は、録画があるときに、プールのディレクトリの情報を読めなければ、間隔の延びるエラーではなく、
// 決まった間隔でやり直し、どのプールを待っているかをログに残すことを確認する (設計書 5.4)。応答しなくなった NFS などが、この状態になる。
func TestFinalizeWaitsForPoolFailingToStat(t *testing.T) {
	t.Parallel()
	skipWithoutPermissions(t)

	f := newFixture(t)
	_, args, paths, second := f.split(t)
	restore := chmod(t, filepath.Dir(second), 0)
	var logs bytes.Buffer
	err := f.finalizeLogging(t, slog.NewTextHandler(&logs, nil), args)
	restore()
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, err, &snooze)
	assert.Contains(t, logs.String(), "pool_id="+secondPool)
	assert.FileExists(t, filepath.Join(f.dir, paths[1]))

	require.NoError(t, f.finalize(t, args))
	assert.NoFileExists(t, filepath.Join(f.dir, paths[1]))
	assert.NoFileExists(t, filepath.Join(second, "c.m2ts.part"))
}

// TestJoinEndsWhenRecordingWithoutFilesIsDeleted は、ファイルのない録画をつなぐジョブが、録画を消せば終わることを確認する。
// 空のプールは、外れたディスクのマウントポイントと区別できないので、録画がある間は待つ (設計書 5.4)。
func TestJoinEndsWhenRecordingWithoutFilesIsDeleted(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, _ := f.recording(t, overlapping(f.original))
	require.NoError(t, os.RemoveAll(filepath.Join(f.dir, "録画")))

	var snooze *river.JobSnoozeError
	require.ErrorAs(t, f.join(t, recordingID), &snooze)
	_, err := f.pool.Exec(t.Context(), "DELETE FROM recordings WHERE id = $1", recordingID)
	require.NoError(t, err)
	var cancel *river.JobCancelError
	require.ErrorAs(t, f.join(t, recordingID), &cancel)
}

// TestFinalizeKeepsFilesOfJobWithoutStamps は、大きさと更新日時を控えていない、更新の前に投入したジョブでは、つないだファイルに置き換え、
// 自分のものか見分けられないファイルを残して、ログに出すことを確認する (設計書 0.7)。
func TestFinalizeKeepsFilesOfJobWithoutStamps(t *testing.T) {
	t.Parallel()

	for name, deleted := range map[string]bool{recordingKept: false, recordingDeleted: true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID, raw, paths, second := f.split(t)
			var args segjoin.FinalizeArgs
			require.NoError(t, json.Unmarshal(raw, &args))
			args.Joining = nil
			for i := range args.Removed {
				args.Removed[i].Stamp = nil
			}
			raw, err := json.Marshal(args)
			require.NoError(t, err)
			kept := []string{filepath.Join(f.dir, paths[1]), filepath.Join(second, "c.m2ts.part")}
			if deleted {
				f.deleteRecording(t, recordingID, paths[0])
				kept = append(kept, filepath.Join(f.dir, segjoin.JoiningPath(paths[0])))
			}

			var logs bytes.Buffer
			require.NoError(t, f.finalizeLogging(t, slog.NewTextHandler(&logs, nil), raw))
			assert.ElementsMatch(t, kept, existing(kept))
			assert.Equal(t, len(kept), strings.Count(logs.String(), "invariant="+string(domain.InvariantOwnFilesOnly)), logs.String())
			if !deleted {
				assert.NoFileExists(t, filepath.Join(f.dir, segjoin.JoiningPath(paths[0])))
				assert.Contains(t, f.jobs(t), kindAnalyze)
				// 終えたジョブをやり直しても、一時ファイルを見分けられないからと、エラーにはしない。
				require.NoError(t, f.finalize(t, raw))
			}
		})
	}
}

// TestFinalizeWaitsForJoinOfSamePath は、同じ名前の一時ファイルをほかの録画がつないでいる間は、録画があっても消されていても、
// 後片付けをせずに待つことを確認する。待たずに消すと、つないでいる途中の別の録画のファイルを消しうる (設計書 0.7)。
func TestFinalizeWaitsForJoinOfSamePath(t *testing.T) {
	t.Parallel()

	for name, deleted := range map[string]bool{recordingKept: false, recordingDeleted: true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordingID, paths := f.recording(t, overlapping(f.original))
			require.NoError(t, f.join(t, recordingID))
			args := f.jobs(t)[kindFinalize]
			if deleted {
				f.deleteRecording(t, recordingID, paths[0])
			}
			joining := segjoin.JoiningPath(paths[0])
			conn, err := f.pool.Acquire(t.Context())
			require.NoError(t, err)
			defer conn.Release()
			key := poolID + "/" + filepath.ToSlash(joining)
			_, err = conn.Exec(t.Context(), "SELECT pg_advisory_lock(hashtext('kotatsu.segjoin'), hashtext($1))", key)
			require.NoError(t, err)

			var snooze *river.JobSnoozeError
			require.ErrorAs(t, f.finalize(t, args), &snooze)
			assert.FileExists(t, filepath.Join(f.dir, joining), domain.InvariantOwnFilesOnly)
			assert.FileExists(t, filepath.Join(f.dir, paths[1]), domain.InvariantOwnFilesOnly)

			_, err = conn.Exec(t.Context(), "SELECT pg_advisory_unlock(hashtext('kotatsu.segjoin'), hashtext($1))", key)
			require.NoError(t, err)
			require.NoError(t, f.finalize(t, args))
			assert.NoFileExists(t, filepath.Join(f.dir, joining))
			assert.NoFileExists(t, filepath.Join(f.dir, paths[1]))
		})
	}
}

// TestFinalizeWaitsForEmptyMountPointOfRemovedSegment は、消すセグメントのプールだけが空のマウントポイントになっていれば、
// 消したとみなさずに待つことを確認する (設計書 5.4)。
func TestFinalizeWaitsForEmptyMountPointOfRemovedSegment(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, args, paths, second := f.split(t)
	restore := detach(t, second, "")
	var snooze *river.JobSnoozeError
	require.ErrorAs(t, f.finalize(t, args), &snooze)
	restore()
	assert.FileExists(t, filepath.Join(f.dir, segjoin.JoiningPath(paths[0])))

	require.NoError(t, f.finalize(t, args))
	assert.NoFileExists(t, filepath.Join(second, "c.m2ts.part"))
}

// TestFinalizeEndsAfterEmptyingPool は、セグメントを消してプールが空になった後、名前を確定させる前に失敗しても、やり直すと終わることを
// 確認する。空のプールを外れたディスクとみなすと、待ち続ける。
func TestFinalizeEndsAfterEmptyingPool(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	_, raw, paths, second := f.split(t)
	removed := filepath.Join(second, "c.m2ts.part")
	db := &hookDB{Pool: f.pool, hook: nil, commitErr: nil, commitLost: true}
	failed := false
	db.hook = func(context.Context) {
		if _, err := os.Stat(removed); err != nil && !failed {
			failed, db.commitErr = true, errors.New("connection reset by peer")
		}
	}
	var args segjoin.FinalizeArgs
	require.NoError(t, json.Unmarshal(raw, &args))
	worker := segjoin.NewFinalizeWorker(db, f.store, f.inserter, slog.New(slog.DiscardHandler), time.Now)
	require.Error(t, worker.Work(t.Context(), &river.Job[segjoin.FinalizeArgs]{JobRow: new(rivertype.JobRow), Args: args}))
	require.NoFileExists(t, removed)
	require.NotContains(t, f.jobs(t), kindAnalyze)

	require.NoError(t, f.finalize(t, raw))
	assert.FileExists(t, filepath.Join(f.dir, kago.TrimPart(paths[0])))
	assert.Contains(t, f.jobs(t), kindAnalyze)
}

// ownerLookupDB は、録画ファイルの持ち主を探す問い合わせに失敗する DB。
type ownerLookupDB struct {
	*pgxpool.Pool
}

func (db *ownerLookupDB) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := db.Pool.Begin(ctx)

	return &ownerLookupTx{Tx: tx}, err
}

type ownerLookupTx struct {
	pgx.Tx
}

func (tx *ownerLookupTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	if strings.Contains(sql, "name: GetRecordingFileOwner ") {
		return failedRow{}
	}

	return tx.Tx.QueryRow(ctx, sql, args...)
}

type failedRow struct{}

func (failedRow) Scan(...any) error { return errors.New("connection reset by peer") }

// TestFinalizeRetriesWhenOwnerIsUnknown は、録画が消された後の後片付けで、ファイルの持ち主を DB で確認できなければ、残して終えずに
// やり直すことを確認する。DB が戻れば消せるためである。
func TestFinalizeRetriesWhenOwnerIsUnknown(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, raw, paths, second := f.split(t)
	f.deleteRecording(t, recordingID, paths[0])
	files := []string{filepath.Join(f.dir, segjoin.JoiningPath(paths[0])), filepath.Join(f.dir, paths[1]), filepath.Join(second, "c.m2ts.part")}
	var args segjoin.FinalizeArgs
	require.NoError(t, json.Unmarshal(raw, &args))
	worker := segjoin.NewFinalizeWorker(&ownerLookupDB{Pool: f.pool}, f.store, f.inserter, slog.New(slog.DiscardHandler), time.Now)
	require.Error(t, worker.Work(t.Context(), &river.Job[segjoin.FinalizeArgs]{JobRow: new(rivertype.JobRow), Args: args}))
	assert.Equal(t, files, existing(files), domain.InvariantOwnFilesOnly)

	require.NoError(t, f.finalize(t, raw))
	assert.Empty(t, existing(files))
}

// TestFinalizeRetriesToRemoveDerivedFiles は、データディレクトリが見えているのに、元のセグメントの生成ファイルを消せなければ、
// 終えずにやり直すことを確認する。
func TestFinalizeRetriesToRemoveDerivedFiles(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	recordingID, paths := f.recording(t, overlapping(f.original))
	require.NoError(t, f.join(t, recordingID))
	args := f.jobs(t)[kindFinalize]
	// 中にディレクトリがあると、生成ファイルのディレクトリとはみなさず、消さない。
	derived := filepath.Join(f.dataRoot, f.segmentIDs[paths[1]].String())
	blocker := filepath.Join(derived, "blocker")
	require.NoError(t, os.Mkdir(blocker, 0o755))

	require.Error(t, f.finalize(t, args))
	assert.NotContains(t, f.jobs(t), kindAnalyze)

	require.NoError(t, os.Remove(blocker))
	require.NoError(t, f.finalize(t, args))
	assert.NoDirExists(t, derived)
	assert.Contains(t, f.jobs(t), kindAnalyze)
}
