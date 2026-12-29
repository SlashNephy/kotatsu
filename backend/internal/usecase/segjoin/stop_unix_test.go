//go:build unix

package segjoin_test

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
)

// jobCancelTimeout は、nekonote がジョブに取りやめを伝えてから止まるまで待つ時間 (設計書 11.4)。
const jobCancelTimeout = 5 * time.Second

// trickle は、path を名前付きパイプに替え、data の先頭の burst バイトをまとめて、残りを 1 パケットずつ間を空けて流す。
// 読み終わらない大きなセグメントの代わりに使う。先頭が読まれたら、返したチャネルを閉じる。
func trickle(t *testing.T, path string, data []byte, burst int) <-chan struct{} {
	t.Helper()

	require.NoError(t, os.Remove(path))
	require.NoError(t, syscall.Mkfifo(path, 0o600))
	// 読み書きの両方で開くと、読む側を待たずに開ける。ただし、読む側が閉じても書き込みが失敗しないので、テストの終わりに止める。
	pipe, err := os.OpenFile(path, os.O_RDWR, 0)
	require.NoError(t, err)
	read, done := make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	t.Cleanup(func() {
		cancel()
		_ = pipe.Close()
		<-done
	})
	go func() {
		defer close(done)
		// パイプの容量は小さいので、先頭を書き終えたら、その大半は読まれている。
		if _, err := pipe.Write(data[:burst]); err != nil {
			return
		}
		close(read)
		for rest := data[burst:]; len(rest) > 0; rest = rest[ts.PacketSize:] {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
			if _, err := pipe.Write(rest[:ts.PacketSize]); err != nil {
				return
			}
		}
	}()

	return read
}

// startClient は、本番と同じく、テストの終わりを伝えない context で、つなぐジョブを実行するクライアントを動かす。
func (f *fixture) startClient(t *testing.T, joinWindow int) *jobs.Client {
	t.Helper()

	logger := slog.New(slog.DiscardHandler)
	workers := river.NewWorkers()
	river.AddWorker(workers, segjoin.NewJoinWorker(f.pool, f.store, f.inserter, logger, joinWindow))
	river.AddWorker(workers, segjoin.NewFinalizeWorker(f.pool, f.store, f.inserter, logger, time.Now))
	client, err := jobs.NewClient(f.pool, logger, &jobs.Options{PollOnly: false, Workers: workers, PeriodicJobs: nil})
	require.NoError(t, err)
	require.NoError(t, client.Start(context.WithoutCancel(t.Context())))

	return client
}

func stopAndCancel(t *testing.T, client *jobs.Client) error {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), jobCancelTimeout)
	defer cancel()

	return client.StopAndCancel(ctx)
}

// jobRow は、つなぐジョブの状態。
type jobRow struct {
	State   string
	Attempt int
	Errors  int
}

func (f *fixture) jobRow(t *testing.T, kind string) jobRow {
	t.Helper()

	rows, err := f.pool.Query(t.Context(), "SELECT state::text, attempt, coalesce(cardinality(errors), 0) FROM river_job WHERE kind = $1", kind)
	require.NoError(t, err)
	row, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[jobRow])
	require.NoError(t, err)

	return row
}

// TestJoinStops は、つないでいる途中で nekonote が止まるときに、つなぐジョブがすぐに終わり、次のプロセスが初めからつなぎ直せることを確認する (#3284)。
// 終わらないとジョブが実行中のまま残り、River が救い出すまで 3 時間以上待つ。最後の試行でも破棄されないよう、試した回数にも数えない。
func TestJoinStops(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// slow は、読み終わらないセグメントの番号。
		slow int
		// window は、重なりを探す範囲。
		window int
	}{
		{name: "最初のセグメントをコピーしている途中", slow: 0, window: window},
		{name: "次のセグメントで重なりを探している途中", slow: 1, window: window},
		{name: "次のセグメントの重なりより後をコピーしている途中", slow: 1, window: 500 << 10},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			segments := overlapping(f.original)
			recordingID, paths := f.recording(t, segments)
			before := f.files(t, recordingID)
			_, err := f.inserter.Insert(t.Context(), segjoin.JoinArgs{RecordingID: recordingID}, nil)
			require.NoError(t, err)
			// 次に試すのを、最後の 3 回目にする。
			_, err = f.pool.Exec(t.Context(), "UPDATE river_job SET attempt = 2 WHERE kind = $1", kindRecordingJoin)
			require.NoError(t, err)

			slow := filepath.Join(f.dir, paths[tt.slow])
			data := segments[tt.slow].data
			read := trickle(t, slow, data, len(data)/ts.PacketSize*9/10*ts.PacketSize)
			client := f.startClient(t, tt.window)
			select {
			case <-read:
			case <-time.After(30 * time.Second):
				require.Fail(t, "the job did not read the segment")
			}
			require.FileExists(t, filepath.Join(f.dir, segjoin.JoiningPath(paths[0])))
			require.NoError(t, stopAndCancel(t, client), "the job must stop when it is cancelled")

			assert.Equal(t, jobRow{State: string(rivertype.JobStateAvailable), Attempt: 2, Errors: 0}, f.jobRow(t, kindRecordingJoin))
			// 重なりが見つからないときのように、分けたまま残すと決めてはならない。
			assert.Equal(t, before, f.files(t, recordingID))
			assert.Len(t, f.jobs(t), 1, "no job may be enqueued by the stopped join")
			assert.NoFileExists(t, filepath.Join(f.dir, segjoin.JoiningPath(paths[0])))
			other := 1 - tt.slow
			got, err := os.ReadFile(filepath.Join(f.dir, paths[other]))
			require.NoError(t, err)
			assert.True(t, bytes.Equal(segments[other].data, got), "the segment must not change")
			f.assertUnlocked(t, recordingID.String(), poolID+"/"+filepath.ToSlash(segjoin.JoiningPath(paths[0])))

			// 次のプロセスは待たずにつなぎ直す。
			require.NoError(t, os.Remove(slow))
			require.NoError(t, os.WriteFile(slow, data, 0o600))
			next := f.startClient(t, window)
			t.Cleanup(func() { assert.NoError(t, stopAndCancel(t, next)) })
			require.EventuallyWithT(t, func(c *assert.CollectT) {
				var completed int
				require.NoError(c, f.pool.QueryRow(t.Context(),
					"SELECT count(*) FROM river_job WHERE kind = ANY($1) AND state = 'completed'", []string{kindRecordingJoin, kindFinalize}).Scan(&completed))
				assert.Equal(c, 2, completed)
			}, 30*time.Second, 50*time.Millisecond)
			assert.Equal(t, jobRow{State: string(rivertype.JobStateCompleted), Attempt: 3, Errors: 0}, f.jobRow(t, kindRecordingJoin))
			got, err = os.ReadFile(filepath.Join(f.dir, kago.TrimPart(paths[0])))
			require.NoError(t, err)
			assert.True(t, bytes.Equal(f.original, got), "the joined file differs from the original stream")
		})
	}
}

// assertUnlocked は、keys の advisory lock がどれも外れていることを確認する。
// 同じセッションはロックを重ねて取れるので、つなぐジョブが使ったかもしれないプールの接続を使わずに、別の接続で取ってみる。
func (f *fixture) assertUnlocked(t *testing.T, keys ...string) {
	t.Helper()

	conn, err := pgx.ConnectConfig(t.Context(), f.pool.Config().ConnConfig)
	require.NoError(t, err)
	defer func() { assert.NoError(t, conn.Close(context.WithoutCancel(t.Context()))) }()
	for _, key := range keys {
		var locked bool
		require.NoError(t, conn.QueryRow(t.Context(),
			"SELECT pg_try_advisory_lock(hashtext('kotatsu.segjoin'), hashtext($1::text))", key).Scan(&locked))
		assert.True(t, locked, "%s is still locked", key)
	}
}
