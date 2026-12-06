package jobwindow_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/jobwindow"
)

func TestWindowWait(t *testing.T) {
	t.Parallel()

	tokyo, err := time.LoadLocation("Asia/Tokyo")
	require.NoError(t, err)
	at := func(hour, minute int) time.Time {
		return time.Date(2026, 12, 6, hour, minute, 0, 0, tokyo)
	}
	night := &jobwindow.Window{Start: 22 * 60, End: 6 * 60}
	day := &jobwindow.Window{Start: 9 * 60, End: 17 * 60}

	tests := []struct {
		name   string
		window *jobwindow.Window
		now    time.Time
		want   time.Duration
	}{
		{name: "日付をまたぐ時間帯の、始まりちょうどは中", window: night, now: at(22, 0), want: 0},
		{name: "日付をまたぐ時間帯の、0 時を過ぎた後も中", window: night, now: at(3, 30), want: 0},
		{name: "日付をまたぐ時間帯の、終わりちょうどは外。その日の 22 時まで待つ", window: night, now: at(6, 0), want: 16 * time.Hour},
		{name: "日付をまたぐ時間帯の、昼は外。その日の 22 時まで待つ", window: night, now: at(21, 59), want: time.Minute},
		{name: "日付をまたがない時間帯の中", window: day, now: at(12, 0), want: 0},
		{name: "日付をまたがない時間帯の、始まりの前は、その日の始まりまで待つ", window: day, now: at(8, 0), want: time.Hour},
		{name: "日付をまたがない時間帯の、終わりの後は、次の日の始まりまで待つ", window: day, now: at(17, 0), want: 16 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.window.Wait(tt.now, tokyo))
		})
	}
}

func TestWindowValidate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		window  *jobwindow.Window
		wantErr bool
	}{
		{name: "日付をまたぐ時間帯", window: &jobwindow.Window{Start: 22 * 60, End: 6 * 60}, wantErr: false},
		{name: "始まりと終わりが同じ", window: &jobwindow.Window{Start: 60, End: 60}, wantErr: true},
		{name: "24 時以降", window: &jobwindow.Window{Start: 0, End: 24 * 60}, wantErr: true},
		{name: "負の値", window: &jobwindow.Window{Start: -1, End: 60}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.window.Validate()
			if tt.wantErr {
				require.ErrorIs(t, err, jobwindow.ErrInvalidWindow)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestKindOfJob(t *testing.T) {
	t.Parallel()

	tests := []struct {
		jobKind string
		want    jobwindow.Kind
		ok      bool
	}{
		{jobKind: "recording_transcode", want: jobwindow.KindTranscode, ok: true},
		{jobKind: "library_cm_detect", want: jobwindow.KindCMDetect, ok: true},
		{jobKind: "recording_auto_captions", want: jobwindow.KindAutoCaptions, ok: true},
		{jobKind: "recording_join", want: "", ok: false},
	}
	for _, tt := range tests {
		t.Run(tt.jobKind, func(t *testing.T) {
			t.Parallel()

			got, ok := jobwindow.KindOfJob(tt.jobKind)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.ok, ok)
		})
	}
}
