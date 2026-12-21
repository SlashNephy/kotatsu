//go:build darwin

package power

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/ebitengine/purego"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
)

const (
	iokitPath          = "/System/Library/Frameworks/IOKit.framework/IOKit"
	coreFoundationPath = "/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation"
	// kCFStringEncodingASCII。名前と種類は ASCII だけで書く。
	cfStringEncodingASCII = 0x0600
	// kIOPMAssertionLevelOn。
	assertionLevelOn = 255
	// kIOPMAssertionTypePreventUserIdleSystemSleep。操作が無いことで眠るのだけを止める。蓋を閉じることと、メニューからのスリープは止めない。
	assertionTypePreventUserIdleSystemSleep = "PreventUserIdleSystemSleep"
	// kIOPMAutoWake。
	powerEventAutoWake = "wake"
	// kIOPMPowerEventTimeKey、kIOPMPowerEventAppNameKey、kIOPMPowerEventTypeKey。IOPMCopyScheduledPowerEvents が返す辞書のキー。
	powerEventTimeKey    = "time"
	powerEventAppNameKey = "scheduledby"
	powerEventTypeKey    = "eventtype"
	// kIOReturnSuccess。IOReturn は符号付きだが、エラーの値を 16 進で読めるよう、符号なしで受け取る。
	ioReturnSuccess = 0
)

// iokit は、purego で読み込んだ IOKit と CoreFoundation の関数。
type iokit struct {
	cfStringCreateWithCString func(alloc uintptr, s string, encoding uint32) uintptr
	cfDateCreate              func(alloc uintptr, at float64) uintptr
	cfRelease                 func(ref uintptr)
	assertionCreateWithName   func(assertionType uintptr, level uint32, name uintptr, id *uint32) uint32
	assertionRelease          func(id uint32) uint32
	schedulePowerEvent        func(at, id, eventType uintptr) uint32
	cancelScheduledPowerEvent func(at, id, eventType uintptr) uint32
	copyScheduledPowerEvents  func() uintptr
	cfArrayGetCount           func(array uintptr) int
	cfArrayGetValueAtIndex    func(array uintptr, index int) uintptr
	cfDictionaryGetValue      func(dict, key uintptr) uintptr
	cfEqual                   func(a, b uintptr) uint8
}

var _ scheduledWakes = new(iokit)

// loadIOKit は、IOKit と CoreFoundation を開き、使う関数を読む。
func loadIOKit() (*iokit, error) {
	iokitLib, err := purego.Dlopen(iokitPath, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, fmt.Errorf("failed to open IOKit: %w", err)
	}
	cfLib, err := purego.Dlopen(coreFoundationPath, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil, fmt.Errorf("failed to open CoreFoundation: %w", err)
	}
	k := new(iokit)
	for _, f := range []struct {
		lib  uintptr
		name string
		fptr any
	}{
		{cfLib, "CFStringCreateWithCString", &k.cfStringCreateWithCString},
		{cfLib, "CFDateCreate", &k.cfDateCreate},
		{cfLib, "CFRelease", &k.cfRelease},
		{iokitLib, "IOPMAssertionCreateWithName", &k.assertionCreateWithName},
		{iokitLib, "IOPMAssertionRelease", &k.assertionRelease},
		{iokitLib, "IOPMSchedulePowerEvent", &k.schedulePowerEvent},
		{iokitLib, "IOPMCancelScheduledPowerEvent", &k.cancelScheduledPowerEvent},
		{iokitLib, "IOPMCopyScheduledPowerEvents", &k.copyScheduledPowerEvents},
		{cfLib, "CFArrayGetCount", &k.cfArrayGetCount},
		{cfLib, "CFArrayGetValueAtIndex", &k.cfArrayGetValueAtIndex},
		{cfLib, "CFDictionaryGetValue", &k.cfDictionaryGetValue},
		{cfLib, "CFEqual", &k.cfEqual},
	} {
		// RegisterLibFunc は、関数がないと panic するので、先に Dlsym で確認する。
		sym, err := purego.Dlsym(f.lib, f.name)
		if err != nil {
			return nil, fmt.Errorf("failed to find %s: %w", f.name, err)
		}
		purego.RegisterFunc(f.fptr, sym)
	}

	return k, nil
}

// cfString は、s の CFString を作る。使い終えたら CFRelease で放す。
func (k *iokit) cfString(s string) (uintptr, error) {
	ref := k.cfStringCreateWithCString(0, s, cfStringEncodingASCII)
	if ref == 0 {
		return 0, fmt.Errorf("failed to create a CFString for %q", s)
	}

	return ref, nil
}

// powerEventArgs は、起こす予約を指す日時 (CFDate)、名前、種類を作り、f に渡す。作ったものは f の後で放す。
func (k *iokit) powerEventArgs(at time.Time, f func(date, id, eventType uintptr) error) error {
	date := k.cfDateCreate(0, cfAbsoluteTime(at))
	if date == 0 {
		return fmt.Errorf("failed to create a CFDate for %s", at)
	}
	defer k.cfRelease(date)
	id, err := k.cfString(Name)
	if err != nil {
		return err
	}
	defer k.cfRelease(id)
	eventType, err := k.cfString(powerEventAutoWake)
	if err != nil {
		return err
	}
	defer k.cfRelease(eventType)

	return f(date, id, eventType)
}

// powerEvent は、at と名前の起こす予約を、schedule か cancel で伝える。
func (k *iokit) powerEvent(call func(at, id, eventType uintptr) uint32, at time.Time) error {
	return k.powerEventArgs(at, func(date, id, eventType uintptr) error {
		if ret := call(date, id, eventType); ret != ioReturnSuccess {
			return fmt.Errorf("IOKit returned %#x", ret)
		}

		return nil
	})
}

// cancel は、at に置いた予約を取り消す。
func (k *iokit) cancel(at time.Time) error {
	return k.powerEvent(k.cancelScheduledPowerEvent, at)
}

// exists は、at と名前の起こす予約が OS に残っているかを、IOPMCopyScheduledPowerEvents の一覧で確認する。
// 一覧は CFDictionary の CFArray で、予約がなければ NULL が返る。取り出した値は一覧が持つので、放すのは一覧だけにする。
func (k *iokit) exists(at time.Time) (bool, error) {
	found := false
	err := k.powerEventArgs(at, func(date, id, eventType uintptr) error {
		events := k.copyScheduledPowerEvents()
		if events == 0 {
			return nil
		}
		defer k.cfRelease(events)
		keys := make([]uintptr, 0, 3)
		defer func() {
			for _, key := range keys {
				k.cfRelease(key)
			}
		}()
		for _, name := range []string{powerEventTimeKey, powerEventAppNameKey, powerEventTypeKey} {
			key, err := k.cfString(name)
			if err != nil {
				return err
			}
			keys = append(keys, key)
		}
		want := []uintptr{date, id, eventType}
		for i := range k.cfArrayGetCount(events) {
			if k.matches(k.cfArrayGetValueAtIndex(events, i), keys, want) {
				found = true

				return nil
			}
		}

		return nil
	})

	return found, err
}

// matches は、辞書 event の keys の値がそれぞれ want と等しいかを返す。CFEqual は NULL を渡すと落ちるので、値がなければ等しくないとする。
func (k *iokit) matches(event uintptr, keys, want []uintptr) bool {
	if event == 0 {
		return false
	}
	for i, key := range keys {
		v := k.cfDictionaryGetValue(event, key)
		if v == 0 || k.cfEqual(v, want[i]) == 0 {
			return false
		}
	}

	return true
}

// System は、macOS のスリープの抑止と起こす予約を扱う。
//
// 抑止は、IOPMAssertionCreateWithName で名前を付けて取り、IOPMAssertionRelease で外す。プロセスが落ちれば、OS が外す。
// 起こす予約は IOPMSchedulePowerEvent で置き、root が要る。
// 予約は OS が保持していて、プロセスを起動し直しても残るので、置いた時刻をデータディレクトリのファイルに書く。
type System struct {
	k      *iokit
	file   *wakeFile
	logger *slog.Logger
	clock  clock.Clock

	mu sync.Mutex
	// assertion は、取った抑止の ID。取っていなければ 0。
	assertion uint32
	// scheduled は、このプロセスが置いた予約の時刻。置いていなければゼロ。データディレクトリがなくても取り消せるよう、保持しておく。
	scheduled time.Time
}

// New は System を返す。
func New(opts *Options) (*System, error) {
	k, err := loadIOKit()
	if err != nil {
		return nil, err
	}

	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}

	clk := opts.Clock
	if clk == nil {
		clk = new(clock.Real)
	}

	return &System{k: k, file: newWakeFile(opts.DataDir), logger: logger, clock: clk, mu: sync.Mutex{}, assertion: 0, scheduled: time.Time{}}, nil
}

// SetInhibit は、操作の無いことで眠るのを止めるか、止めるのをやめる。
func (s *System) SetInhibit(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if on == (s.assertion != 0) {
		return nil
	}
	if !on {
		if ret := s.k.assertionRelease(s.assertion); ret != ioReturnSuccess {
			return fmt.Errorf("IOPMAssertionRelease returned %#x", ret)
		}
		s.assertion = 0

		return nil
	}
	assertionType, err := s.k.cfString(assertionTypePreventUserIdleSystemSleep)
	if err != nil {
		return err
	}
	defer s.k.cfRelease(assertionType)
	name, err := s.k.cfString(Name)
	if err != nil {
		return err
	}
	defer s.k.cfRelease(name)
	var id uint32
	if ret := s.k.assertionCreateWithName(assertionType, assertionLevelOn, name, &id); ret != ioReturnSuccess {
		return fmt.Errorf("IOPMAssertionCreateWithName returned %#x", ret)
	}
	s.assertion = id

	return nil
}

// ScheduleWake は、前の予約を取り消してから、at に起こす予約を置き、時刻をファイルに書く。
func (s *System) ScheduleWake(at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.cancelLocked(); err != nil {
		return err
	}
	// 取り消しは、置いたときと同じ時刻でないと効かないので、秒に切り捨ててそろえる。
	at = at.Truncate(time.Second)
	if err := s.k.powerEvent(s.k.schedulePowerEvent, at); err != nil {
		return fmt.Errorf("failed to schedule a wake (root is required): %w", err)
	}
	s.scheduled = at
	if err := s.file.write(at); err != nil {
		return fmt.Errorf("failed to record the scheduled wake: %w", err)
	}

	return nil
}

// CancelWake は、ファイルに書いた予約を取り消し、ファイルを消す。
func (s *System) CancelWake() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.cancelLocked()
}

// Close は、取った抑止を外す。
func (s *System) Close() error {
	return s.SetInhibit(false)
}

func (s *System) cancelLocked() error {
	if err := cancelWake(s.file, s.k, s.scheduled, s.clock.Now(), s.logger); err != nil {
		return err
	}
	s.scheduled = time.Time{}

	return nil
}
