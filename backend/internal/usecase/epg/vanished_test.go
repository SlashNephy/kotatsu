package epg_test

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"pgregory.net/rapid"

	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
)

// at は、基準の日の 0 時から h 時 m 分 s 秒の時刻を返す。24 時より後は翌日になる。
func at(h, m, s int) time.Time {
	return time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC).
		Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(s)*time.Second)
}

func span(start, end time.Time) epg.Slot {
	return epg.Slot{Start: start, End: end, Undecided: false}
}

func undecided(start time.Time) epg.Slot {
	return epg.Slot{Start: start, End: time.Time{}, Undecided: true}
}

// TestInferEnd は、終了時刻が未定の番組が上流から消えたときの終わりを確認する (設計書 3.3、#2910)。
// 消えた番組は 23:55 に始まり、消えたと分かったのは 01:16:36。
func TestInferEnd(t *testing.T) {
	t.Parallel()

	start := at(23, 55, 0)
	now := at(25, 16, 36)
	tests := []struct {
		name     string
		upstream []epg.Slot
		want     time.Time
	}{
		{
			name:     "no upstream programs end it when it vanished",
			upstream: []epg.Slot{},
			want:     now,
		},
		{
			// 2026年12月の事故の番組表。取り消された番組 (00:15〜00:35) が上流に残り、00:35 から 00:45 が空いている。
			name: "programs continuing up to now end it at the first of them",
			upstream: []epg.Slot{
				span(at(24, 15, 0), at(24, 16, 0)),
				span(at(24, 16, 0), at(24, 21, 0)),
				span(at(24, 30, 0), at(24, 35, 0)),
				span(at(24, 45, 0), at(25, 5, 0)),
				span(at(25, 5, 0), at(25, 20, 0)),
			},
			want: at(24, 45, 0),
		},
		{
			name: "it follows the chain back to just after the vanished program",
			upstream: []epg.Slot{
				span(at(24, 10, 0), at(24, 40, 0)),
				span(at(24, 40, 0), at(25, 20, 0)),
			},
			want: at(24, 10, 0),
		},
		{
			// 消えた番組より前に始まった番組は、さかのぼる先に含めない。
			name: "the chain stops before the vanished program starts",
			upstream: []epg.Slot{
				span(at(23, 0, 0), at(24, 30, 0)),
				span(at(24, 30, 0), at(25, 20, 0)),
			},
			want: at(24, 30, 0),
		},
		{
			name: "a program starting exactly now is on air",
			upstream: []epg.Slot{
				span(at(24, 45, 0), now),
				span(now, at(26, 0, 0)),
			},
			want: at(24, 45, 0),
		},
		{
			name: "an undecided program on air anchors the chain",
			upstream: []epg.Slot{
				span(at(24, 45, 0), at(25, 0, 0)),
				undecided(at(25, 0, 0)),
			},
			want: at(24, 45, 0),
		},
		{
			name: "without a program on air the earliest program started since then ends it",
			upstream: []epg.Slot{
				span(at(24, 45, 0), at(25, 5, 0)),
				span(at(24, 15, 0), at(24, 16, 0)),
			},
			want: at(24, 15, 0),
		},
		{
			name: "a program on air that started before the vanished program does not anchor the chain",
			upstream: []epg.Slot{
				span(at(23, 0, 0), at(26, 0, 0)),
				span(at(24, 45, 0), at(25, 5, 0)),
			},
			want: at(24, 45, 0),
		},
		{
			name: "a program on air since before the vanished program alone leaves the time it vanished",
			upstream: []epg.Slot{
				span(at(23, 0, 0), at(26, 0, 0)),
			},
			want: now,
		},
		{
			name: "programs starting after now are ignored",
			upstream: []epg.Slot{
				span(at(25, 30, 0), at(26, 0, 0)),
			},
			want: now,
		},
		{
			name: "a program starting with the vanished program is not after it",
			upstream: []epg.Slot{
				span(start, at(24, 30, 0)),
			},
			want: now,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, epg.InferEnd(start, tt.upstream, now))
		})
	}
}

// TestNotBroadcast は、放送の始まった番組が上流から消えたときに、放送されなかったとみなすかどうかを確認する (設計書 3.3、#2910)。
// 消えた番組の予定の開始は 00:35。
func TestNotBroadcast(t *testing.T) {
	t.Parallel()

	start := at(24, 35, 0)
	tests := []struct {
		name     string
		upstream []epg.Slot
		stored   []epg.Slot
		want     bool
	}{
		{
			name:     "nothing occupies the start",
			upstream: []epg.Slot{},
			stored:   []epg.Slot{},
			want:     false,
		},
		{
			name:     "an upstream program over the start replaces it",
			upstream: []epg.Slot{span(at(24, 30, 0), at(24, 40, 0))},
			stored:   []epg.Slot{},
			want:     true,
		},
		{
			name:     "an upstream program starting at the same time replaces it",
			upstream: []epg.Slot{span(start, at(25, 0, 0))},
			stored:   []epg.Slot{},
			want:     true,
		},
		{
			name:     "an upstream program ending at the start does not occupy it",
			upstream: []epg.Slot{span(at(24, 30, 0), start)},
			stored:   []epg.Slot{},
			want:     false,
		},
		{
			name:     "an undecided upstream program started before replaces it",
			upstream: []epg.Slot{undecided(at(23, 55, 0))},
			stored:   []epg.Slot{},
			want:     true,
		},
		{
			name:     "an undecided upstream program started later does not occupy it",
			upstream: []epg.Slot{undecided(at(24, 40, 0))},
			stored:   []epg.Slot{},
			want:     false,
		},
		{
			// 途中まで放送してから、別のイベントIDで出し直した番組。
			name:     "an upstream program starting later does not occupy it",
			upstream: []epg.Slot{span(at(24, 45, 0), at(25, 5, 0))},
			stored:   []epg.Slot{},
			want:     false,
		},
		{
			// 終わりを推し量った、終了時刻が未定だったニュース。
			name:     "a stored program over the start replaces it",
			upstream: []epg.Slot{},
			stored:   []epg.Slot{span(at(23, 55, 0), at(24, 45, 0))},
			want:     true,
		},
		{
			name:     "a stored program starting at the same time does not occupy it",
			upstream: []epg.Slot{},
			stored:   []epg.Slot{span(start, at(24, 50, 0))},
			want:     false,
		},
		{
			name:     "a stored program ending at the start does not occupy it",
			upstream: []epg.Slot{},
			stored:   []epg.Slot{span(at(23, 55, 0), start)},
			want:     false,
		},
		{
			name:     "an undecided stored program started before replaces it",
			upstream: []epg.Slot{},
			stored:   []epg.Slot{undecided(at(23, 55, 0))},
			want:     true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, epg.NotBroadcast(start, tt.upstream, tt.stored))
		})
	}
}

// drawSchedule は、隙間があってもよいが時間の重ならない、終わりの決まった番組を、開始の順に作る。
func drawSchedule(t *rapid.T) []epg.Slot {
	n := rapid.IntRange(1, 12).Draw(t, "programs")
	cursor := at(20, 0, 0)
	slots := make([]epg.Slot, 0, n)
	for range n {
		cursor = cursor.Add(time.Duration(rapid.IntRange(0, 30).Draw(t, "gap")) * time.Minute)
		end := cursor.Add(time.Duration(rapid.IntRange(1, 120).Draw(t, "minutes")) * time.Minute)
		slots = append(slots, span(cursor, end))
		cursor = end
	}

	return slots
}

// TestNotBroadcastKeepsBroadcastSchedule は、時間の重ならない番組のどれが上流から消えても、残りの番組 (上流にも DB にも) で
// 放送されなかったとみなさないことを確認する。上流は放送の終わった番組をいずれ返さなくなるので、普通に放送された番組も消える (設計書 3.3)。
func TestNotBroadcastKeepsBroadcastSchedule(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		schedule := drawSchedule(t)
		vanished := rapid.IntRange(0, len(schedule)-1).Draw(t, "vanished")
		others := slices.Delete(slices.Clone(schedule), vanished, vanished+1)
		split := rapid.IntRange(0, len(others)).Draw(t, "split")
		if epg.NotBroadcast(schedule[vanished].Start, others[:split], others[split:]) {
			t.Fatalf("program %d of %+v must be kept", vanished, schedule)
		}
	})
}

// TestInferEndStaysInBroadcast は、推し量った終わりが、消えた番組の開始より後で、消えたと分かった時刻より後にならないことを確認する。
func TestInferEndStaysInBroadcast(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		upstream := drawSchedule(t)
		start := at(20, 0, 0).Add(time.Duration(rapid.IntRange(0, 600).Draw(t, "start")) * time.Minute)
		now := start.Add(time.Duration(rapid.IntRange(1, 600).Draw(t, "elapsed")) * time.Minute)
		end := epg.InferEnd(start, upstream, now)
		if !end.After(start) || end.After(now) {
			t.Fatalf("end %v must be after %v and not after %v", end, start, now)
		}
	})
}

// TestPlanVanished は、同じ照合で上流から消えた番組どうしで、放送されなかったとみなした番組や、消えた時刻を残した番組が、
// ほかの番組の判断に使われないことを確認する (設計書 3.3、#2910)。上流は番組を返さず、今は 16:40。
func TestPlanVanished(t *testing.T) {
	t.Parallel()

	news := epg.VanishedProgram{Slot: span(at(11, 30, 0), at(12, 15, 0)), Vanished: false}
	cancelled := epg.VanishedProgram{Slot: span(at(12, 0, 0), at(12, 30, 0)), Vanished: false}
	resumed := epg.VanishedProgram{Slot: span(at(12, 15, 0), at(12, 45, 0)), Vanished: false}
	tests := []struct {
		name     string
		vanished []epg.VanishedProgram
		want     []int
	}{
		{
			// 取り消した番組は、出し直した番組と時間が重なる。出し直した番組は放送されたので残す。
			name:     "a program not broadcast does not remove a later program",
			vanished: []epg.VanishedProgram{news, cancelled, resumed},
			want:     []int{1},
		},
		{
			name:     "the order of the programs does not matter",
			vanished: []epg.VanishedProgram{resumed, cancelled, news},
			want:     []int{1},
		},
		{
			// 予約があって消さなかった、放送されなかった番組。ニュースがアーカイブへ移った後も、出し直した番組の判断に使わない。
			name:     "a vanished program kept for a reservation does not remove a later program",
			vanished: []epg.VanishedProgram{{Slot: cancelled.Slot, Vanished: true}, resumed},
			want:     []int{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.ElementsMatch(t, tt.want, epg.PlanVanished(tt.vanished, []epg.Slot{}, at(16, 40, 0)))
		})
	}
}
