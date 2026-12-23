package domain_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

func TestFinishedRecordingState(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		gaps        bool
		judgedDrops int64
		want        domain.RecordingState
	}{
		{name: "途切れもドロップもない", gaps: false, judgedDrops: 0, want: domain.RecordingStateCompleted},
		{name: "ドロップがある", gaps: false, judgedDrops: 1, want: domain.RecordingStateCompletedWithErrors},
		{name: "途切れた区間がある", gaps: true, judgedDrops: 0, want: domain.RecordingStatePartial},
		{name: "途切れた区間を、ドロップより優先する", gaps: true, judgedDrops: 1, want: domain.RecordingStatePartial},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, domain.FinishedRecordingState(tt.gaps, tt.judgedDrops))
		})
	}
}

func TestRejudgeRecordingState(t *testing.T) {
	t.Parallel()

	const (
		recording  = domain.RecordingStateRecording
		completed  = domain.RecordingStateCompleted
		withErrors = domain.RecordingStateCompletedWithErrors
		partial    = domain.RecordingStatePartial
		failed     = domain.RecordingStateFailed
	)
	tests := []struct {
		name        string
		current     domain.RecordingState
		gaps        *bool
		judgedDrops int64
		want        domain.RecordingState
	}{
		{name: "完了の録画にドロップが見つかった", current: completed, gaps: nil, judgedDrops: 1, want: withErrors},
		{name: "ドロップありの録画で、判定対象のドロップがなくなった", current: withErrors, gaps: nil, judgedDrops: 0, want: completed},
		{name: "途切れありの録画は、途切れた区間を求めなければ変えない", current: partial, gaps: nil, judgedDrops: 1, want: partial},
		{name: "途切れた区間が見つかった", current: completed, gaps: new(true), judgedDrops: 1, want: partial},
		{name: "途切れた区間がなくなり、ドロップがある", current: partial, gaps: new(false), judgedDrops: 1, want: withErrors},
		{name: "途切れた区間がなくなり、ドロップもない", current: partial, gaps: new(false), judgedDrops: 0, want: completed},
		{name: "録画中は変えない", current: recording, gaps: new(true), judgedDrops: 1, want: recording},
		{name: "中止は変えない", current: domain.RecordingStateStopped, gaps: new(true), judgedDrops: 1, want: domain.RecordingStateStopped},
		{name: "失敗は変えない", current: failed, gaps: new(true), judgedDrops: 1, want: failed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, domain.RejudgeRecordingState(tt.current, tt.gaps, tt.judgedDrops))
		})
	}
}
