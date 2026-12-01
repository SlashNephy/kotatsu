package procprio_test

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/SlashNephy/kotatsu/internal/lib/procprio"
)

// niceOf は、/proc/<pid>/stat から、プロセスの nice 値を読む。
func niceOf(t *testing.T, pid int) int {
	t.Helper()

	return niceIn(t, "/proc/"+strconv.Itoa(pid)+"/stat")
}

// threadNiceOf は、/proc/<pid>/task/<tid>/stat から、スレッドの nice 値を読む。
func threadNiceOf(t *testing.T, pid, tid int) int {
	t.Helper()

	return niceIn(t, "/proc/"+strconv.Itoa(pid)+"/task/"+strconv.Itoa(tid)+"/stat")
}

// niceIn は、stat のファイルから nice 値を読む。
func niceIn(t *testing.T, path string) int {
	t.Helper()

	stat, err := os.ReadFile(path)
	require.NoError(t, err)
	// 2 番目の項目 (コマンド名) は括弧で囲まれ、空白を含み得るので、閉じ括弧の後から数える。nice は 19 番目の項目。
	fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	nice, err := strconv.Atoi(fields[16])
	require.NoError(t, err)

	return nice
}

// ioprioClassOf は、スレッド tid の I/O の優先度のクラスを返す (IOPRIO_CLASS_*)。
func ioprioClassOf(t *testing.T, tid int) int {
	t.Helper()

	const ioprioWhoProcess, ioprioClassShift = 1, 13
	prio, _, errno := unix.Syscall(unix.SYS_IOPRIO_GET, ioprioWhoProcess, uintptr(tid), 0)
	require.Zero(t, errno)

	return int(prio) >> ioprioClassShift
}

// threadsOf は、/proc/<pid>/task から、プロセス pid のスレッドの ID を返す。
func threadsOf(t *testing.T, pid int) []int {
	t.Helper()

	entries, err := os.ReadDir("/proc/" + strconv.Itoa(pid) + "/task")
	require.NoError(t, err)
	tids := make([]int, 0, len(entries))
	for _, entry := range entries {
		tid, err := strconv.Atoi(entry.Name())
		require.NoError(t, err)
		tids = append(tids, tid)
	}

	return tids
}

// ioprioClassIdle は、I/O の優先度の idle のクラス (IOPRIO_CLASS_IDLE)。
const ioprioClassIdle = 3

func TestLowererStart(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		lowerer     *procprio.Lowerer
		wantNice    func(parent int) int
		wantIOClass func(parent int) int
	}{
		{
			name: "最低の優先度に下げる", lowerer: procprio.New(slog.New(slog.DiscardHandler)),
			wantNice: func(int) int { return procprio.LowestNice }, wantIOClass: func(int) int { return ioprioClassIdle },
		},
		{
			name: "nil なら、優先度を変えない", lowerer: nil,
			wantNice: func(parent int) int { return parent }, wantIOClass: func(parent int) int { return parent },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cmd := exec.CommandContext(t.Context(), "sleep", "5")
			require.NoError(t, tt.lowerer.Start(cmd))
			t.Cleanup(func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			})
			// 比較の相手は、優先度を変えずに起動した子プロセス。このプロセスのスレッドは、Reader のテストが下げたものがあり得る。
			plain := exec.CommandContext(t.Context(), "sleep", "5")
			require.NoError(t, plain.Start())
			t.Cleanup(func() {
				_ = plain.Process.Kill()
				_ = plain.Wait()
			})
			assert.Equal(t, tt.wantNice(niceOf(t, plain.Process.Pid)), niceOf(t, cmd.Process.Pid))
			assert.Equal(t, tt.wantIOClass(ioprioClassOf(t, plain.Process.Pid)), ioprioClassOf(t, cmd.Process.Pid))
		})
	}
}

// TestLowerLowersAllThreads は、起動の後に子プロセスが作っていたスレッドも、すべて下げることを確認する。
// 子プロセスには、このテストのバイナリを使う。Go のランタイムは、起動するとすぐ複数のスレッドを作る。
func TestLowerLowersAllThreads(t *testing.T) {
	t.Parallel()

	// /proc/self/exe は、起動する側のこのテストのバイナリを指す。
	cmd := exec.CommandContext(t.Context(), "/proc/self/exe", "-test.run=^TestHelperSleep$")
	cmd.Env = append(os.Environ(), helperSleepEnv+"=1")
	stdout, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	// 子プロセスがランタイムの起動を終えてテストを始め、標準出力に 1 行書くのを待ってから下げる。
	_, err = bufio.NewReader(stdout).ReadString('\n')
	require.NoError(t, err)
	require.Greater(t, len(threadsOf(t, cmd.Process.Pid)), 1)

	require.NoError(t, procprio.Lower(cmd.Process.Pid))
	for _, tid := range threadsOf(t, cmd.Process.Pid) {
		assert.Equal(t, procprio.LowestNice, threadNiceOf(t, cmd.Process.Pid, tid), "thread %d", tid)
		assert.Equal(t, ioprioClassIdle, ioprioClassOf(t, tid), "thread %d", tid)
	}
}

// helperSleepEnv は、TestHelperSleep を子プロセスとして動かすときに付ける環境変数。
const helperSleepEnv = "PROCPRIO_HELPER_SLEEP"

// TestHelperSleep は、TestLowerLowersAllThreads の子プロセスとして、眠り続ける。環境変数がなければ何もしない。
func TestHelperSleep(t *testing.T) {
	t.Parallel()

	if os.Getenv(helperSleepEnv) == "" {
		return
	}
	_, _ = fmt.Fprintln(os.Stdout, "ready")
	time.Sleep(time.Minute)
}

// TestLowerReportsExitedProcess は、優先度を下げる前にプロセスが終わっていたら、警告しない理由 (errProcessGone) を返すことを確認する。
func TestLowerReportsExitedProcess(t *testing.T) {
	t.Parallel()

	assert.True(t, procprio.IsProcessGone(procprio.Lower(math.MaxInt32)))
}

// TestLowererRun は、Run が、コマンドの終わりを待ち、その終わり方を返すことを確認する。
func TestLowererRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		wantErr bool
	}{
		{name: "成功して終わる", wantErr: false},
		{name: "失敗して終わる", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cmd := exec.CommandContext(t.Context(), "true")
			if tt.wantErr {
				cmd = exec.CommandContext(t.Context(), "false")
			}
			err := procprio.New(slog.New(slog.DiscardHandler)).Run(cmd)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.NotNil(t, cmd.ProcessState)
		})
	}
}

// prioRecordingReader は、Read を呼んだ OS スレッドの I/O の優先度のクラスを控えながら、data を chunk バイトずつ返す。
type prioRecordingReader struct {
	t       *testing.T
	data    []byte
	chunk   int
	classes []int
}

func (r *prioRecordingReader) Read(p []byte) (int, error) {
	r.classes = append(r.classes, ioprioClassOf(r.t, unix.Gettid()))
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data[:min(r.chunk, len(r.data))])
	r.data = r.data[n:]

	return n, nil
}

// TestLowererReader は、Reader が、元の Reader の内容をそのまま返し、元の Read を I/O の優先度が idle のスレッドで呼ぶことを確認する。
// 読み終えた後にもう一度読んでも、新しいスレッドで同じように読む。
func TestLowererReader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		lowerer   *procprio.Lowerer
		wantClass func(parent int) int
	}{
		{name: "idle のスレッドで読む", lowerer: procprio.New(slog.New(slog.DiscardHandler)), wantClass: func(int) int { return ioprioClassIdle }},
		{name: "nil なら、優先度を変えずに読む", lowerer: nil, wantClass: func(parent int) int { return parent }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// nil のときは、このゴルーチンのスレッドで読むので、スレッドを固定して、その優先度と比較する。
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			data := []byte("0123456789abcdefghij")
			src := &prioRecordingReader{t: t, data: data, chunk: 3, classes: []int{}}
			r := tt.lowerer.Reader(src)
			got, err := io.ReadAll(r)
			require.NoError(t, err)
			assert.Equal(t, data, got)
			n, err := r.Read(make([]byte, 1))
			assert.Zero(t, n)
			require.ErrorIs(t, err, io.EOF)

			want := tt.wantClass(ioprioClassOf(t, unix.Gettid()))
			for i, class := range src.classes {
				assert.Equal(t, want, class, "read %d", i)
			}
		})
	}
}
