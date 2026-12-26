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

const (
	typeGR = "GR"
	typeBS = "BS"
	margin = 15 * time.Second
)

func base() time.Time {
	return time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)
}

func reservationID(n int) uuid.UUID {
	return uuid.MustParse(fmt.Sprintf("00000000-0000-0000-0000-%012d", n))
}

// program は、base から startMinute 分後に始まる minutes 分の、GR の channel の予約。
func program(n int, channel string, startMinute, minutes int) *assign.Reservation {
	start := base().Add(time.Duration(startMinute) * time.Minute)

	return &assign.Reservation{
		ID: reservationID(n), ChannelType: typeGR, Channel: channel, Service: 0,
		StartAt: start, EndAt: start.Add(time.Duration(minutes) * time.Minute),
		StartMargin: margin, EndMargin: margin, Priority: 0, Recording: false, Tuner: 0, PlannedEnd: time.Time{},
	}
}

func withPriority(r *assign.Reservation, priority int) *assign.Reservation {
	r.Priority = priority

	return r
}

func recordingOn(r *assign.Reservation, tuner int) *assign.Reservation {
	r.Recording, r.Tuner = true, tuner

	return r
}

// recordingHalf は、予約 r が、チューナー 0 で、前の計算では本編の半ばまでを録る予定で録り始めたことにする。
func recordingHalf(r *assign.Reservation) *assign.Reservation {
	r.Recording, r.Tuner, r.PlannedEnd = true, 0, r.StartAt.Add(r.EndAt.Sub(r.StartAt)/2)

	return r
}

func startingLater(r *assign.Reservation, d time.Duration) *assign.Reservation {
	r.StartAt = r.StartAt.Add(d)

	return r
}

func endingLater(r *assign.Reservation, d time.Duration) *assign.Reservation {
	r.EndAt = r.EndAt.Add(d)

	return r
}

func onBS(r *assign.Reservation) *assign.Reservation {
	r.ChannelType = typeBS

	return r
}

func grTuners(n int) []*assign.Tuner {
	tuners := make([]*assign.Tuner, 0, n)
	for i := range n {
		tuners = append(tuners, &assign.Tuner{Index: i, Types: []string{typeGR}, Blocks: []assign.Block{}})
	}

	return tuners
}

func TestAssign(t *testing.T) {
	t.Parallel()

	at := func(minute int) time.Time { return base().Add(time.Duration(minute) * time.Minute) }
	tests := []struct {
		name         string
		reservations []*assign.Reservation
		tuners       []*assign.Tuner
		want         []*assign.Assignment
	}{
		{
			name:         "back-to-back programs on one tuner trim the end margin of the earlier one first",
			reservations: []*assign.Reservation{program(1, "27", 0, 30), program(2, "26", 30, 30)},
			tuners:       grTuners(1),
			want: []*assign.Assignment{
				// 前の録画の終了マージンを先に削り、それでも重なる分は後の録画の開始マージンを削る。本編はどちらも削らない。
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(30), PlannedEnd: at(60).Add(margin)},
			},
		},
		{
			name: "only the end margin of the earlier one is trimmed when it is enough",
			reservations: []*assign.Reservation{
				program(1, "27", 0, 30),
				// 本編どうしの間が 20 秒あり、マージンは 10 秒重なる。前の録画の終了マージンを 10 秒削れば、後の開始マージンは残る。
				startingLater(program(2, "26", 30, 30), 20*time.Second),
			},
			tuners: grTuners(1),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30).Add(5 * time.Second)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(30).Add(5 * time.Second), PlannedEnd: at(60).Add(margin)},
			},
		},
		{
			name:         "a second tuner is chosen when it avoids trimming",
			reservations: []*assign.Reservation{program(1, "27", 0, 30), program(2, "26", 30, 30)},
			tuners:       grTuners(2),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30).Add(margin)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 1, PlannedStart: at(30).Add(-margin), PlannedEnd: at(60).Add(margin)},
			},
		},
		{
			// 同じチャンネルで続く番組は、マージンが重なっても 1 本のチューナーを共有するので、1 本しかなくてもマージンを削らない (#641)。
			name:         "back-to-back programs on the same channel share one tuner without trimming",
			reservations: []*assign.Reservation{program(1, "27", 0, 30), program(2, "27", 30, 30)},
			tuners:       grTuners(1),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30).Add(margin)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(30).Add(-margin), PlannedEnd: at(60).Add(margin)},
			},
		},
		{
			name:         "same channel shares one tuner",
			reservations: []*assign.Reservation{program(1, "27", 0, 60), program(2, "27", 30, 60)},
			tuners:       grTuners(1),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(60).Add(margin)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(30).Add(-margin), PlannedEnd: at(90).Add(margin)},
			},
		},
		{
			name: "higher priority wins and the lower one is cut partially",
			reservations: []*assign.Reservation{
				program(1, "27", 0, 60),
				withPriority(program(2, "26", 30, 60), 5),
			},
			tuners: grTuners(1),
			want: []*assign.Assignment{
				// 優先度の低い方の本編を削る。本編はマージンより優先するので、高い方の開始マージンは、低い方の残った本編に譲る。
				{ReservationID: reservationID(1), State: domain.AssignmentStatePartial, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(30), PlannedEnd: at(90).Add(margin)},
			},
		},
		{
			name:         "conflict when the core is covered entirely",
			reservations: []*assign.Reservation{program(1, "27", 0, 60), program(2, "26", 10, 30)},
			tuners:       grTuners(1),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(60).Add(margin)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateConflict, Tuner: assign.NoTuner, PlannedStart: at(10).Add(-margin), PlannedEnd: at(40).Add(margin)},
			},
		},
		{
			name: "concurrent programs on the same channel are counted once",
			reservations: []*assign.Reservation{
				withPriority(program(1, "27", 0, 60), 10),
				withPriority(program(2, "27", 0, 60), 10),
				program(3, "26", 0, 90),
			},
			tuners: grTuners(1),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(60)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(60)},
				{ReservationID: reservationID(3), State: domain.AssignmentStatePartial, Tuner: 0, PlannedStart: at(60), PlannedEnd: at(90).Add(margin)},
			},
		},
		{
			name: "the margin of the winner does not swallow the remaining core of the loser",
			reservations: []*assign.Reservation{
				func() *assign.Reservation {
					r := withPriority(program(1, "27", 0, 30), 10)
					r.EndMargin = 15 * time.Minute

					return r
				}(),
				func() *assign.Reservation {
					r := program(2, "26", 20, 20)
					r.StartMargin, r.EndMargin = 0, 0

					return r
				}(),
			},
			tuners: grTuners(1),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30)},
				{ReservationID: reservationID(2), State: domain.AssignmentStatePartial, Tuner: 0, PlannedStart: at(30), PlannedEnd: at(40)},
			},
		},
		{
			name: "conflict when no tuner receives the channel type",
			reservations: []*assign.Reservation{
				onBS(program(1, "BS15_0", 0, 30)),
			},
			tuners: grTuners(2),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateConflict, Tuner: assign.NoTuner, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30).Add(margin)},
			},
		},
		{
			name: "recording reservation keeps its tuner even against a higher priority",
			reservations: []*assign.Reservation{
				recordingOn(program(1, "27", -10, 60), 1),
				withPriority(program(2, "26", 0, 30), 10),
			},
			tuners: grTuners(2),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 1, PlannedStart: at(-10).Add(-margin), PlannedEnd: at(50).Add(margin)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30).Add(margin)},
			},
		},
		{
			// 録画が始まった後も、録画の前と同じく、前の録画の終了マージンを削る。戻すと、後の録画の冒頭が欠ける (#520)。
			name:         "recording reservation still gives its end margin to the next one",
			reservations: []*assign.Reservation{recordingOn(program(1, "27", 0, 30), 0), program(2, "26", 30, 30)},
			tuners:       grTuners(1),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(30), PlannedEnd: at(60).Add(margin)},
			},
		},
		{
			// チューナーを選ぶときも、録画中の予約が終了マージンを譲れることを見込む (#520)。
			// チューナー 1 では録画中の A が終了マージンを譲るので、後の録画の開始マージンは削られない。
			// チューナー 0 では C の終了マージンを譲っても 5 秒足りないので、チューナー 1 を選ぶ。
			name: "a tuner with a recording reservation that can give its end margin is chosen",
			reservations: []*assign.Reservation{
				recordingOn(program(1, "27", 0, 30), 1),
				endingLater(program(3, "25", 0, 30), 10*time.Second),
				startingLater(program(2, "26", 30, 30), 20*time.Second),
			},
			tuners: grTuners(2),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 1, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30).Add(5 * time.Second)},
				{ReservationID: reservationID(3), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30).Add(10*time.Second + margin)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 1, PlannedStart: at(30).Add(5 * time.Second), PlannedEnd: at(60).Add(margin)},
			},
		},
		{
			// 録画中の予約と同じチャンネルで重なる予約は、録り始める前も、空いたチューナーより、録画中のチューナーを共有する。
			name: "a program on the same channel shares the tuner of the recording one",
			reservations: []*assign.Reservation{
				recordingOn(program(1, "27", 0, 60), 1),
				program(2, "27", 30, 60),
			},
			tuners: grTuners(2),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 1, PlannedStart: at(0).Add(-margin), PlannedEnd: at(60).Add(margin)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 1, PlannedStart: at(30).Add(-margin), PlannedEnd: at(90).Add(margin)},
			},
		},
		{
			// 本編は、録画中の予約のものを優先する。後の録画の本編を削る。
			name: "recording reservation keeps its core against a later higher priority one",
			reservations: []*assign.Reservation{
				recordingOn(program(1, "27", 0, 60), 0),
				withPriority(program(2, "26", 30, 60), 10),
			},
			tuners: grTuners(1),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(60)},
				{ReservationID: reservationID(2), State: domain.AssignmentStatePartial, Tuner: 0, PlannedStart: at(60), PlannedEnd: at(90).Add(margin)},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, assign.Assign(tt.reservations, tt.tuners))
		})
	}
}

// TestAssignKeepsLongestCorePart は、負けた予約が、本編の残る区間のうち最も長いものを録ることを確認する (#1718)。
func TestAssignKeepsLongestCorePart(t *testing.T) {
	t.Parallel()

	at := func(minute int) time.Time { return base().Add(time.Duration(minute) * time.Minute) }
	tests := []struct {
		name         string
		reservations []*assign.Reservation
		want         []*assign.Assignment
	}{
		{
			// 同時に始まる優先度の高い予約に負けたら、後半を残す。前半は残らないので、勝った方の開始マージンも奪わない (#1718)。
			name: "the lower one starting at the same time keeps its later part",
			reservations: []*assign.Reservation{
				program(1, "26", 0, 60),
				withPriority(program(2, "27", 0, 30), 5),
			},
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStatePartial, Tuner: 0, PlannedStart: at(30), PlannedEnd: at(60).Add(margin)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30)},
			},
		},
		{
			// 優先度の高い予約を含む予約は、前と後ろのうち長い方を残す (#1718)。
			name: "the lower one containing the higher one keeps the longer side",
			reservations: []*assign.Reservation{
				program(1, "26", 0, 120),
				withPriority(program(2, "27", 5, 25), 5),
			},
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStatePartial, Tuner: 0, PlannedStart: at(30), PlannedEnd: at(120).Add(margin)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(5).Add(-margin), PlannedEnd: at(30)},
			},
		},
		{
			// 負けた予約が破棄した側は、空いているので、さらに優先度の低い予約が録る。
			name: "a lower one records the part given up by a cut one",
			reservations: []*assign.Reservation{
				withPriority(program(1, "27", 20, 10), 10),
				withPriority(program(2, "26", 0, 60), 5),
				withPriority(program(3, "25", 0, 20), 1),
			},
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(20), PlannedEnd: at(30)},
				{ReservationID: reservationID(2), State: domain.AssignmentStatePartial, Tuner: 0, PlannedStart: at(30), PlannedEnd: at(60).Add(margin)},
				{ReservationID: reservationID(3), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(20)},
			},
		},
		{
			// 複数の予約に負けたら、本編の残る区間のうち、最も長いものを残す (#1718)。
			name: "the lower one keeps the longest part left by several higher ones",
			reservations: []*assign.Reservation{
				program(1, "26", 0, 100),
				withPriority(program(2, "27", 40, 10), 5),
				withPriority(program(3, "25", 55, 45), 5),
			},
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStatePartial, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(40)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(40), PlannedEnd: at(50).Add(margin)},
				{ReservationID: reservationID(3), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(55).Add(-margin), PlannedEnd: at(100).Add(margin)},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, assign.Assign(tt.reservations, grTuners(1)))
		})
	}
}

// TestAssignConflictsOnlyLostReservations は、同じチャンネルで続く予約のうち、本編の残らない予約だけを競合にし、
// 本編の残る予約は割り当てることを確認する (#2299)。
func TestAssignConflictsOnlyLostReservations(t *testing.T) {
	t.Parallel()

	at := func(minute int) time.Time { return base().Add(time.Duration(minute) * time.Minute) }
	tests := []struct {
		name         string
		reservations []*assign.Reservation
		tuners       []*assign.Tuner
		want         []*assign.Assignment
	}{
		{
			// 1 と 2 はマージンで重なり、1 つの需要になる。1 の本編は、優先度の高い 3 にすべて削られる。
			name: "the following program on the same channel is recorded",
			reservations: []*assign.Reservation{
				program(1, "27", 0, 30),
				program(2, "27", 30, 30),
				withPriority(program(3, "26", -10, 40), 10),
			},
			tuners: grTuners(1),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateConflict, Tuner: assign.NoTuner, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30).Add(margin)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(30), PlannedEnd: at(60).Add(margin)},
				{ReservationID: reservationID(3), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(-10).Add(-margin), PlannedEnd: at(30)},
			},
		},
		{
			// 残った 2 は、競合になった 1 の優先度ではなく、自身の優先度で、ほかの予約と比較する。
			name: "the remaining program competes with its own priority",
			reservations: []*assign.Reservation{
				withPriority(program(1, "27", 0, 30), 5),
				program(2, "27", 30, 30),
				withPriority(program(3, "26", -10, 40), 10),
				withPriority(program(4, "25", 30, 30), 3),
			},
			tuners: grTuners(1),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateConflict, Tuner: assign.NoTuner, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30).Add(margin)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateConflict, Tuner: assign.NoTuner, PlannedStart: at(30).Add(-margin), PlannedEnd: at(60).Add(margin)},
				{ReservationID: reservationID(3), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(-10).Add(-margin), PlannedEnd: at(30)},
				{ReservationID: reservationID(4), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(30), PlannedEnd: at(60).Add(margin)},
			},
		},
		{
			// 1 はチューナー 0 で、2 はチューナー 1 で本編をすべて削られる。どちらも、もう一方のチューナーなら全編を録れる。
			name: "the lost program is placed on another tuner",
			reservations: []*assign.Reservation{
				program(1, "27", 0, 10),
				program(2, "27", 10, 60),
				withPriority(program(3, "26", 0, 10), 10),
				withPriority(program(4, "25", 10, 60), 10),
			},
			tuners: grTuners(2),
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 1, PlannedStart: at(0).Add(-margin), PlannedEnd: at(10)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(10), PlannedEnd: at(70).Add(margin)},
				{ReservationID: reservationID(3), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(10)},
				{ReservationID: reservationID(4), State: domain.AssignmentStateOK, Tuner: 1, PlannedStart: at(10), PlannedEnd: at(70).Add(margin)},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, assign.Assign(tt.reservations, tt.tuners))
		})
	}
}

// TestAssignPartialRecording は、一部のみの予定で録り始めた予約が、前の予定の終わりより後ろを、
// 自身の優先度の順番が来るまで譲れない区間にしないことを確認する (#2300)。チューナーは 1 本。
func TestAssignPartialRecording(t *testing.T) {
	t.Parallel()

	at := func(minute int) time.Time { return base().Add(time.Duration(minute) * time.Minute) }
	tests := []struct {
		name         string
		reservations []*assign.Reservation
		want         []*assign.Assignment
	}{
		{
			// 1 は、優先度の高い 2 に 30 分以降を譲る予定で録り始めた。録り始めた後も、2 からチューナーを取り返さない。
			name: "the higher priority one keeps the tuner",
			reservations: []*assign.Reservation{
				recordingHalf(program(1, "27", 0, 60)),
				withPriority(program(2, "26", 30, 20), 10),
			},
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStatePartial, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(30), PlannedEnd: at(50).Add(margin)},
			},
		},
		{
			// 優先度の高い予約がなくなれば、譲るはずだった区間も録る。
			name: "the rest is recorded when the higher priority one is gone",
			reservations: []*assign.Reservation{
				recordingHalf(program(1, "27", 0, 60)),
			},
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(60).Add(margin)},
			},
		},
		{
			// 譲るはずだった区間は、優先度の低い予約には譲らない。
			name: "the rest is not given to a lower priority one",
			reservations: []*assign.Reservation{
				recordingHalf(program(1, "27", 0, 60)),
				withPriority(program(2, "26", 40, 50), -1),
			},
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(60)},
				{ReservationID: reservationID(2), State: domain.AssignmentStatePartial, Tuner: 0, PlannedStart: at(60), PlannedEnd: at(90).Add(margin)},
			},
		},
		{
			// 同じチャンネルで続く 2 は、1 の譲った区間の後ろにあるので、1 と 1 つの需要にまとめず、録り始めた 1 の手番で置かない。
			name: "the following program on the same channel does not join the recording one",
			reservations: []*assign.Reservation{
				recordingHalf(program(1, "27", 0, 60)),
				program(2, "27", 60, 30),
				withPriority(program(3, "26", 30, 30), 10),
				withPriority(program(4, "26", 60, 30), 10),
			},
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStatePartial, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateConflict, Tuner: assign.NoTuner, PlannedStart: at(60).Add(-margin), PlannedEnd: at(90).Add(margin)},
				{ReservationID: reservationID(3), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(30), PlannedEnd: at(60).Add(margin)},
				{ReservationID: reservationID(4), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(60).Add(-margin), PlannedEnd: at(90).Add(margin)},
			},
		},
		{
			// 全編を録る予定で録り始めた 1 に、マージンで重なる同じチャンネルの 2 も、録り始めるまでは自身の優先度で置く。
			name: "the following program on the same channel waits for its own turn",
			reservations: []*assign.Reservation{
				recordingOn(program(1, "27", 0, 30), 0),
				program(2, "27", 30, 30),
				withPriority(program(3, "26", 30, 30), 10),
			},
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(30)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateConflict, Tuner: assign.NoTuner, PlannedStart: at(30).Add(-margin), PlannedEnd: at(60).Add(margin)},
				{ReservationID: reservationID(3), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(30), PlannedEnd: at(60).Add(margin)},
			},
		},
		{
			// 優先度の高い予約が後ろにずれたら、空いた区間まで録る。
			name: "the rest is recorded up to the higher priority one",
			reservations: []*assign.Reservation{
				recordingHalf(program(1, "27", 0, 60)),
				withPriority(program(2, "26", 40, 20), 10),
			},
			want: []*assign.Assignment{
				{ReservationID: reservationID(1), State: domain.AssignmentStatePartial, Tuner: 0, PlannedStart: at(0).Add(-margin), PlannedEnd: at(40)},
				{ReservationID: reservationID(2), State: domain.AssignmentStateOK, Tuner: 0, PlannedStart: at(40), PlannedEnd: at(60).Add(margin)},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, assign.Assign(tt.reservations, grTuners(1)))
		})
	}
}

// TestAssignKeepsPrioritiesInChain は、同じチャンネルで続く予約の優先度が違うとき、前後の予約の優先度を引き継がずに、
// それぞれ自身の優先度の順番で置くことを確認する (設計書 4.5 の手順 1、#3307)。チューナーは 1 本。
func TestAssignKeepsPrioritiesInChain(t *testing.T) {
	t.Parallel()

	const (
		ok       = domain.AssignmentStateOK
		conflict = domain.AssignmentStateConflict
	)
	runAssignCases(t, []assignCase{
		{
			// 3 は 2 と時間が重ならないので、3 を予約しても 2 は 1 に負けない。
			name: "a later reservation does not raise the priority of the earlier one",
			reservations: []*assign.Reservation{
				program(1, "27", 0, 30),
				withPriority(program(2, "26", 0, 30), 5),
				withPriority(program(3, "27", 30, 30), 10),
			},
			tuners: grTuners(1),
			want: []*assign.Assignment{
				planned(1, conflict, assign.NoTuner, 0, 30, -margin, margin),
				planned(2, ok, 0, 0, 30, -margin, 0),
				planned(3, ok, 0, 30, 60, 0, margin),
			},
		},
		{
			name: "an earlier reservation does not raise the priority of the later one",
			reservations: []*assign.Reservation{
				withPriority(program(1, "27", 0, 30), 10),
				program(2, "27", 30, 30),
				withPriority(program(3, "26", 30, 30), 5),
			},
			tuners: grTuners(1),
			want: []*assign.Assignment{
				planned(1, ok, 0, 0, 30, -margin, 0),
				planned(2, conflict, assign.NoTuner, 30, 60, -margin, margin),
				planned(3, ok, 0, 30, 60, 0, margin),
			},
		},
		{
			// 録画が始まる前と同じ予約が競合になる。
			name: "the result is the same after the earlier one starts recording",
			reservations: []*assign.Reservation{
				recordingOn(withPriority(program(1, "27", 0, 30), 10), 0),
				program(2, "27", 30, 30),
				withPriority(program(3, "26", 30, 30), 5),
			},
			tuners: grTuners(1),
			want: []*assign.Assignment{
				planned(1, ok, 0, 0, 30, -margin, 0),
				planned(2, conflict, assign.NoTuner, 30, 60, -margin, margin),
				planned(3, ok, 0, 30, 60, 0, margin),
			},
		},
		{
			// 取り合う予約がなければ、優先度が違っても 1 本のチューナーを共有し、マージンも削らない。
			name: "reservations with different priorities still share a tuner",
			reservations: []*assign.Reservation{
				withPriority(program(1, "27", 0, 30), 10),
				program(2, "27", 30, 30),
			},
			tuners: grTuners(2),
			want: []*assign.Assignment{
				planned(1, ok, 0, 0, 30, -margin, margin),
				planned(2, ok, 0, 30, 60, -margin, margin),
			},
		},
	})
}

// TestAssignKeepsRecordingsOfSameChannelOnTheirTuners は、同じチャンネルで続く録画が別々のチューナーで始まっていても、
// どちらも録画しているチューナーから動かさないことを確認する (recording-first、#3307)。
func TestAssignKeepsRecordingsOfSameChannelOnTheirTuners(t *testing.T) {
	t.Parallel()

	runAssignCases(t, []assignCase{{
		name:         string(domain.InvariantRecordingFirst),
		reservations: []*assign.Reservation{recordingOn(program(1, "27", 0, 30), 0), recordingOn(program(2, "27", 30, 30), 1)},
		tuners:       grTuners(2),
		want: []*assign.Assignment{
			planned(1, domain.AssignmentStateOK, 0, 0, 30, -margin, margin),
			planned(2, domain.AssignmentStateOK, 1, 30, 60, -margin, margin),
		},
	}})
}

// genInput は、何本かの GR と BS のチューナーと、3 つのチャンネルにまたがる予約を作る。録画が始まった予約も混ぜる。
func genInput(t *rapid.T) ([]*assign.Reservation, []*assign.Tuner) {
	tunerCount := rapid.IntRange(0, 3).Draw(t, "tuners")
	tuners := make([]*assign.Tuner, 0, tunerCount)
	for i := range tunerCount {
		types := rapid.SampledFrom([][]string{{typeGR}, {typeBS}, {typeGR, typeBS}}).Draw(t, fmt.Sprintf("types%d", i))
		tuners = append(tuners, &assign.Tuner{Index: i, Types: types, Blocks: []assign.Block{}})
	}

	reservationCount := rapid.IntRange(0, 12).Draw(t, "reservations")
	reservations := make([]*assign.Reservation, 0, reservationCount)
	// recordingChannels は、録画中のチューナーと、録っているチャンネル。
	recordingChannels := map[int]string{}
	for i := range reservationCount {
		channel := rapid.SampledFrom([]string{"27", "26", "BS"}).Draw(t, fmt.Sprintf("channel%d", i))
		channelType := typeGR
		if channel == "BS" {
			channelType = typeBS
		}
		start := base().Add(time.Duration(rapid.IntRange(0, 300).Draw(t, fmt.Sprintf("start%d", i))) * time.Minute)
		r := &assign.Reservation{
			ID:          reservationID(i + 1),
			ChannelType: channelType,
			Channel:     channel,
			Service:     0,
			StartAt:     start,
			EndAt:       start.Add(time.Duration(rapid.IntRange(1, 120).Draw(t, fmt.Sprintf("minutes%d", i))) * time.Minute),
			StartMargin: time.Duration(rapid.IntRange(0, 120).Draw(t, fmt.Sprintf("startMargin%d", i))) * time.Second,
			EndMargin:   time.Duration(rapid.IntRange(0, 120).Draw(t, fmt.Sprintf("endMargin%d", i))) * time.Second,
			Priority:    rapid.IntRange(-2, 2).Draw(t, fmt.Sprintf("priority%d", i)),
			Recording:   false,
			Tuner:       0,
			PlannedEnd:  time.Time{},
		}
		// 録画が始まった予約は、受信できる、別のチャンネルの録画に使っていないチューナーで録っていることにする。
		if rapid.Bool().Draw(t, fmt.Sprintf("recording%d", i)) {
			startRecording(t, r, tuners, recordingChannels, fmt.Sprintf("tuner%d", i))
		}
		// 一部のみの予定で録り始めた予約も混ぜる (#2300)。
		if minutes := int(r.EndAt.Sub(r.StartAt) / time.Minute); r.Recording && minutes > 1 && rapid.Bool().Draw(t, fmt.Sprintf("partial%d", i)) {
			r.PlannedEnd = r.StartAt.Add(time.Duration(rapid.IntRange(1, minutes-1).Draw(t, fmt.Sprintf("plannedEnd%d", i))) * time.Minute)
		}
		reservations = append(reservations, r)
	}

	return reservations, tuners
}

// startRecording は、予約 r を、受信できる、別のチャンネルの録画に使っていないチューナーで録っていることにする。
// 同じチャンネルの録画は、1 本のチューナーを共有することも、別々のチューナーで始まっていることもある (#3307)。
func startRecording(t *rapid.T, r *assign.Reservation, tuners []*assign.Tuner, recordingChannels map[int]string, label string) {
	candidates := []int{}
	for _, tuner := range tuners {
		channel, used := recordingChannels[tuner.Index]
		if slices.Contains(tuner.Types, r.ChannelType) && (!used || channel == r.Channel) {
			candidates = append(candidates, tuner.Index)
		}
	}
	if len(candidates) == 0 {
		return
	}
	r.Recording, r.Tuner = true, rapid.SampledFrom(candidates).Draw(t, label)
	recordingChannels[r.Tuner] = r.Channel
}

func byID(assignments []*assign.Assignment) map[uuid.UUID]*assign.Assignment {
	result := map[uuid.UUID]*assign.Assignment{}
	for _, a := range assignments {
		result[a.ReservationID] = a
	}

	return result
}

// TestAssignProperties は、どんな入力でも成り立つべき性質を確認する。守る条件 (設計書 0.7) は、その名前のテストにする。
func TestAssignProperties(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// edcb は、EDCB の予約がチューナーをふさぐ入力にするかどうか。
		edcb  bool
		check func(t *rapid.T, reservations []*assign.Reservation, tuners []*assign.Tuner, got map[uuid.UUID]*assign.Assignment)
	}{
		{name: string(domain.InvariantOneChannelPerTuner), edcb: false, check: checkOneChannelPerTuner},
		{name: string(domain.InvariantRecordingFirst), edcb: false, check: checkRecordingFirst},
		{name: string(domain.InvariantOrderIndependent), edcb: false, check: checkOrderIndependent},
		{name: string(domain.InvariantOrderIndependent) + " on edcb", edcb: true, check: checkOrderIndependent},
		{name: "planned time and state are consistent", edcb: false, check: checkPlanned},
		{name: "lower priorities do not affect higher ones", edcb: false, check: checkHigherPriorityFirst},
		{name: "lower priorities do not affect higher ones on edcb", edcb: true, check: checkHigherPriorityFirst},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rapid.Check(t, func(t *rapid.T) {
				reservations, tuners := genInput(t)
				if tt.edcb {
					blockTuners(t, reservations, tuners)
				}
				got := byID(assign.Assign(reservations, tuners))
				if len(got) != len(reservations) {
					t.Fatalf("got %d assignments for %d reservations", len(got), len(reservations))
				}
				tt.check(t, reservations, tuners, got)
			})
		})
	}
}

// checkOneChannelPerTuner は、同じチューナーで別のチャンネルを録る時間が重ならないことを確認する。
func checkOneChannelPerTuner(t *rapid.T, reservations []*assign.Reservation, _ []*assign.Tuner, got map[uuid.UUID]*assign.Assignment) {
	for _, r := range reservations {
		a := got[r.ID]
		if a.State == domain.AssignmentStateConflict {
			continue
		}
		for _, other := range reservations {
			b := got[other.ID]
			if other.ID == r.ID || b.Tuner != a.Tuner || other.Channel == r.Channel {
				continue
			}
			if a.PlannedStart.Before(b.PlannedEnd) && b.PlannedStart.Before(a.PlannedEnd) {
				t.Fatalf("reservations %s and %s overlap on tuner %d: %+v %+v", r.ID, other.ID, a.Tuner, a, b)
			}
		}
	}
}

// checkRecordingFirst は、録画が始まった予約を、そのチューナーから動かさず、削りもしないことを確認する。
// 一部のみの予定で録り始めた予約は、前の予定の終わりより後ろを削ることがあるが、前の予定の終わりまでは削らない (#2300)。
func checkRecordingFirst(t *rapid.T, reservations []*assign.Reservation, _ []*assign.Tuner, got map[uuid.UUID]*assign.Assignment) {
	for _, r := range reservations {
		if !r.Recording {
			continue
		}
		a := got[r.ID]
		partial := r.PlannedEnd.After(r.StartAt) && r.PlannedEnd.Before(r.EndAt)
		switch {
		case a.Tuner != r.Tuner:
			t.Fatalf("recording reservation %s was moved: %+v", r.ID, a)
		case !partial && a.State != domain.AssignmentStateOK:
			t.Fatalf("recording reservation %s was cut: %+v", r.ID, a)
		case partial && (a.State == domain.AssignmentStateConflict || a.PlannedEnd.Before(r.PlannedEnd)):
			t.Fatalf("partially recording reservation %s was cut before its previous planned end: %+v", r.ID, a)
		}
	}
}

// checkOrderIndependent は、予約とチューナーの並びが違っても、同じ結果が出ることを確認する。
func checkOrderIndependent(t *rapid.T, reservations []*assign.Reservation, tuners []*assign.Tuner, got map[uuid.UUID]*assign.Assignment) {
	shuffledReservations := rapid.Permutation(reservations).Draw(t, "shuffledReservations")
	shuffledTuners := rapid.Permutation(tuners).Draw(t, "shuffledTuners")
	if again := byID(assign.Assign(shuffledReservations, shuffledTuners)); !assert.ObjectsAreEqual(got, again) {
		t.Fatalf("the result depends on the order of the input")
	}
}

// checkHigherPriorityFirst は、録画が始まっていない予約を足しても消しても、それより優先度の高い予約の状態、チューナー、録る本編が
// 変わらないことを確認する (設計書 4.5 の手順 2、#3307)。マージンは、優先度によらず後の録画に譲るので見ない。
func checkHigherPriorityFirst(t *rapid.T, reservations []*assign.Reservation, tuners []*assign.Tuner, got map[uuid.UUID]*assign.Assignment) {
	priority := rapid.IntRange(-2, 2).Draw(t, "minPriority")
	higher := slices.DeleteFunc(slices.Clone(reservations), func(r *assign.Reservation) bool { return r.Priority < priority && !r.Recording })
	without := byID(assign.Assign(higher, tuners))
	for _, r := range higher {
		if r.Priority < priority {
			continue
		}
		a, b := got[r.ID], without[r.ID]
		aStart, aEnd := recordedCore(r, a)
		bStart, bEnd := recordedCore(r, b)
		if a.State != b.State || a.Tuner != b.Tuner || !aStart.Equal(bStart) || !aEnd.Equal(bEnd) {
			t.Fatalf("reservation %s changes with lower priority ones: %+v, without them: %+v", r.ID, a, b)
		}
	}
}

// recordedCore は、割り当て a で録る本編の始まりと終わりを返す。
func recordedCore(r *assign.Reservation, a *assign.Assignment) (time.Time, time.Time) {
	start, end := a.PlannedStart, a.PlannedEnd
	if start.Before(r.StartAt) {
		start = r.StartAt
	}
	if end.After(r.EndAt) {
		end = r.EndAt
	}

	return start, end
}

// checkPlanned は、予定の時刻が、マージンを含めた区間に収まり、状態と合い、チューナーがそのチャンネルの種別を受信できることを確認する。
func checkPlanned(t *rapid.T, reservations []*assign.Reservation, tuners []*assign.Tuner, got map[uuid.UUID]*assign.Assignment) {
	for _, r := range reservations {
		a := got[r.ID]
		// 予定の時刻は、マージンを含めた区間からはみ出さない。
		if a.PlannedStart.Before(r.StartAt.Add(-r.StartMargin)) || a.PlannedEnd.After(r.EndAt.Add(r.EndMargin)) {
			t.Fatalf("planned time of %s exceeds its margins: %+v", r.ID, a)
		}
		// 正常なら、本編をすべて録る。
		if a.State == domain.AssignmentStateOK && (a.PlannedStart.After(r.StartAt) || a.PlannedEnd.Before(r.EndAt)) {
			t.Fatalf("reservation %s is ok but its core is cut: %+v", r.ID, a)
		}
		if a.State == domain.AssignmentStateConflict {
			continue
		}
		// 一部のみでも、本編の一部は録る。マージンだけを録る予約は、競合にする (#1718)。
		if !a.PlannedStart.Before(r.EndAt) || !a.PlannedEnd.After(r.StartAt) {
			t.Fatalf("reservation %s is %s but records none of its core: %+v", r.ID, a.State, a)
		}
		// 割り当てたチューナーは、そのチャンネルの種別を受信できる。
		tuner := tuners[slices.IndexFunc(tuners, func(tuner *assign.Tuner) bool { return tuner.Index == a.Tuner })]
		if !slices.Contains(tuner.Types, r.ChannelType) {
			t.Fatalf("reservation %s is assigned to tuner %d that cannot receive %s", r.ID, a.Tuner, r.ChannelType)
		}
	}
}

// TestAssignDoesNotCutCoresForMarginsOnly は、本編どうしが重ならない予約が 1 本のチューナーに収まるとき、
// マージンの重なりだけで本編を削らないことを確認する。
func TestAssignDoesNotCutCoresForMarginsOnly(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		count := rapid.IntRange(1, 10).Draw(t, "programs")
		reservations := make([]*assign.Reservation, 0, count)
		next := base()
		for i := range count {
			start := next.Add(time.Duration(rapid.IntRange(0, 5).Draw(t, fmt.Sprintf("gap%d", i))) * time.Minute)
			end := start.Add(time.Duration(rapid.IntRange(1, 60).Draw(t, fmt.Sprintf("minutes%d", i))) * time.Minute)
			reservations = append(reservations, &assign.Reservation{
				ID: reservationID(i + 1), ChannelType: typeGR, Channel: rapid.SampledFrom([]string{"27", "26", "25"}).Draw(t, fmt.Sprintf("channel%d", i)), Service: 0,
				StartAt: start, EndAt: end,
				StartMargin: time.Duration(rapid.IntRange(0, 300).Draw(t, fmt.Sprintf("startMargin%d", i))) * time.Second,
				EndMargin:   time.Duration(rapid.IntRange(0, 300).Draw(t, fmt.Sprintf("endMargin%d", i))) * time.Second,
				Priority:    rapid.IntRange(-2, 2).Draw(t, fmt.Sprintf("priority%d", i)),
				Recording:   false, Tuner: 0, PlannedEnd: time.Time{},
			})
			next = end
		}

		for _, a := range assign.Assign(reservations, grTuners(1)) {
			if a.State != domain.AssignmentStateOK {
				t.Fatalf("reservation %s is %s although only margins overlap", a.ReservationID, a.State)
			}
		}
	})
}
