package power

import (
	"log/slog"
	"time"
)

// テストから、OS に依らない部分を呼べるようにする。
const WakeFileName = wakeFileName

// WakeTaskXML は wakeTaskXML を呼ぶ。
func WakeTaskXML(at time.Time, timeLimit time.Duration) []byte { return wakeTaskXML(at, timeLimit) }

// CFAbsoluteTime は cfAbsoluteTime を呼ぶ。
func CFAbsoluteTime(t time.Time) float64 { return cfAbsoluteTime(t) }

// WakeFile は、置いた予約の時刻を書くファイル。
type WakeFile = wakeFile

// NewWakeFile は newWakeFile を呼ぶ。
func NewWakeFile(dataDir string) *WakeFile { return newWakeFile(dataDir) }

// Read は read を呼ぶ。
func (f *wakeFile) Read() (time.Time, error) { return f.read() }

// Write は write を呼ぶ。
func (f *wakeFile) Write(at time.Time) error { return f.write(at) }

// Remove は remove を呼ぶ。
func (f *wakeFile) Remove() error { return f.remove() }

// FakeWakes は、OS に置いた起こす予約の代わり。
type FakeWakes struct {
	// CancelErr は、取り消しが返すエラー。
	CancelErr error
	// Exists は、予約が OS に残っているかどうか。
	Exists bool
	// ExistsErr は、予約の有無の確認が返すエラー。
	ExistsErr error
	// Canceled は、取り消そうとした時刻。
	Canceled []time.Time
	// Checked は、残っているかを確認した時刻。
	Checked []time.Time
}

var _ scheduledWakes = new(FakeWakes)

func (w *FakeWakes) cancel(at time.Time) error {
	w.Canceled = append(w.Canceled, at)

	return w.CancelErr
}

func (w *FakeWakes) exists(at time.Time) (bool, error) {
	w.Checked = append(w.Checked, at)

	return w.Exists, w.ExistsErr
}

// CancelWake は cancelWake を呼ぶ。
func CancelWake(f *WakeFile, wakes *FakeWakes, scheduled, now time.Time) error {
	return cancelWake(f, wakes, scheduled, now, slog.New(slog.DiscardHandler))
}
