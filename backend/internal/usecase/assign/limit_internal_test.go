package assign

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
)

// TestAssignCutOffRecording は、録り始めた後に番組がどこへ動いても、録画がチューナーを使うのは延長の上限までで、
// 守る条件 one-channel-per-tuner と recording-first に反しないことを確認する (設計書 0.7、4.5、#3317)。
func TestAssignCutOffRecording(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 10, 10, 13, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return base.Add(time.Duration(minutes) * time.Minute) }
	reservation := func(channel string, start, length int) *Reservation {
		return &Reservation{
			ID: id.New(), ChannelType: "GR", Channel: channel, StartAt: at(start), EndAt: at(start + length),
			StartMargin: 15 * time.Second, EndMargin: 15 * time.Second, Tuner: NoTuner,
		}
	}
	limit := at(210)
	tuners := []*Tuner{{Index: 0, Types: []string{"GR"}}}
	// 番組が動いた先と長さ、別のチャンネルの予約の開始を、上限の前後と翌日にかけてずらす。
	for start := 0; start <= 26*60; start += 7 {
		for _, length := range []int{1, 30, 120, 300} {
			moved := reservation("27", start, length)
			moved.Recording, moved.Tuner = true, 0
			if moved.fullStart().After(base) {
				moved.HeldSince = base
			}
			moved.cutOffAt(base, limit)
			require.True(t, moved.StartAt.Before(moved.EndAt), "start %d, length %d: %s - %s", start, length, moved.StartAt, moved.EndAt)
			for otherStart := 0; otherStart <= 26*60; otherStart += 45 {
				first, second := reservation("26", otherStart, 30), reservation("26", otherStart+20, 60)
				first.Priority = 1
				reservations := []*Reservation{moved, first, second}
				got := Assign(reservations, tuners)
				require.Empty(t, Violations(reservations, tuners, got), "start %d, length %d, other %d", start, length, otherStart)
				require.False(t, got[0].PlannedEnd.After(limit), "planned end %s", got[0].PlannedEnd)
				if moved.CutOff {
					require.Equal(t, domain.AssignmentStatePartial, got[0].State)
				}
			}
		}
	}
}
