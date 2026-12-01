package stream

import (
	"bytes"
	"context"
	"io"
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

// fakeTimeline は、決まったセグメントの並びを返す timeline。セグメントはどれも書き終えたものとする。
type fakeTimeline struct {
	segments []*segment
	// recording は、セグメントがまだ増えるか (録画中か) どうか。
	recording bool
}

var _ timeline = new(fakeTimeline)

func (t *fakeTimeline) load(context.Context) ([]*segment, error) {
	return t.segments, nil
}

func (t *fakeTimeline) inProgress(context.Context) (bool, error) {
	return t.recording, nil
}

func (t *fakeTimeline) segmentClosed(context.Context, uuid.UUID) (bool, error) {
	return true, nil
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

// TestStreamerWriteFollowsUnindexedSegment は、追っかけ再生で、書き終えたインデックスのないセグメントを始まりから流し、
// その後のセグメントも流し続けることを確認する (#2399)。
func TestStreamerWriteFollowsUnindexedSegment(t *testing.T) {
	t.Parallel()

	origin := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		recording bool
		// secondOpen は、2 つ目のセグメントを書いている途中かどうか。
		secondOpen bool
		// waits は、2 つ目のセグメントのインデックスができるのを待ち、1 つ目だけを流すかどうか。
		waits bool
	}{
		{name: "録画中", recording: true, secondOpen: false, waits: false},
		{name: "録画を終えた後", recording: false, secondOpen: false, waits: false},
		{name: "録画中に書いている途中なら、インデックスができるのを待つ", recording: true, secondOpen: true, waits: true},
		{name: "録画を終えた後は、閉じていなくても始まりから流す", recording: false, secondOpen: true, waits: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// 再接続で分かれた 3 つのセグメントのうち、2 つ目はインデックスを作れなかった。時間は重ならない。
			first, firstData := testSegment(t, 0, origin, true)
			second, secondData := testSegment(t, 10, origin.Add(10*time.Second), false)
			third, thirdData := testSegment(t, 20, origin.Add(20*time.Second), true)
			second.open = tt.secondOpen
			want := append(append(append([]byte{}, firstData...), secondData...), thirdData...)
			timeout := 5 * time.Second
			if tt.waits {
				want, timeout = firstData, 200*time.Millisecond
			}
			tl := &fakeTimeline{segments: []*segment{first, second, third}, recording: tt.recording}

			// 録画中は流し終えても次のセグメントを待ち続けるので、全部を流したら止める。
			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()
			out := &cancelingWriter{want: len(want) + 1, cancel: cancel}
			if !tt.waits {
				out.want = len(want)
			}
			err := newStreamer(nil, time.Millisecond).write(ctx, out, tl, []*piece{{segment: first, from: 0, to: -1}})
			switch {
			case tt.waits:
				require.ErrorIs(t, err, context.DeadlineExceeded)
			case tt.recording:
				require.ErrorIs(t, err, context.Canceled)
			default:
				require.NoError(t, err)
			}
			assert.Equal(t, tagsOf(want), tagsOf(out.buf.Bytes()))
			assert.True(t, bytes.Equal(want, out.buf.Bytes()))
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

// cancelingWriter は、want バイトを受け取ったら cancel を呼ぶ。
type cancelingWriter struct {
	buf    bytes.Buffer
	want   int
	cancel context.CancelFunc
}

var _ io.Writer = new(cancelingWriter)

func (w *cancelingWriter) Write(p []byte) (int, error) {
	n, err := w.buf.Write(p)
	if w.buf.Len() >= w.want {
		w.cancel()
	}

	return n, err
}
