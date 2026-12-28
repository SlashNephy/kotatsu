package assign_test

import (
	"fmt"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"pgregory.net/rapid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
)

// TestViolations は、守る条件 (設計書 0.7) に反する割り当てを見つけ、反しない割り当てを違反にしないことを確認する。
func TestViolations(t *testing.T) {
	t.Parallel()

	at := func(minute int) time.Time { return base().Add(time.Duration(minute) * time.Minute) }
	assigned := func(n, tuner, startMinute, endMinute int) *assign.Assignment {
		return &assign.Assignment{
			ReservationID: reservationID(n), State: domain.AssignmentStateOK, Tuner: tuner, PlannedStart: at(startMinute), PlannedEnd: at(endMinute),
		}
	}
	conflicted := func(n, startMinute, endMinute int) *assign.Assignment {
		a := assigned(n, assign.NoTuner, startMinute, endMinute)
		a.State = domain.AssignmentStateConflict

		return a
	}
	// recordingUntil は、チューナー 0 で録画が始まっていて、前の計算では plannedEnd 分まで録る予定だった予約。
	recordingUntil := func(r *assign.Reservation, plannedEnd int) *assign.Reservation {
		r.Recording, r.Tuner, r.PlannedEnd = true, 0, at(plannedEnd)

		return r
	}
	overlap := func(n, other int) []*assign.Violation {
		return []*assign.Violation{{
			Invariant: domain.InvariantOneChannelPerTuner, ReservationID: reservationID(n), OtherID: reservationID(other), Tuner: 0,
		}}
	}
	cut := []*assign.Violation{{
		Invariant: domain.InvariantRecordingFirst, ReservationID: reservationID(1), OtherID: uuid.Nil(), Tuner: 0,
	}}

	tests := []struct {
		name         string
		reservations []*assign.Reservation
		tuners       []*assign.Tuner
		assignments  []*assign.Assignment
		want         []*assign.Violation
	}{
		{
			name:         "no reservations",
			reservations: []*assign.Reservation{},
			tuners:       grTuners(1),
			assignments:  []*assign.Assignment{},
			want:         []*assign.Violation{},
		},
		{
			name:         "different channels overlap on a tuner",
			reservations: []*assign.Reservation{program(1, "27", 0, 30), program(2, "26", 29, 30)},
			tuners:       grTuners(1),
			assignments:  []*assign.Assignment{assigned(1, 0, 0, 30), assigned(2, 0, 29, 59)},
			want:         overlap(1, 2),
		},
		{
			// 間に短い予約があっても、長い予約と、その後の予約の重なりを見つける。
			name:         "a long recording overlaps a later one beyond a short one",
			reservations: []*assign.Reservation{program(1, "27", 0, 60), program(2, "27", 5, 5), program(3, "26", 40, 30)},
			tuners:       grTuners(1),
			assignments:  []*assign.Assignment{assigned(1, 0, 0, 60), assigned(2, 0, 5, 10), assigned(3, 0, 40, 70)},
			want:         overlap(1, 3),
		},
		{
			name:         "different channels are adjacent on a tuner",
			reservations: []*assign.Reservation{program(1, "27", 0, 30), program(2, "26", 30, 30)},
			tuners:       grTuners(1),
			assignments:  []*assign.Assignment{assigned(1, 0, 0, 30), assigned(2, 0, 30, 60)},
			want:         []*assign.Violation{},
		},
		{
			name:         "different channels overlap on different tuners",
			reservations: []*assign.Reservation{program(1, "27", 0, 30), program(2, "26", 0, 30)},
			tuners:       grTuners(2),
			assignments:  []*assign.Assignment{assigned(1, 0, 0, 30), assigned(2, 1, 0, 30)},
			want:         []*assign.Violation{},
		},
		{
			name:         "the same channel shares a tuner",
			reservations: []*assign.Reservation{program(1, "27", 0, 30), program(2, "27", 0, 30)},
			tuners:       grTuners(1),
			assignments:  []*assign.Assignment{assigned(1, 0, 0, 30), assigned(2, 0, 0, 30)},
			want:         []*assign.Violation{},
		},
		{
			name:         "edcb does not share a tuner between services on the same channel",
			reservations: []*assign.Reservation{onService(program(1, "27", 0, 30), 1), onService(program(2, "27", 0, 30), 2)},
			tuners:       grTuners(1),
			assignments:  []*assign.Assignment{assigned(1, 0, 0, 30), assigned(2, 0, 0, 30)},
			want:         overlap(1, 2),
		},
		{
			// 競合した予約はチューナーを使わないので、時間が重なっても違反ではない。
			name:         "conflicting reservations do not use a tuner",
			reservations: []*assign.Reservation{program(1, "27", 0, 30), program(2, "26", 0, 30)},
			tuners:       []*assign.Tuner{},
			assignments:  []*assign.Assignment{conflicted(1, 0, 30), conflicted(2, 0, 30)},
			want:         []*assign.Violation{},
		},
		{
			name:         "a recording reservation keeps its tuner and core",
			reservations: []*assign.Reservation{recordingUntil(program(1, "27", 0, 30), 30)},
			tuners:       grTuners(2),
			assignments:  []*assign.Assignment{assigned(1, 0, 0, 30)},
			want:         []*assign.Violation{},
		},
		{
			name:         "a recording reservation is moved",
			reservations: []*assign.Reservation{recordingUntil(program(1, "27", 0, 30), 30)},
			tuners:       grTuners(2),
			assignments:  []*assign.Assignment{assigned(1, 1, 0, 30)},
			want:         cut,
		},
		{
			name:         "a recording reservation conflicts",
			reservations: []*assign.Reservation{recordingUntil(program(1, "27", 0, 30), 30)},
			tuners:       grTuners(1),
			assignments:  []*assign.Assignment{conflicted(1, 0, 30)},
			want:         cut,
		},
		{
			// 録画が始まっていない予約と、守られた予約があっても、その後の予約の違反を見つける。
			name: "a recording reservation is moved after others that are fine",
			reservations: []*assign.Reservation{
				program(1, "27", 0, 30), recordingUntil(program(2, "27", 0, 30), 30), recordingUntil(program(3, "27", 0, 30), 30),
			},
			tuners:      grTuners(2),
			assignments: []*assign.Assignment{assigned(1, 0, 0, 30), assigned(2, 0, 0, 30), assigned(3, 1, 0, 30)},
			want: []*assign.Violation{{
				Invariant: domain.InvariantRecordingFirst, ReservationID: reservationID(3), OtherID: uuid.Nil(), Tuner: 0,
			}},
		},
		{
			name:         "the core of a recording reservation is cut",
			reservations: []*assign.Reservation{recordingUntil(program(1, "27", 0, 30), 30)},
			tuners:       grTuners(1),
			assignments:  []*assign.Assignment{assigned(1, 0, 0, 29)},
			want:         cut,
		},
		{
			name:         "the start of a recording reservation is cut",
			reservations: []*assign.Reservation{recordingUntil(program(1, "27", 0, 30), 30)},
			tuners:       grTuners(1),
			assignments:  []*assign.Assignment{assigned(1, 0, 1, 30)},
			want:         cut,
		},
		{
			name:         "a recording reservation is cut and still overlaps another channel",
			reservations: []*assign.Reservation{recordingUntil(program(1, "27", 0, 30), 30), program(2, "26", 20, 30)},
			tuners:       grTuners(1),
			assignments:  []*assign.Assignment{assigned(1, 0, 0, 25), assigned(2, 0, 20, 50)},
			want:         append(overlap(1, 2), cut...),
		},
		{
			// 終了マージンは、録画が始まった後も、後の録画に譲る。
			name:         "a recording reservation gives up its end margin",
			reservations: []*assign.Reservation{recordingUntil(program(1, "27", 0, 30), 31)},
			tuners:       grTuners(1),
			assignments:  []*assign.Assignment{assigned(1, 0, 0, 30)},
			want:         []*assign.Violation{},
		},
		{
			// 一部のみで録り始めた予約は、前の予定の終わりまでを守る。
			name:         "a partially recording reservation keeps its previous end",
			reservations: []*assign.Reservation{recordingUntil(program(1, "27", 0, 30), 20)},
			tuners:       grTuners(1),
			assignments:  []*assign.Assignment{assigned(1, 0, 0, 20)},
			want:         []*assign.Violation{},
		},
		{
			name:         "a partially recording reservation is cut before its previous end",
			reservations: []*assign.Reservation{recordingUntil(program(1, "27", 0, 30), 20)},
			tuners:       grTuners(1),
			assignments:  []*assign.Assignment{assigned(1, 0, 0, 19)},
			want:         cut,
		},
		{
			name:         "a reservation that is not recording may be cut",
			reservations: []*assign.Reservation{program(1, "27", 0, 30)},
			tuners:       grTuners(1),
			assignments:  []*assign.Assignment{assigned(1, 0, 0, 10)},
			want:         []*assign.Violation{},
		},
		{
			// 録画が始まった予約も、EDCB の予約には譲る。
			name:         "a recording reservation yields to edcb",
			reservations: []*assign.Reservation{recordingUntil(program(1, "27", 0, 30), 30)},
			tuners:       []*assign.Tuner{blocked(10, 20)},
			assignments:  []*assign.Assignment{assigned(1, 0, 0, 10)},
			want:         []*assign.Violation{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, assign.Violations(tt.reservations, tt.tuners, tt.assignments))
		})
	}
}

// TestViolationsOfAssign は、割り当ての結果を、EDCB の予約がチューナーをふさぐ場合も含めて、違反としないことを確認する。
// 違反とすると、neko が、正しい割り当てでもエラーのログを出し続ける。
func TestViolationsOfAssign(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		reservations, tuners := genInput(t)
		if rapid.Bool().Draw(t, "edcb") {
			blockTuners(t, reservations, tuners)
		}
		if violations := assign.Violations(reservations, tuners, assign.Assign(reservations, tuners)); len(violations) > 0 {
			t.Fatalf("the assignment violates %s: %+v", violations[0].Invariant, violations[0])
		}
	})
}

// blockTuners は、入力を EDCB のものにする。予約の相乗りの単位をサービスにし、EDCB の予約がチューナーをふさぐ時間帯を足す。
func blockTuners(t *rapid.T, reservations []*assign.Reservation, tuners []*assign.Tuner) {
	services := map[string]int64{"27": 1, "26": 2, "BS": 3}
	for i, r := range reservations {
		r.Service = services[r.Channel]
		// 録画が始まった予約は、チャンネルごとに 1 本のチューナーで録っているので、同じチャンネルでは同じサービスにする。
		if !r.Recording && rapid.Bool().Draw(t, fmt.Sprintf("subService%d", i)) {
			r.Service += 10
		}
	}
	for _, tuner := range tuners {
		for i := range rapid.IntRange(0, 2).Draw(t, fmt.Sprintf("blocks%d", tuner.Index)) {
			start := base().Add(time.Duration(rapid.IntRange(0, 300).Draw(t, fmt.Sprintf("block%d-%d", tuner.Index, i))) * time.Minute)
			minutes := rapid.IntRange(1, 120).Draw(t, fmt.Sprintf("blockMinutes%d-%d", tuner.Index, i))
			tuner.Blocks = append(tuner.Blocks, assign.Block{Start: start, End: start.Add(time.Duration(minutes) * time.Minute)})
		}
	}
}
