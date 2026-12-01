package procprio

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	// lowestNice は、Linux の最も低い優先度の nice 値。
	lowestNice = 19
	// ioprioWhoProcess は、ioprio_set で、優先度を変える相手をスレッドの ID で指すこと (IOPRIO_WHO_PROCESS)。
	ioprioWhoProcess = 1
	// ioprioClassIdle は、ほかに I/O を待つものがないときだけディスクを使う I/O の優先度のクラス (IOPRIO_CLASS_IDLE)。
	ioprioClassIdle = 3
	// ioprioClassShift は、ioprio の値の中で、クラスを置く位置 (IOPRIO_CLASS_SHIFT)。
	ioprioClassShift = 13
	// maxPasses は、スレッドの一覧を読み直す回数の上限。スレッドを作り続けるプロセスで、いつまでも読み直さないようにする。
	maxPasses = 10
)

// errProcessGone は、優先度を下げる前に、プロセスがもう終わっていたこと。
var errProcessGone = errors.New("the process has already exited")

// prepare は、起動する前の準備をする。Linux では、起動した後に下げるので、何もしない。
func prepare(*exec.Cmd) {}

// lower は、プロセス pid のすべてのスレッドの nice 値を 19 にし、I/O の優先度を idle のクラスにする。
// どちらもスレッドごとの値で、その後にプロセスが作るスレッドは、作ったスレッドの値を引き継ぐ。
// I/O の idle のクラスにすると、録画の書き込みとディスクを取り合っても、録画の書き込みが先にディスクを使える (設計書 6.1)。
// I/O の優先度を見ない I/O スケジューラー (none など) では、下げても順番は変わらない。
// スレッドの一覧を読んでから下げるまでに、下げる前のスレッドが新しいスレッドを作り得るので、新しいスレッドが見つからなくなるまで読み直す。
func lower(pid int) error {
	lowered := map[int]struct{}{}
	errs := []error{}
	for range maxPasses {
		tids, err := threadsOf(pid)
		if errors.Is(err, errProcessGone) && len(lowered) > 0 {
			break
		}
		if err != nil {
			return err
		}
		found := false
		for _, tid := range tids {
			if _, ok := lowered[tid]; ok {
				continue
			}
			found = true
			lowered[tid] = struct{}{}
			if err := lowerThread(tid); err != nil && !errors.Is(err, syscall.ESRCH) {
				errs = append(errs, err)
			}
		}
		if !found {
			break
		}
	}

	return errors.Join(errs...)
}

// threadsOf は、/proc/<pid>/task から、プロセス pid のスレッドの ID を返す。プロセスがもう終わっていれば errProcessGone を返す。
func threadsOf(pid int) ([]int, error) {
	entries, err := os.ReadDir("/proc/" + strconv.Itoa(pid) + "/task")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errProcessGone
	}
	if err != nil {
		return nil, fmt.Errorf("failed to list the threads of process %d: %w", pid, err)
	}
	tids := make([]int, 0, len(entries))
	for _, entry := range entries {
		if tid, err := strconv.Atoi(entry.Name()); err == nil {
			tids = append(tids, tid)
		}
	}
	if len(tids) == 0 {
		return nil, errProcessGone
	}

	return tids, nil
}

// lowerThread は、スレッド tid の nice 値と I/O の優先度を下げる。片方が失敗しても、もう片方は試す。
// スレッドがもう終わっていれば、ESRCH を含むエラーを返す。
func lowerThread(tid int) error {
	errs := []error{}
	if err := syscall.Setpriority(syscall.PRIO_PROCESS, tid, lowestNice); err != nil {
		errs = append(errs, fmt.Errorf("failed to set the nice value of thread %d: %w", tid, err))
	}
	if err := setIdleIOPriority(tid); err != nil {
		errs = append(errs, fmt.Errorf("failed to set the I/O priority of thread %d: %w", tid, err))
	}

	return errors.Join(errs...)
}

// setIdleIOPriority は、スレッド tid の I/O の優先度を idle のクラスにする。
func setIdleIOPriority(tid int) error {
	if _, _, errno := unix.Syscall(unix.SYS_IOPRIO_SET, ioprioWhoProcess, uintptr(tid), ioprioClassIdle<<ioprioClassShift); errno != 0 {
		return errno
	}

	return nil
}
