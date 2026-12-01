package stream

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// framesPerSegment は、テストのセグメントのパケットの数。どのパケットも I フレームとし、インデックスに載せる。
const framesPerSegment = 4

// testSegment は、パケットを framesPerSegment 個並べたファイルを書き、そのファイルを開くセグメントを返す。
// k 番目のパケットは、first+k 番目の I フレームで、PTS は 0.5005 秒 (45045) 間隔で続く。パケットのペイロードの末尾に first+k を書いて見分ける。
// どのパケットも、長さを持たない映像の PES の始まりにするので、つなぎ目で落とすパケットも、終わりで切るパケットもない。
func testSegment(t *testing.T, first byte, startedAt time.Time, indexed bool) (*segment, []byte) {
	t.Helper()

	data := make([]byte, 0, framesPerSegment*ts.PacketSize)
	index := []ts.IndexEntry{}
	for k := range byte(framesPerSegment) {
		packet := bytes.Repeat([]byte{0xFF}, ts.PacketSize)
		packet[0], packet[1], packet[2], packet[3] = 0x47, 0x41, 0x00, 0x10
		copy(packet[4:], []byte{0, 0, 1, 0xE0, 0, 0})
		packet[ts.PacketSize-1] = first + k
		data = append(data, packet...)
		if indexed {
			index = append(index, ts.IndexEntry{Offset: int64(k) * ts.PacketSize, PTS: int64(first+k) * 45045})
		}
	}
	name := filepath.Join(t.TempDir(), "segment.ts")
	require.NoError(t, os.WriteFile(name, data, 0o600))
	seg := &segment{
		id: uuid.New(), startedAt: startedAt, endedAt: new(startedAt.Add(framesPerSegment * 1001 * time.Millisecond / 2)), index: index,
		opener: func(context.Context) (File, error) { return os.Open(name) },
	}

	return seg, data
}

// TestTimeshiftRunWriteStopsAtCut は、昇格の並びを番組の終わりで切ったら、切った位置より後のチャンクを流さず、
// 書いている途中のチャンクも開いた時点の大きさまでしか流さないことを確認する (#2390)。
func TestTimeshiftRunWriteStopsAtCut(t *testing.T) {
	t.Parallel()

	origin := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	chunkLength := framesPerSegment * 1001 * time.Millisecond / 2
	tests := []struct {
		name string
		// until は、並びの始まりから、コピーし終える時刻までの時間。0 なら切らない。
		until time.Duration
		// want は、流すパケットの、並びの始まりからの番号。
		want []int
	}{
		{name: "2 つ目のチャンクの途中で切ったら、3 つ目のチャンクを流さない", until: 5 * 1001 * time.Millisecond / 2, want: []int{0, 1, 2, 3, 4}},
		{name: "2 つ目のチャンクの始まりで切ったら、2 つ目からを流さない", until: 4 * 1001 * time.Millisecond / 2, want: []int{0, 1, 2, 3}},
		{name: "切らなければ、書いている途中のチャンクは開いた時点の大きさまで流す", until: 0, want: []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// 3 つのチャンクは、mikan が同じストリームを区切ったもの (continues)。3 つ目は書いている途中で、開いた時点では 2 パケットまで書いていた。
			first, firstData := testSegment(t, 0, origin, true)
			second, secondData := testSegment(t, framesPerSegment, origin.Add(chunkLength), true)
			third, thirdData := testSegment(t, 2*framesPerSegment, origin.Add(2*chunkLength), true)
			first.continued, second.continues, second.continued, third.continues = true, true, true, true
			third.endedAt, third.open = nil, true
			segments := []*segment{first, second, third}
			all := append(append(append([]byte{}, firstData...), secondData...), thirdData...)
			run := &TimeshiftRun{
				From: origin, To: nil,
				recording: &Recording{
					streamer: newStreamer(nil, time.Millisecond), timeline: &snapshotTimeline{segments: segments}, InProgress: false,
					segments: segments, skip: 0,
				},
				limits: map[uuid.UUID]int64{third.id: 2 * ts.PacketSize}, until: time.Time{}, lastWrite: nil,
			}
			if tt.until > 0 {
				run.until = origin.Add(tt.until)
			}

			var out bytes.Buffer
			require.NoError(t, run.Write(t.Context(), &out))
			assert.Equal(t, tt.want, tagsOf(out.Bytes()))
			// 流したパケットは元のチャンクのパケットのまま。
			assert.True(t, bytes.Equal(all[:len(tt.want)*ts.PacketSize], out.Bytes()))
		})
	}
}

// tagsOf は、流したパケットのペイロードの末尾に書いた番号を、順に返す。
func tagsOf(data []byte) []int {
	tags := []int{}
	for i := 0; i+ts.PacketSize <= len(data); i += ts.PacketSize {
		tags = append(tags, int(data[i+ts.PacketSize-1]))
	}

	return tags
}
