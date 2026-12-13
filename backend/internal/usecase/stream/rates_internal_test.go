package stream

import (
	"bytes"
	"io"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

func TestLiveRates(t *testing.T) {
	t.Parallel()

	programs := []*ts.Program{{Number: 1024, PMTPID: 0x1F0, PCRPID: 0x100, Version: 0, Streams: []*ts.Stream{
		{PID: 0x100, StreamType: 0x02, Kind: ts.StreamKindVideo, ComponentTag: nil},
		{PID: 0x110, StreamType: 0x0F, Kind: ts.StreamKindAudio, ComponentTag: nil},
		{PID: 0x130, StreamType: 0x06, Kind: ts.StreamKindOther, ComponentTag: nil},
	}}}
	stats := func(video, audio, other, psi, unknown, drops int64) *ts.Stats {
		return &ts.Stats{
			Packets:  video + audio + other + psi + unknown,
			Programs: programs,
			PIDs: []*ts.PIDStats{
				{PID: 0x0000, Packets: psi, Drops: 0, Errors: 0, Scrambled: 0},
				{PID: 0x0100, Packets: video, Drops: drops, Errors: 1, Scrambled: 0},
				{PID: 0x0110, Packets: audio, Drops: 0, Errors: 0, Scrambled: 0},
				{PID: 0x0130, Packets: other, Drops: 0, Errors: 0, Scrambled: 2},
				{PID: 0x0901, Packets: unknown, Drops: 0, Errors: 0, Scrambled: 0},
			},
		}
	}

	tests := []struct {
		name     string
		previous *ts.Stats
		current  *ts.Stats
		elapsed  time.Duration
		want     *LiveRates
	}{
		{
			name:     "the bytes of each kind over the interval",
			previous: stats(0, 0, 0, 0, 0, 0),
			current:  stats(10000, 1000, 100, 10, 1, 3),
			elapsed:  time.Second,
			want: &LiveRates{
				BPS:       KindBytes{Video: 15_040_000, Audio: 1_504_000, Other: 150_400, PSI: 15_040, Unknown: 1_504},
				TotalBPS:  16_710_944,
				Drops:     3,
				Errors:    1,
				Scrambled: 2,
			},
		},
		{
			name:     "half a second doubles the rate",
			previous: stats(10000, 0, 0, 0, 0, 0),
			current:  stats(15000, 0, 0, 0, 0, 0),
			elapsed:  500 * time.Millisecond,
			want: &LiveRates{
				BPS:       KindBytes{Video: 15_040_000, Audio: 0, Other: 0, PSI: 0, Unknown: 0},
				TotalBPS:  15_040_000,
				Drops:     0,
				Errors:    1,
				Scrambled: 2,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			previous, current := snapshotOf(tt.previous), snapshotOf(tt.current)
			current.Elapsed = tt.elapsed
			got, ok := RatesBetween(previous, current)
			require.True(t, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestRatesMeter は、書き込まれた TS を、種類ごとのバイト数と放送の時計にまとめることを確認する (#812、#1515)。
func TestRatesMeter(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile("../../../testdata/ts/test.ts")
	require.NoError(t, err)
	meter := NewRatesMeter(3273601024, clock.Real{})
	before := meter.Snapshot()
	assert.Nil(t, before.Clock)
	_, err = io.Copy(meter, bytes.NewReader(data))
	require.NoError(t, err)
	after := meter.Snapshot()

	assert.Equal(t, int64(len(data)/ts.PacketSize*ts.PacketSize), after.TotalBytes)
	assert.Positive(t, after.Bytes.Video)
	assert.Positive(t, after.Bytes.Audio)
	require.NotNil(t, after.Clock)
	assert.Positive(t, after.Clock.PCR)
	assert.False(t, after.ServerTime.Before(after.Clock.ReceivedAt))
	rates, ok := RatesBetween(before, after)
	require.True(t, ok)
	assert.Positive(t, rates.BPS.Video)
}

func TestServiceIDOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		id   int64
		want uint16
	}{
		{name: "地上波", id: 3273601024, want: 1024},
		{name: "BS", id: 400101, want: 101},
		{name: "負の値", id: -1, want: 0},
		{name: "16 ビットに収まらない値", id: 70000, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, serviceIDOf(tt.id))
		})
	}
}

// TestRatesBetweenRejectsUnrelatedSnapshots は、別の数え始めの合計や、時間をさかのぼる合計からは、差を出さないことを確認する (#2665)。
func TestRatesBetweenRejectsUnrelatedSnapshots(t *testing.T) {
	t.Parallel()

	started := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	snapshot := func(startedAt time.Time, elapsed time.Duration) *RatesSnapshot {
		return &RatesSnapshot{StartedAt: startedAt, Elapsed: elapsed, TotalBytes: int64(elapsed / time.Millisecond)}
	}
	tests := []struct {
		name     string
		previous *RatesSnapshot
		current  *RatesSnapshot
		wantOK   bool
	}{
		{name: "同じ数え始めの、後の合計", previous: snapshot(started, time.Second), current: snapshot(started, 2*time.Second), wantOK: true},
		{name: "同じ時点の合計", previous: snapshot(started, time.Second), current: snapshot(started, time.Second), wantOK: true},
		{name: "別の数え始めの合計", previous: snapshot(started, time.Second), current: snapshot(started.Add(time.Minute), 2*time.Second), wantOK: false},
		{name: "前の時点の合計", previous: snapshot(started, 2*time.Second), current: snapshot(started, time.Second), wantOK: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, ok := RatesBetween(tt.previous, tt.current)
			assert.Equal(t, tt.wantOK, ok)
		})
	}
}
