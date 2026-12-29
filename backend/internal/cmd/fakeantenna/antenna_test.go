package main

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestAiringStart(t *testing.T) {
	t.Parallel()

	jst := time.FixedZone("JST", 9*60*60)
	tests := []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{"昼は 10 分前に始まる", time.Date(2026, 12, 29, 12, 0, 30, 0, jst), time.Date(2026, 12, 29, 11, 50, 0, 0, jst)},
		{"日付が替わる直前は 10 分前に始まる", time.Date(2026, 12, 29, 23, 59, 59, 0, jst), time.Date(2026, 12, 29, 23, 49, 0, 0, jst)},
		{"0 時ちょうどは 0 時に始まる", time.Date(2026, 12, 30, 0, 0, 0, 0, jst), time.Date(2026, 12, 30, 0, 0, 0, 0, jst)},
		{"0 時 8 分は前日にせず 0 時に始まる", time.Date(2026, 12, 30, 0, 8, 0, 0, jst), time.Date(2026, 12, 30, 0, 0, 0, 0, jst)},
		{"0 時 10 分は 0 時に始まる", time.Date(2026, 12, 30, 0, 10, 0, 0, jst), time.Date(2026, 12, 30, 0, 0, 0, 0, jst)},
		{"0 時 11 分は 10 分前に始まる", time.Date(2026, 12, 30, 0, 11, 0, 0, jst), time.Date(2026, 12, 30, 0, 1, 0, 0, jst)},
		{"UTC の時刻も日本時間の日付で判定する", time.Date(2026, 12, 29, 15, 8, 0, 0, time.UTC), time.Date(2026, 12, 30, 0, 0, 0, 0, jst)},
		{"UTC の 0 時 8 分は日本時間の朝なので 10 分前に始まる", time.Date(2026, 12, 30, 0, 8, 0, 0, time.UTC), time.Date(2026, 12, 30, 8, 58, 0, 0, jst)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.WithinDuration(t, tt.want, airingStart(tt.now), 0)
		})
	}
}
