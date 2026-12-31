package assign

import (
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// tunerOfOvertime は、予約の延長した録画を足したチューナーを返す。足していなければ NoTuner を返す。
func tunerOfOvertime(tuners []*Tuner, reservationID uuid.UUID) int {
	for _, tuner := range tuners {
		if slices.ContainsFunc(tuner.Overtimes, func(o *Overtime) bool { return o.ReservationID == reservationID }) {
			return tuner.Index
		}
	}

	return NoTuner
}

// overtimeRows は、チューナー 0 に割り当てた、now の 5 分後まで延長している、チャンネルの違う count 件の録画を返す。
func overtimeRows(count int, now time.Time) []sqlc.ListOvertimeRecordingsRow {
	rows := make([]sqlc.ListOvertimeRecordingsRow, 0, count)
	for i := range count {
		rows = append(rows, sqlc.ListOvertimeRecordingsRow{
			ReservationID: uuid.New(), AssignedTuner: 0, PlannedEndAt: now.Add(-3 * time.Minute), ChannelType: "GR",
			Channel: string(rune('A' + i)), OvertimeUntil: new(now.Add(5 * time.Minute)), ExtensionLimitAt: nil,
		})
	}

	return rows
}

// TestAddOvertimes は、延長した録画を足すチューナーの選び方を確認する (設計書 4.5、#3305)。
// 延長した録画はどれもチューナー 0 に割り当ててあり、チャンネルは 21 から順に 1 つずつ違う。
func TestAddOvertimes(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 10, 10, 14, 3, 0, 0, time.UTC)
	const (
		unopened = iota
		opened
		// waiting は、繰り下がった番組を待っている録画。
		waiting
	)
	type recording struct{ tuner, progress int }
	tests := []struct {
		name string
		// types は、チューナーごとの種別。
		types []string
		// recordings は、録画が始まったとみなす、別のチャンネルの予約。
		recordings []recording
		overtimes  int
		// expired は、延長の上限を過ぎた、先頭の延長した録画の数。
		expired int
		// lastType は、空でなければ、最後の延長した録画の種別。
		lastType string
		// want は、延長した録画ごとの、足したチューナー。足さなければ NoTuner。
		want []int
		// reset は、録画が始まっていないものに戻した予約の番号。
		reset []int
	}{
		{name: "割り当てたチューナー", types: []string{"GR", "GR"}, recordings: []recording{}, overtimes: 1, want: []int{0}, reset: []int{}},
		{
			name: "割り当てたチューナーの予約をまだ録れていない", types: []string{"GR", "GR"}, recordings: []recording{{0, unopened}},
			overtimes: 1, want: []int{0}, reset: []int{0},
		},
		{
			name: "割り当てたチューナーの番号で別の録画を録れていて、空いているチューナーがある", types: []string{"GR", "GR", "GR"},
			recordings: []recording{{0, opened}, {1, unopened}}, overtimes: 1, want: []int{2}, reset: []int{},
		},
		{
			name: "割り当てたチューナーの番号で別の録画が番組を待っている", types: []string{"GR", "GR"},
			recordings: []recording{{0, waiting}}, overtimes: 1, want: []int{1}, reset: []int{},
		},
		{
			name: "ほかのチューナーは種別が違う", types: []string{"GR", "BS"},
			recordings: []recording{{0, opened}}, overtimes: 1, want: []int{NoTuner}, reset: []int{},
		},
		{
			name: "空いているチューナーが2つあれば、番号の小さいほう", types: []string{"GR", "GR", "GR"},
			recordings: []recording{{0, opened}}, overtimes: 1, want: []int{1}, reset: []int{},
		},
		{
			name: "上限を過ぎた延長があっても、ほかの延長は足す", types: []string{"GR"},
			recordings: []recording{}, overtimes: 2, expired: 1, want: []int{NoTuner, 0}, reset: []int{},
		},
		{
			name: "割り当てたチューナーがなくなり、足せる種別もない延長があっても、ほかの延長は足す", types: []string{"BS"},
			recordings: []recording{}, overtimes: 2, want: []int{NoTuner, 0}, reset: []int{}, lastType: "BS",
		},
		{name: "同じ番号のチューナーに割り当てた延長が2つある", types: []string{"GR", "GR"}, recordings: []recording{}, overtimes: 2, want: []int{0, 1}, reset: []int{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			in := &Inputs{Rows: []sqlc.ListAssignableReservationsRow{}, Reservations: []*Reservation{}, Tuners: []*Tuner{}, Defaults: domain.DefaultRecordingSettings(), ShareByService: false}
			for i, channelType := range tt.types {
				in.Tuners = append(in.Tuners, &Tuner{Index: i, Types: []string{channelType}, Blocks: []Block{}, Overtimes: []*Overtime{}})
			}
			for i, rec := range tt.recordings {
				r := (&Overtime{
					ReservationID: uuid.New(), ChannelType: "GR", Channel: string(rune('a' + i)), Service: 0,
					Start: now.Add(-3 * time.Minute), End: now.Add(27 * time.Minute),
				}).reservation(rec.tuner)
				if rec.progress == waiting {
					r.HeldSince = r.StartAt.Add(-time.Minute)
				}
				in.Reservations = append(in.Reservations, r)
				in.Rows = append(in.Rows, sqlc.ListAssignableReservationsRow{StreamOpened: rec.progress == opened})
			}
			rows := overtimeRows(tt.overtimes, now)
			for i := range tt.expired {
				rows[i].ExtensionLimitAt = new(now.Add(-time.Minute))
			}
			if tt.lastType != "" {
				rows[len(rows)-1].ChannelType = tt.lastType
			}

			in.addOvertimes(rows, now)
			got := make([]int, 0, len(rows))
			for _, row := range rows {
				got = append(got, tunerOfOvertime(in.Tuners, row.ReservationID))
			}
			assert.Equal(t, tt.want, got)
			reset := []int{}
			for i, r := range in.Reservations {
				if !r.Recording {
					reset = append(reset, i)
				}
			}
			assert.Equal(t, tt.reset, reset)
		})
	}
}
