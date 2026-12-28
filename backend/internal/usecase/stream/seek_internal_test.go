package stream

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// TestRecordingSeekBefore は、タイムシフトのバッファの起点が I フレームの間にあるとき、手前の I フレームから流し、
// 起点より前にはみ出た分を Before で返すことを確認する。kyusu は、その分も切り落とす (#1128)。
func TestRecordingSeekBefore(t *testing.T) {
	t.Parallel()

	// I フレームは 0.5005 秒 (45045 間隔) ごとに 10 個ある。
	index := make([]ts.IndexEntry, 0, 10)
	for k := range int64(10) {
		index = append(index, ts.IndexEntry{Offset: k * 1000, PTS: k * 45045})
	}
	origin := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	segments := []*segment{{startedAt: origin, endedAt: new(origin.Add(time.Minute)), index: index}}
	tests := []struct {
		name       string
		skip       time.Duration
		start      time.Duration
		wantAt     time.Duration
		wantBefore time.Duration
	}{
		{name: "起点が I フレームの上にあれば、はみ出ない", skip: 0, start: 0, wantAt: 0, wantBefore: 0},
		{name: "起点が I フレームの間にあれば、手前の I フレームからはみ出た分を返す", skip: 1200 * time.Millisecond, start: 0, wantAt: 0, wantBefore: 1200*time.Millisecond - 1001*time.Millisecond},
		{name: "起点より後の位置は、はみ出ない", skip: 1200 * time.Millisecond, start: time.Second, wantAt: 2002*time.Millisecond - 1200*time.Millisecond, wantBefore: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := &Recording{streamer: nil, timeline: nil, InProgress: true, segments: segments, skip: tt.skip}
			pos := r.Seek(tt.start)
			assert.Equal(t, tt.wantAt, pos.At)
			assert.Equal(t, tt.wantBefore, pos.Before)
		})
	}
}

// TestRecordingSeekSkipsPartialGOP は、GOP の途中から始まるチャンクを、起点の位置によらず、最初の I フレームから流すことを確認する (設計書 5.7)。
// 起点より前のチャンクを破棄した後は、起点が、残った最初のチャンクの始まりより前になる。
func TestRecordingSeekSkipsPartialGOP(t *testing.T) {
	t.Parallel()

	const firstKeyframe = 700
	index := []ts.IndexEntry{{Offset: firstKeyframe, PTS: 0}, {Offset: 1700, PTS: 45045}}
	origin := time.Date(2026, 10, 29, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		skip   time.Duration
		start  time.Duration
		wantAt time.Duration
	}{
		{name: "起点がチャンクの始まり", skip: 0, start: 0, wantAt: 0},
		{name: "起点がチャンクの始まりより前", skip: -30 * time.Second, start: 0, wantAt: 30 * time.Second},
		{name: "シークした位置もチャンクの始まりより前", skip: -30 * time.Second, start: 10 * time.Second, wantAt: 30 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			segments := []*segment{{startedAt: origin, endedAt: new(origin.Add(time.Minute)), index: index}}
			r := &Recording{streamer: nil, timeline: nil, InProgress: true, segments: segments, skip: tt.skip}
			pos := r.Seek(tt.start)
			assert.Equal(t, tt.wantAt, pos.At)
			assert.Zero(t, pos.Before)
			assert.Equal(t, int64(firstKeyframe), pos.pieces[0].from)
		})
	}
}

// TestRecordingDuration は、録画の再生の時間を、最後の I フレームの後に 1 間隔を足して求め、インデックスのないセグメントがあれば
// 求めないことを確認する。録画の変換の進み具合の見込みに使う (#1511)。
func TestRecordingDuration(t *testing.T) {
	t.Parallel()

	keyframes := func(n, from int64) []ts.IndexEntry {
		index := make([]ts.IndexEntry, 0, n)
		for k := range n {
			index = append(index, ts.IndexEntry{Offset: k * 1000, PTS: (from + k) * 45045})
		}

		return index
	}
	origin := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		segments []*segment
		want     time.Duration
		wantOK   bool
	}{
		{
			// 0.5005 秒ごとの 10 個の I フレームは、最後の I フレーム (4.5045 秒) の後に 1 間隔続く。
			name:     "one segment",
			segments: []*segment{{startedAt: origin, endedAt: new(origin.Add(time.Minute)), index: keyframes(10, 0)}},
			want:     5005 * time.Millisecond, wantOK: true,
		},
		{
			// 時間の離れた 2 つのセグメントは、途切れた区間を詰めてつなぐ。
			name: "gap between segments",
			segments: []*segment{
				{startedAt: origin, endedAt: new(origin.Add(time.Minute)), index: keyframes(10, 0)},
				{startedAt: origin.Add(10 * time.Minute), endedAt: new(origin.Add(11 * time.Minute)), continues: true, index: keyframes(10, 10000)},
			},
			want: 10010 * time.Millisecond, wantOK: true,
		},
		{
			name: "segment without the index",
			segments: []*segment{
				{startedAt: origin, endedAt: new(origin.Add(time.Minute)), index: keyframes(10, 0)},
				{startedAt: origin.Add(time.Minute), endedAt: new(origin.Add(2 * time.Minute)), continues: true, index: []ts.IndexEntry{}},
			},
			want: 0, wantOK: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			r := &Recording{streamer: nil, timeline: nil, InProgress: false, segments: tt.segments, skip: 0}
			got, ok := r.Duration()
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}
