// Package jobwindow は、後処理のジョブを始めてよい時間帯を扱う (設計書 6.1、#2613)。
package jobwindow

import (
	"errors"
	"fmt"
	"time"
)

// Kind は、時間帯を決められる後処理の種類。
type Kind string

const (
	// KindTranscode は、録画の変換 (設計書 6.1、#1253)。
	KindTranscode Kind = "transcode"
	// KindCMDetect は、CM の区間の見分け (録画とライブラリ)。
	KindCMDetect Kind = "cm_detect"
	// KindAutoCaptions は、字幕の自動生成 (録画とライブラリ、#1682)。
	KindAutoCaptions Kind = "auto_captions"
)

// Kinds は、時間帯を決められる後処理の種類の一覧を返す。画面に出す順に並べる。
func Kinds() []Kind {
	return []Kind{KindTranscode, KindCMDetect, KindAutoCaptions}
}

// IsKind は、kind が時間帯を決められる後処理の種類かどうかを返す。
func IsKind(kind string) bool {
	for _, k := range Kinds() {
		if string(k) == kind {
			return true
		}
	}

	return false
}

// KindOfJob は、River のジョブの種類から、時間帯を決められる後処理の種類を返す。ほかのジョブなら false。
func KindOfJob(jobKind string) (Kind, bool) {
	switch jobKind {
	case "recording_transcode":
		return KindTranscode, true
	case "recording_cm_detect", "library_cm_detect":
		return KindCMDetect, true
	case "recording_auto_captions", "library_auto_captions":
		return KindAutoCaptions, true
	default:
		return "", false
	}
}

// minutesPerDay は、1 日の分。
const minutesPerDay = 24 * 60

// ErrInvalidWindow は、時間帯の値が正しくないことを表す。
var ErrInvalidWindow = errors.New("invalid job window")

// Window は、始めてよい時間帯。Start と End は、表示のタイムゾーンでのその日の 0 時からの分。
// End が Start より前なら、日付をまたぐ (22:00〜6:00 など)。Start は含み、End は含まない。
type Window struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Validate は、時間帯の値を確かめる。どちらも 0〜1439 で、Start と End は同じにできない (長さのない時間帯になるため)。
func (w *Window) Validate() error {
	if w.Start < 0 || w.Start >= minutesPerDay || w.End < 0 || w.End >= minutesPerDay {
		return fmt.Errorf("%w: start and end must be between 0 and %d minutes", ErrInvalidWindow, minutesPerDay-1)
	}
	if w.Start == w.End {
		return fmt.Errorf("%w: start and end must differ", ErrInvalidWindow)
	}

	return nil
}

// minuteOf は、t の、location でのその日の 0 時からの分を返す。
func minuteOf(t time.Time, location *time.Location) int {
	local := t.In(location)

	return local.Hour()*60 + local.Minute()
}

// Contains は、t が時間帯の中かどうかを返す。
func (w *Window) Contains(t time.Time, location *time.Location) bool {
	minute := minuteOf(t, location)
	if w.Start < w.End {
		return w.Start <= minute && minute < w.End
	}

	return minute >= w.Start || minute < w.End
}

// Wait は、t から時間帯の次の始まりまでの時間を返す。t が時間帯の中なら 0。
// 夏時間の切り替えで、その日の始まりの時刻がないときは、time.Date の正規化に任せる。
func (w *Window) Wait(t time.Time, location *time.Location) time.Duration {
	if w.Contains(t, location) {
		return 0
	}
	local := t.In(location)
	start := time.Date(local.Year(), local.Month(), local.Day(), w.Start/60, w.Start%60, 0, 0, location)
	if !start.After(t) {
		start = time.Date(local.Year(), local.Month(), local.Day()+1, w.Start/60, w.Start%60, 0, 0, location)
	}

	return start.Sub(t)
}
