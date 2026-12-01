//go:build darwin

package power_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/power"
)

// TestScheduledWakeExists は、IOPMCopyScheduledPowerEvents の一覧を読めて、置いていない時刻の予約を無いとすることを確認する (#2317)。
// 予約を置くには root が要るので、置いた予約が見つかることは、ここでは確認しない。
func TestScheduledWakeExists(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		at   time.Time
	}{
		{name: "a time far in the future", at: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)},
		{name: "a time in the past", at: time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			found, err := power.ScheduledWakeExists(tt.at)
			require.NoError(t, err)
			assert.False(t, found)
		})
	}
}
