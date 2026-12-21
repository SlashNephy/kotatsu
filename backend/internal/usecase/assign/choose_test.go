package assign_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
)

// block は、Kotatsu の外の予約 (EDCB の予約) が、base から startMinute 分後から endMinute 分後まで、チューナーをふさぐ時間帯。
func block(startMinute, endMinute int) assign.Block {
	return assign.Block{Start: base().Add(time.Duration(startMinute) * time.Minute), End: base().Add(time.Duration(endMinute) * time.Minute)}
}

// blockedTuner は、時間帯 blocks がふさがっている GR のチューナー index。
// ふさぐ時間帯はマージンを持たず、どの予約よりも優先するので、ある時間帯だけが空いたチューナーを作るのに使う。
func blockedTuner(index int, blocks ...assign.Block) *assign.Tuner {
	return &assign.Tuner{Index: index, Types: []string{typeGR}, Blocks: blocks}
}

// withoutMargins は、予約 r の開始マージンと終了マージンをなくす。
func withoutMargins(r *assign.Reservation) *assign.Reservation {
	r.StartMargin, r.EndMargin = 0, 0

	return r
}

// planned は、base から startMinute 分後から endMinute 分後までを録る割り当て。マージンの分は、startOffset と endOffset で足す。
func planned(n int, state domain.AssignmentState, tuner, startMinute, endMinute int, startOffset, endOffset time.Duration) *assign.Assignment {
	return &assign.Assignment{
		ReservationID: reservationID(n), State: state, Tuner: tuner,
		PlannedStart: base().Add(time.Duration(startMinute)*time.Minute + startOffset),
		PlannedEnd:   base().Add(time.Duration(endMinute)*time.Minute + endOffset),
	}
}

type assignCase struct {
	name         string
	reservations []*assign.Reservation
	tuners       []*assign.Tuner
	want         []*assign.Assignment
}

func runAssignCases(t *testing.T, tests []assignCase) {
	t.Helper()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, assign.Assign(tt.reservations, tt.tuners))
		})
	}
}

// TestAssignChoosesTuner は、候補のチューナーが複数あるときの選び方を確認する (設計書 4.5 の手順 3)。
// 削られる時間は、需要のすべての予約と、隣り合うすべての予約の分を合計して比較する。
func TestAssignChoosesTuner(t *testing.T) {
	t.Parallel()

	const (
		ok      = domain.AssignmentStateOK
		partial = domain.AssignmentStatePartial
	)
	// 続けて放送する 2 つの番組。マージンが重なるので、1 つの需要にまとまる。
	consecutive := func() []*assign.Reservation {
		return []*assign.Reservation{program(1, "27", 0, 30), program(2, "27", 30, 30)}
	}
	// 1 つ目の番組を 10 分、2 つ目の番組を 25 分、合わせて 35 分を削るチューナー。
	cuts35 := func() *assign.Tuner { return blockedTuner(1, block(0, 10), block(30, 55)) }
	on35 := []*assign.Assignment{planned(1, partial, 1, 10, 30, 0, 0), planned(2, partial, 1, 55, 60, 0, margin)}

	runAssignCases(t, []assignCase{
		{
			name:         "a tuner after one that cannot receive the channel type is used",
			reservations: []*assign.Reservation{program(1, "27", 0, 30)},
			tuners:       []*assign.Tuner{{Index: 0, Types: []string{typeBS}, Blocks: []assign.Block{}}, blockedTuner(1)},
			want:         []*assign.Assignment{planned(1, ok, 1, 0, 30, -margin, margin)},
		},
		{
			// チューナー 0 では、1 つ目が 10 分、2 つ目が 30 分のすべてを削られる。
			name:         "a program cut partially and one lost entirely are added up",
			reservations: consecutive(),
			tuners:       []*assign.Tuner{blockedTuner(0, block(20, 60)), cuts35()},
			want:         on35,
		},
		{
			// チューナー 0 では、1 つ目が 30 分のすべてを、2 つ目が 10 分を削られる。
			name:         "a program following one lost entirely is counted too",
			reservations: consecutive(),
			tuners:       []*assign.Tuner{blockedTuner(0, block(0, 40)), cuts35()},
			want:         on35,
		},
		{
			// チューナー 0 では 20 分と 15 分、チューナー 1 では 2 つ目だけを 25 分削られる。
			name:         "programs cut partially are added up",
			reservations: consecutive(),
			tuners:       []*assign.Tuner{blockedTuner(0, block(0, 20), block(30, 45)), blockedTuner(1, block(30, 55))},
			want:         []*assign.Assignment{planned(1, ok, 1, 0, 30, -margin, 0), planned(2, partial, 1, 55, 60, 0, margin)},
		},
		{
			// チューナー 0 では、前と後ろの両方のマージンを削られる。
			name:         "margins cut on both sides are added up",
			reservations: []*assign.Reservation{program(1, "27", 30, 30)},
			tuners:       []*assign.Tuner{blockedTuner(0, block(0, 30), block(60, 90)), blockedTuner(1, block(0, 30))},
			want:         []*assign.Assignment{planned(1, ok, 1, 30, 60, 0, margin)},
		},
		{
			// 予約より前に終わる時間帯があっても、その後ろの時間帯で削られる分を見落とさない。
			name:         "a block that ended before the program does not hide a later one",
			reservations: []*assign.Reservation{program(1, "27", 20, 40)},
			tuners:       []*assign.Tuner{blockedTuner(0, block(0, 10), block(40, 90)), blockedTuner(1)},
			want:         []*assign.Assignment{planned(1, ok, 1, 20, 60, -margin, margin)},
		},
		{
			// チューナー 0 の最初の 2 つの時間帯は重なっている。残る区間は最長でも 45 分からの 15 分なので、45 分を削られる。
			name:         "a block after overlapping ones is counted",
			reservations: []*assign.Reservation{program(1, "27", 0, 60)},
			tuners:       []*assign.Tuner{blockedTuner(0, block(0, 20), block(10, 25), block(30, 45)), blockedTuner(1, block(0, 30))},
			want:         []*assign.Assignment{planned(1, partial, 1, 30, 60, 0, margin)},
		},
	})
}

// TestAssignSharesTunerOnlyWhileOverlapping は、削られる時間が同じとき、同じチャンネルで区間の重なる予約を置いたチューナーだけを
// 優先し、それ以外では番号の小さいチューナーを選ぶことを確認する (設計書 4.5 の手順 3)。
func TestAssignSharesTunerOnlyWhileOverlapping(t *testing.T) {
	t.Parallel()

	const ok = domain.AssignmentStateOK
	runAssignCases(t, []assignCase{
		{
			// 番組 1 はチューナー 1 にいるが、番組 3 とは時間が重ならない。
			name: "the same channel at another time is not preferred",
			reservations: []*assign.Reservation{
				program(1, "27", 0, 10), withPriority(program(2, "26", 0, 30), 1), program(3, "27", 40, 30),
			},
			tuners: grTuners(2),
			want: []*assign.Assignment{
				planned(1, ok, 1, 0, 10, -margin, margin), planned(2, ok, 0, 0, 30, -margin, margin), planned(3, ok, 0, 40, 70, -margin, margin),
			},
		},
		{
			// 番組 1 を録れるのはチューナー 1 だけである。番組 2 は別のチャンネルなので、番組 1 の終了マージンと重なっても優先しない。
			name:         "another channel is not preferred",
			reservations: []*assign.Reservation{withPriority(onBS(program(1, "101", 0, 30)), 1), withoutMargins(program(2, "27", 30, 30))},
			tuners:       []*assign.Tuner{blockedTuner(0), {Index: 1, Types: []string{typeGR, typeBS}, Blocks: []assign.Block{}}},
			want:         []*assign.Assignment{planned(1, ok, 1, 0, 30, -margin, margin), planned(2, ok, 0, 30, 60, 0, 0)},
		},
		{
			// EDCB の予約が同じチューナーにあっても、録画中の同じチャンネルの予約と共有する。
			name:         "a tuner is shared even when an edcb reservation is on it",
			reservations: []*assign.Reservation{recordingOn(program(1, "27", 0, 30), 1), program(2, "27", 20, 30)},
			tuners:       []*assign.Tuner{blockedTuner(0), blockedTuner(1, block(60, 90))},
			want:         []*assign.Assignment{planned(1, ok, 1, 0, 30, -margin, margin), planned(2, ok, 1, 20, 50, -margin, margin)},
		},
	})
}

// TestAssignKeepsRecordingTuner は、録画が始まった予約を別のチューナーに移すのが、EDCB の予約がふさいで本編を削り、
// 本編を削られずに置ける別のチューナーがあるときだけであることを確認する (設計書 4.5、#1536)。
func TestAssignKeepsRecordingTuner(t *testing.T) {
	t.Parallel()

	recording := func(tuner int) []*assign.Reservation {
		return []*assign.Reservation{recordingOn(program(1, "27", 0, 60), tuner)}
	}
	cutAt30 := []*assign.Assignment{planned(1, domain.AssignmentStatePartial, 0, 0, 30, -margin, 0)}
	runAssignCases(t, []assignCase{
		{
			name:         "not to a tuner that cannot receive the channel type",
			reservations: recording(0),
			tuners:       []*assign.Tuner{blockedTuner(0, block(30, 90)), {Index: 1, Types: []string{typeBS}, Blocks: []assign.Block{}}},
			want:         cutAt30,
		},
		{
			name:         "not to a tuner that also cuts the program",
			reservations: recording(0),
			tuners:       []*assign.Tuner{blockedTuner(0, block(30, 90)), blockedTuner(1, block(45, 90))},
			want:         cutAt30,
		},
		{
			// チューナーの一覧が一時的に減っても、録画中のチューナーから動かさない。
			name:         "not when its tuner is missing from the list",
			reservations: recording(5),
			tuners:       grTuners(1),
			want:         []*assign.Assignment{planned(1, domain.AssignmentStateOK, 5, 0, 60, -margin, margin)},
		},
	})
}

// TestAssignCutsOverlaps は、重なった予約の残し方と、マージンの削り方を確認する (設計書 4.5 の手順 3 から 5)。
func TestAssignCutsOverlaps(t *testing.T) {
	t.Parallel()

	const (
		ok      = domain.AssignmentStateOK
		partial = domain.AssignmentStatePartial
	)
	runAssignCases(t, []assignCase{
		{
			name:         "the earlier part is kept when both sides are equally long",
			reservations: []*assign.Reservation{program(1, "27", 0, 60)},
			tuners:       []*assign.Tuner{blockedTuner(0, block(20, 40))},
			want:         []*assign.Assignment{planned(1, partial, 0, 0, 20, -margin, 0)},
		},
		{
			// 本編どうしの間が 10 秒しかない。優先度によらず、前の録画の終了マージンを先に削る。
			name:         "the end margin of the earlier one is trimmed first even if the later one has a higher priority",
			reservations: []*assign.Reservation{program(1, "27", 0, 30), withPriority(startingLater(program(2, "26", 30, 30), 10*time.Second), 1)},
			tuners:       grTuners(1),
			want:         []*assign.Assignment{planned(1, ok, 0, 0, 30, -margin, 0), planned(2, ok, 0, 30, 60, 0, margin)},
		},
		{
			// 番組 2 は番組 1 と同じチャンネルで、先に終わる。その次の番組 3 との重なりも確認する。
			name:         "the end margin yields to another channel after a program sharing the tuner",
			reservations: []*assign.Reservation{program(1, "27", 0, 30), program(2, "27", 10, 10), program(3, "26", 30, 30)},
			tuners:       grTuners(1),
			want: []*assign.Assignment{
				planned(1, ok, 0, 0, 30, -margin, 0), planned(2, ok, 0, 10, 20, -margin, margin), planned(3, ok, 0, 30, 60, 0, margin),
			},
		},
		{
			// 一部のみの予定で録り始めた番組 2 は、先に終わった番組 1 でなく、次に始まる番組 3 の手前まで延ばす (#2300)。
			name: "a partially recording one is extended up to the next higher priority one",
			reservations: []*assign.Reservation{
				withPriority(program(1, "27", 0, 20), 1),
				func() *assign.Reservation {
					r := recordingOn(program(2, "26", 30, 30), 0)
					r.PlannedEnd = base().Add(40 * time.Minute)

					return r
				}(),
				withPriority(program(3, "27", 50, 30), 1),
			},
			tuners: grTuners(1),
			want: []*assign.Assignment{
				planned(1, ok, 0, 0, 20, -margin, margin), planned(2, partial, 0, 30, 50, -margin, 0), planned(3, ok, 0, 50, 80, 0, margin),
			},
		},
	})
}
