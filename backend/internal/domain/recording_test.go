package domain_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

// TestRecordingCutOffAt は、番組の終わりが延長の上限より後ろへ動き、上限で止めた録画だけで、上限の時刻を返すことを確認する (設計書 5.5、#3397)。
func TestRecordingCutOffAt(t *testing.T) {
	t.Parallel()

	limit := time.Date(2026, 12, 1, 16, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		state domain.RecordingState
		end   time.Time
		limit *time.Time
		until *time.Time
		want  *time.Time
	}{
		{name: "上限で止めた", state: domain.RecordingStatePartial, end: limit.Add(time.Hour), limit: &limit, until: &limit, want: &limit},
		{name: "上限を少し過ぎて止めた", state: domain.RecordingStatePartial, end: limit.Add(time.Hour), limit: &limit, until: new(limit.Add(time.Second)), want: &limit},
		{name: "上限の前に途切れた", state: domain.RecordingStatePartial, end: limit.Add(time.Hour), limit: &limit, until: new(limit.Add(-time.Second)), want: nil},
		{name: "番組が上限ちょうどに終わった", state: domain.RecordingStatePartial, end: limit, limit: &limit, until: &limit, want: nil},
		{name: "上限がない", state: domain.RecordingStatePartial, end: limit.Add(time.Hour), limit: nil, until: &limit, want: nil},
		{name: "終えた時刻がない", state: domain.RecordingStatePartial, end: limit.Add(time.Hour), limit: &limit, until: nil, want: nil},
		{name: "録画中", state: domain.RecordingStateRecording, end: limit.Add(time.Hour), limit: &limit, until: nil, want: nil},
		{name: "ユーザーが中止した", state: domain.RecordingStateStopped, end: limit.Add(time.Hour), limit: &limit, until: &limit, want: nil},
		{name: "失敗した", state: domain.RecordingStateFailed, end: limit.Add(time.Hour), limit: &limit, until: &limit, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			recording := domain.Recording{State: tt.state, EndAt: tt.end, ExtensionLimitAt: tt.limit, RecordedUntil: tt.until}
			assert.Equal(t, tt.want, recording.CutOffAt())
		})
	}
}
