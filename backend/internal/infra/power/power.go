// Package power は、OS のスリープの抑止と、スリープから起こす予約を OS に伝える (#1522、設計書 11.7)。
//
// Windows では kernel32 の SetThreadExecutionState とタスク スケジューラ (schtasks) を、
// macOS では IOKit の電源管理の API を、cgo を使わずに purego で読み込んで呼ぶ。配布するバイナリを CGO_ENABLED=0 でクロスコンパイルするためである。
// ほかの OS では、New が ErrUnsupported を返す。
package power

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
)

// ErrUnsupported は、この OS ではスリープを扱わないことを表す。
var ErrUnsupported = errors.New("sleep control is not supported on this OS")

// Name は、抑止と起こす予約に付ける名前。pmset -g assertions は ASCII でない名前を空で出すので、ASCII だけにする。
const Name = "Kotatsu recording"

const (
	// DefaultTaskTimeLimit は、Windows の起こすタスクの実行の上限 (付録 A)。内容は何もせずに終わるコマンドなので、短くする。
	DefaultTaskTimeLimit = time.Minute
	// WakeTaskName は、Windows のタスク スケジューラに登録する、起こすタスクの名前。
	WakeTaskName = `\Kotatsu\Wake`
	// wakeFileName は、macOS で置いた予約の時刻を書く、データディレクトリの下のファイルの名前。
	wakeFileName = "sleep-wake"
	// wakeTempFileSuffix は、wakeFileName を書くときの一時ファイルの名前に足す末尾。
	wakeTempFileSuffix = ".tmp"
)

// errInvalidWakeFile は、置いた予約の時刻を書いたファイルの内容を、時刻として読めないことを表す。
var errInvalidWakeFile = errors.New("invalid wake file")

// Options は New の設定。
type Options struct {
	// DataDir は、macOS で置いた予約の時刻を書くデータディレクトリ。空なら書かない。
	DataDir string
	// Logger は、続けられる失敗を警告する先。nil なら出さない。
	Logger *slog.Logger
	// Clock は、macOS で、置いた予約の時刻を過ぎたかを決める時計。nil なら OS の時計。
	Clock clock.Clock
	// TaskTimeLimit は、Windows の起こすタスクの実行の上限。0 なら DefaultTaskTimeLimit にする。
	TaskTimeLimit time.Duration
}

// cfAbsoluteTimeEpoch は、CFAbsoluteTime の起点 (2001-01-01 UTC) の Unix 時刻。
const cfAbsoluteTimeEpoch = 978307200

// cfAbsoluteTime は、t を CFAbsoluteTime (2001-01-01 UTC からの秒) にする。秒に切り捨てた時刻を渡す。
func cfAbsoluteTime(t time.Time) float64 {
	return float64(t.Unix() - cfAbsoluteTimeEpoch)
}

// wakeFile は、置いた予約の時刻を書くファイル。macOS の予約は OS が保持していて、プロセスを起動し直しても残り、
// 置いたときと同じ時刻でないと取り消せないので、置いた時刻を残す。
type wakeFile struct {
	// path が空なら、読みも書きもしない。
	path string
}

func newWakeFile(dataDir string) *wakeFile {
	if dataDir == "" {
		return &wakeFile{path: ""}
	}

	return &wakeFile{path: filepath.Join(dataDir, wakeFileName)}
}

// read は、書いた時刻を返す。ファイルがなければ、ゼロと nil を返す。内容を時刻として読めなければ、errInvalidWakeFile を包んで返す。
func (f *wakeFile) read() (time.Time, error) {
	if f.path == "" {
		return time.Time{}, nil
	}
	data, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: failed to parse %s: %w", errInvalidWakeFile, f.path, err)
	}

	return time.Unix(sec, 0).UTC(), nil
}

// write は、at を Unix 時刻の秒で書く。
// 同じディレクトリの一時ファイルに書き、Sync でディスクに書き込んでから、名前を変えて置き換える。
// 書いている途中でプロセスが落ちたり電源が切れたりしても、空や書きかけのファイルを残さないためである (#2317)。
// 一時ファイルの名前は決めておき、落ちて残った一時ファイルも次に書くときに上書きする。
func (f *wakeFile) write(at time.Time) (err error) {
	if f.path == "" {
		return nil
	}
	tmpPath := f.path + wakeTempFileSuffix
	tmp, err := os.OpenFile(tmpPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.WriteString(strconv.FormatInt(at.Unix(), 10) + "\n"); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	// Windows では、開いたままのファイルの名前を変えられないので、先に閉じる。
	if err := tmp.Close(); err != nil {
		return err
	}

	return os.Rename(tmpPath, f.path)
}

// remove は、ファイルを消す。なければ何もしない。
func (f *wakeFile) remove() error {
	if f.path == "" {
		return nil
	}
	if err := os.Remove(f.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	return nil
}

// wakeTaskXML は、at に「スリープを解除して実行」するタスクの定義を、schtasks /XML が読む UTF-16 (BOM 付き) で返す。
//
// 実行者は SYSTEM (S-1-5-18) にし、権限は最小にする。バッテリーでも止めず、多重起動は無視する。
// 内容は、何もせずに終わるコマンドである。時刻は UTC で書く。
func wakeTaskXML(at time.Time, timeLimit time.Duration) []byte {
	doc := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>Wakes the computer before the next Kotatsu recording.</Description>
  </RegistrationInfo>
  <Triggers>
    <TimeTrigger>
      <StartBoundary>` + at.UTC().Format("2006-01-02T15:04:05Z") + `</StartBoundary>
      <Enabled>true</Enabled>
    </TimeTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>S-1-5-18</UserId>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <WakeToRun>true</WakeToRun>
    <ExecutionTimeLimit>PT` + strconv.Itoa(max(1, int(timeLimit/time.Second))) + `S</ExecutionTimeLimit>
    <Enabled>true</Enabled>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>cmd.exe</Command>
      <Arguments>/c exit 0</Arguments>
    </Exec>
  </Actions>
</Task>
`
	var buf bytes.Buffer
	// UTF-16 の BOM (リトルエンディアン)。
	buf.Write([]byte{0xff, 0xfe})
	for _, u := range utf16.Encode([]rune(doc)) {
		_ = binary.Write(&buf, binary.LittleEndian, u)
	}

	return buf.Bytes()
}

// scheduledWakes は、OS に置いた起こす予約を扱う。
type scheduledWakes interface {
	// cancel は、at に置いた予約を取り消す。
	cancel(at time.Time) error
	// exists は、at に置いた予約が OS に残っているかを返す。
	exists(at time.Time) (bool, error)
}

// cancelWake は、置いた予約を取り消し、時刻を書いたファイルを消す。
// scheduled は、このプロセスが置いた予約の時刻である。ゼロなら、前のプロセスが置いたまま残した予約の時刻をファイルから読む。
//
// 時刻を読めないファイルは警告して消し、続ける。書いている途中で落ちて壊れたファイルが残ると、消すまで次の予約を置けなくなるからである (#2317)。
// 取り消しに失敗しても、その予約が OS に残っていなければ、警告してファイルを消し、続ける。OS が予約を既に失っている場合である。
// 時刻を過ぎた予約は、OS が使い終えて消しているので、取り消さない。
func cancelWake(f *wakeFile, wakes scheduledWakes, scheduled, now time.Time, logger *slog.Logger) error {
	at := scheduled
	if at.IsZero() {
		var err error
		at, err = f.read()
		if errors.Is(err, errInvalidWakeFile) {
			logger.Warn("removing the unreadable file of the scheduled wake", slog.Any("error", err))

			return f.remove()
		}
		if err != nil {
			return err
		}
	}
	if at.IsZero() {
		return nil
	}
	if at.After(now) {
		if err := wakes.cancel(at); err != nil {
			if err := lostWake(wakes, at, err, logger); err != nil {
				return err
			}
		}
	}

	return f.remove()
}

// lostWake は、at の予約の取り消しが cancelErr で失敗したときに、その予約が OS に残っていなければ、警告して nil を返す。
// 残っているか、有無を確認できなければ、エラーを返す。
func lostWake(wakes scheduledWakes, at time.Time, cancelErr error, logger *slog.Logger) error {
	cancelErr = fmt.Errorf("failed to cancel the wake at %s: %w", at.Format(time.RFC3339), cancelErr)
	found, err := wakes.exists(at)
	if err != nil {
		return errors.Join(cancelErr, fmt.Errorf("failed to list the scheduled wakes: %w", err))
	}
	if found {
		return cancelErr
	}
	logger.Warn("the scheduled wake is no longer in the OS; forgetting it", slog.Any("error", cancelErr))

	return nil
}
