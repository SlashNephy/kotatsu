package assign_test

import (
	"fmt"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"pgregory.net/rapid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
)

// waitingSince は、予約 r が、base から startMinute 分後にチューナー 0 で録画を始めた後に繰り下がり、今の開始を待っていることにする。
func waitingSince(r *assign.Reservation, startMinute int) *assign.Reservation {
	r.Recording, r.Tuner = true, 0
	r.HeldSince = base().Add(time.Duration(startMinute)*time.Minute - margin)

	return r
}

// TestAssignKeepsTunerOfWaitingRecording は、録画が始まった後に番組が繰り下がった予約が、新しい開始を待つ間も、番組の終わりまで
// チューナーを使うものとして割り当てることを確認する (recording-first、設計書 4.5 の手順 5、#3306)。
// 予約 1 は、0 分に録画を始めた後に、60〜90 分へ繰り下がった番組。
func TestAssignKeepsTunerOfWaitingRecording(t *testing.T) {
	t.Parallel()

	at := func(minute int) time.Time { return base().Add(time.Duration(minute) * time.Minute) }
	delayed := func() *assign.Reservation { return waitingSince(program(1, "27", 60, 30), 0) }
	// kept は、待っている予約の割り当て。録画する予定の時刻は、繰り下がった後の時刻にする。
	kept := &assign.Assignment{
		ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(60).Add(-margin), PlannedEnd: at(90).Add(margin),
	}
	conflict := func(n, startMinute, endMinute int) *assign.Assignment {
		return &assign.Assignment{
			ReservationID: reservationID(n), State: domain.AssignmentStateConflict, Tuner: assign.NoTuner,
			PlannedStart: at(startMinute).Add(-margin), PlannedEnd: at(endMinute).Add(margin),
		}
	}
	ok := func(n, tuner, startMinute, endMinute int) *assign.Assignment {
		return &assign.Assignment{
			ReservationID: reservationID(n), State: domain.AssignmentStateOK, Tuner: tuner,
			PlannedStart: at(startMinute).Add(-margin), PlannedEnd: at(endMinute).Add(margin),
		}
	}
	tests := []struct {
		name         string
		reservations []*assign.Reservation
		tuners       []*assign.Tuner
		want         []*assign.Assignment
		// wantPeers は、2 件目の予約の相手。
		wantPeers []uuid.UUID
	}{
		{
			name:         "待っている間に始まる別のチャンネルの予約は、優先度が高くても競合になる",
			reservations: []*assign.Reservation{delayed(), withPriority(program(2, "26", 20, 20), 10)},
			tuners:       grTuners(1),
			want:         []*assign.Assignment{kept, conflict(2, 20, 40)},
			wantPeers:    []uuid.UUID{reservationID(1)},
		},
		{
			name:         "ほかのチューナーが空いていれば、そちらで録る",
			reservations: []*assign.Reservation{delayed(), withPriority(program(2, "26", 20, 20), 10)},
			tuners:       grTuners(2),
			want:         []*assign.Assignment{kept, ok(2, 1, 20, 40)},
			wantPeers:    []uuid.UUID{},
		},
		{
			name:         "同じチャンネルの予約は、待っている録画とチューナーを共有する",
			reservations: []*assign.Reservation{delayed(), program(2, "27", 20, 20)},
			tuners:       grTuners(2),
			want:         []*assign.Assignment{kept, ok(2, 0, 20, 40)},
			wantPeers:    []uuid.UUID{},
		},
		{
			name:         "番組の終わりをまたぐ予約は、番組の後から録る",
			reservations: []*assign.Reservation{delayed(), withPriority(program(2, "26", 20, 100), 10)},
			tuners:       grTuners(1),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(60).Add(-margin), PlannedEnd: at(90)},
				{ReservationID: reservationID(2), State: domain.AssignmentStatePartial, Tuner: 0, PlannedStart: at(90), PlannedEnd: at(120).Add(margin)},
			},
			wantPeers: []uuid.UUID{reservationID(1)},
		},
		{
			// EDCB の予約の後は、待っている録画がつなぎ直すので、ほかの予約には空けない。待っている番組の予定の時刻は削らない。
			name:         "EDCB の予約が待っている間にチューナーをふさいでも、番組の予定の時刻は削らない",
			reservations: []*assign.Reservation{delayed(), withPriority(program(2, "26", 42, 10), 10)},
			tuners:       []*assign.Tuner{blocked(20, 40)},
			want:         []*assign.Assignment{kept, conflict(2, 42, 52)},
			wantPeers:    []uuid.UUID{reservationID(1)},
		},
		{
			// 待っている録画は、EDCB の予約がふさぐチューナーから、空いているチューナーへつなぎ直す。2 本とも空かない。
			name:         "EDCB の予約が待っている間にチューナーをふさいだら、待つ間は別のチューナーを使うものとする",
			reservations: []*assign.Reservation{delayed(), withPriority(program(2, "26", 20, 20), 10)},
			tuners:       []*assign.Tuner{blocked(20, 40), {Index: 1, Types: []string{typeGR}, Blocks: []assign.Block{}}},
			want:         []*assign.Assignment{kept, conflict(2, 20, 40)},
			wantPeers:    []uuid.UUID{reservationID(1)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := assign.Assign(tt.reservations, tt.tuners)
			assert.Equal(t, tt.want, got, domain.InvariantRecordingFirst)
			assert.Empty(t, assign.Violations(tt.reservations, tt.tuners, got))
			assert.Equal(t, tt.wantPeers, assign.Peers(tt.reservations, tt.tuners, got)[1])
		})
	}
}

// TestViolationsOfWaitingRecording は、待っている録画のチューナーに、待つ間に別のチャンネルの予約を置いた割り当てを、
// one-channel-per-tuner の違反として見つけることを確認する (設計書 0.7、#3306)。
func TestViolationsOfWaitingRecording(t *testing.T) {
	t.Parallel()

	reservations := []*assign.Reservation{waitingSince(program(1, "27", 60, 30), 0), program(2, "26", 20, 20)}
	assignments := []*assign.Assignment{
		{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: base().Add(time.Hour - margin), PlannedEnd: base().Add(90 * time.Minute)},
		{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: base().Add(20 * time.Minute), PlannedEnd: base().Add(40 * time.Minute)},
	}
	assert.Equal(t, []*assign.Violation{{
		Invariant: domain.InvariantOneChannelPerTuner, ReservationID: reservationID(1), OtherID: reservationID(2), Tuner: 0,
	}}, assign.Violations(reservations, grTuners(1), assignments))
}

// TestAssignPropertiesOfWaitingRecording は、録画中の番組がどれだけ繰り下がっても、守る条件 (設計書 0.7) に反さず、
// 結果が予約とチューナーを渡す順に左右されないことを確認する (#3306)。
func TestAssignPropertiesOfWaitingRecording(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		reservations, tuners := genInput(t)
		for i, r := range reservations {
			if !r.Recording || !rapid.Bool().Draw(t, fmt.Sprintf("delayed%d", i)) {
				continue
			}
			// 日付をまたぐ繰り下げも混ぜる。
			delay := time.Duration(rapid.IntRange(1, 26*60).Draw(t, fmt.Sprintf("delay%d", i))) * time.Minute
			r.HeldSince, r.PlannedEnd = r.StartAt.Add(-r.StartMargin), time.Time{}
			r.StartAt, r.EndAt = r.StartAt.Add(delay), r.EndAt.Add(delay)
		}
		got := assign.Assign(reservations, tuners)
		for _, v := range assign.Violations(reservations, tuners, got) {
			t.Fatalf("invariant %s is violated by %s and %s on tuner %d", v.Invariant, v.ReservationID, v.OtherID, v.Tuner)
		}

		reversed, reversedTuners := slices.Clone(reservations), slices.Clone(tuners)
		slices.Reverse(reversed)
		slices.Reverse(reversedTuners)
		assert.Equal(t, byID(got), byID(assign.Assign(reversed, reversedTuners)), domain.InvariantOrderIndependent)
	})
}
