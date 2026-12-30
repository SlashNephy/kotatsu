package stream

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// TestCutAt は、昇格した録画の終わり (#1057) を、終わりの時刻か、その後の最初の I フレームの手前で切ることを確認する。
func TestCutAt(t *testing.T) {
	t.Parallel()

	// I フレームは 0.5005 秒 (45045 間隔) ごとにある。2 つ目のチャンクは、1 つ目の続き (continues) で、PTS も続く。
	indexOf := func(first, n int64) []ts.IndexEntry {
		index := make([]ts.IndexEntry, 0, n)
		for k := range n {
			index = append(index, ts.IndexEntry{Offset: k * 1000, PTS: (first + k) * 45045})
		}

		return index
	}
	origin := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		length time.Duration
		// want は、切った後の範囲ごとの [from, to]。
		want [][2]int64
	}{
		{name: "I フレームの上で切る", length: 1001 * time.Millisecond, want: [][2]int64{{0, 2000}}},
		{name: "I フレームの間なら、その後の I フレームの手前で切る", length: 1200 * time.Millisecond, want: [][2]int64{{0, 3000}}},
		{name: "次のチャンクの始まりの I フレームで切るなら、次のチャンクを流さない", length: 4 * 1001 * time.Millisecond / 2, want: [][2]int64{{0, -1}}},
		{name: "次のチャンクの途中で切る", length: 5 * 1001 * time.Millisecond / 2, want: [][2]int64{{0, -1}, {0, 1000}}},
		{name: "並びの終わりより長ければ、切らない", length: time.Hour, want: [][2]int64{{0, -1}, {0, -1}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			first := &segment{startedAt: origin, endedAt: new(origin.Add(2 * time.Second)), continued: true, index: indexOf(0, 4)}
			second := &segment{startedAt: origin.Add(2 * time.Second), continues: true, index: indexOf(4, 4)}
			pieces := cutAt([]*piece{{segment: first, from: 0, to: -1}, {segment: second, from: 0, to: -1}}, tt.length)
			got := make([][2]int64, 0, len(pieces))
			for _, p := range pieces {
				got = append(got, [2]int64{p.from, p.to})
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestPositionAcrossKeptGaps は、破棄したチャンクの記録から求める位置に、再生の時間に残していた短い途切れだけを含めることを確認する (#3417)。
func TestPositionAcrossKeptGaps(t *testing.T) {
	t.Parallel()

	origin := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	at := func(second int) time.Time { return origin.Add(time.Duration(second) * time.Second) }
	pruned := func(from, to int, before, after bool) sqlc.ListPrunedTimeshiftChunksRow {
		return sqlc.ListPrunedTimeshiftChunksRow{StartedAt: at(from), EndedAt: at(to), GapBeforeKept: before, GapAfterKept: after}
	}
	// remaining は、from 秒から to 秒まで、1 秒ごとに I フレームのある、残っているチャンク。
	remaining := func(from, to int) *segment {
		index := make([]ts.IndexEntry, 0, to-from)
		for second := from; second < to; second++ {
			index = append(index, ts.IndexEntry{Offset: int64(second-from) * 1000, PTS: int64(second) * ts.PTSClock})
		}

		return &segment{startedAt: at(from), endedAt: new(at(to)), index: index}
	}
	tests := []struct {
		name     string
		segments []*segment
		pruned   []sqlc.ListPrunedTimeshiftChunksRow
		want     time.Duration
	}{
		{
			name:     "残していた途切れは、前後のどちらの記録にあっても含める",
			segments: []*segment{remaining(129, 189)},
			pruned:   []sqlc.ListPrunedTimeshiftChunksRow{pruned(0, 60, false, false), pruned(63, 126, true, true)}, want: 129 * time.Second,
		},
		{
			name:     "残していたと記録した途切れでも、残す上限より長ければ、間に記録のないチャンクがあったので含めない",
			segments: []*segment{remaining(1200, 1260)},
			pruned:   []sqlc.ListPrunedTimeshiftChunksRow{pruned(0, 60, false, true), pruned(600, 660, false, true)}, want: 120 * time.Second,
		},
		{
			name:     "残っている 2 つのチャンクの間に破棄したチャンクがあれば、その記録で決める",
			segments: []*segment{remaining(0, 60), remaining(64, 124), remaining(184, 244)},
			pruned:   []sqlc.ListPrunedTimeshiftChunksRow{pruned(61, 63, false, false), pruned(124, 184, false, false)}, want: 182 * time.Second,
		},
		{
			name:     "残っている 2 つのチャンクが隣り合えば、インデックスで決める",
			segments: []*segment{remaining(0, 60), remaining(64, 124), remaining(184, 244)},
			pruned:   []sqlc.ListPrunedTimeshiftChunksRow{pruned(124, 184, false, false)}, want: 184 * time.Second,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			segments, chunks := skipIsolated(tt.segments, tt.pruned)
			assert.Equal(t, tt.want, positionAfterPruned(chunks, origin, segments[0].startedAt))
		})
	}
}
