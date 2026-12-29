package stream

import (
	"bytes"
	"context"
	"io"
	"io/fs"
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
	// joins は、セグメントの ID ごとの、つないだファイルと位置の差 (#2398)。nil なら、つないでいない。
	joins map[uuid.UUID]fakeJoin
}

// fakeJoin は、セグメントをつないだファイルと、位置の差。
type fakeJoin struct {
	segment *segment
	shift   int64
}

var _ joinedTimeline = new(fakeTimeline)

func (t *fakeTimeline) joined(_ context.Context, segmentID uuid.UUID) (*segment, int64, bool, error) {
	join, ok := t.joins[segmentID]
	if !ok {
		return nil, 0, false, nil
	}
	// streamer が書き換えても、ほかの呼び出しに残らないよう、複製を返す。
	seg := *join.segment

	return &seg, join.shift, true, nil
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

// TestStreamerFollowingOverlap は、追っかけ再生が次のセグメントへ移るときに、引き継ぎで重なった区間だけを切り詰め、
// 途切れた間に PTS が戻ったり、半周を超えて進んだりしたときは、次のセグメントを始まりから流すことを確認する (設計書 5.4)。
func TestStreamerFollowingOverlap(t *testing.T) {
	t.Parallel()

	origin := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	// 前のセグメントは、200〜203 番目の I フレーム (PTS は約 100 秒から) で、約 2 秒で終わる。
	const lastFirst = 200
	tests := []struct {
		name string
		// first は、次のセグメントの最初の I フレームの番号。ptsShift は、次のセグメントの PTS に足す時間。
		first    byte
		ptsShift time.Duration
		// after は、前のセグメントの始まりから、次のセグメントの始まりまでの時間。
		after time.Duration
		// endedAfter は、前のセグメントの始まりから終わりまでの時間。0 なら約 2 秒。
		endedAfter time.Duration
		// open は、次のセグメントを書いている途中かどうか。
		open bool
		// want は、次のセグメントを流し始める I フレームの、セグメントの中の番号。流さなければ -1。
		want     int
		wantWait bool
	}{
		{name: "途切れた間に PTS が戻り、次のセグメントを書いている途中", first: 0, after: 10 * time.Minute, open: true, want: 0},
		{name: "途切れた間に PTS が戻り、次のセグメントを書き終えている", first: 0, after: 10 * time.Minute, open: false, want: 0},
		{name: "短く途切れた間に PTS が戻った", first: 0, after: 10 * time.Second, open: true, want: 0},
		{name: "半周を超えて途切れ、PTS の前後が逆に見える", first: 204, ptsShift: 14 * time.Hour, after: 14 * time.Hour, open: true, want: 0},
		{name: "途切れた間に PTS が 1 分に満たない幅だけ戻った", first: 140, after: 10 * time.Minute, open: true, want: 0},
		{name: "途切れても PTS が進んでいる", first: 204, ptsShift: 10 * time.Minute, after: 10 * time.Minute, open: true, want: 0},
		{name: "引き継ぎで重なり、次のセグメントを書いている途中", first: 202, after: time.Second, open: true, want: 2},
		{name: "引き継ぎで重なり、次のセグメントを書き終えている", first: 202, after: time.Second, open: false, want: 2},
		{name: "重なりより後の I フレームが、まだない", first: 200, after: time.Second, open: true, want: -1, wantWait: true},
		{name: "全体が重なったまま書き終えた", first: 200, after: time.Second, open: false, want: -1},
		{name: "引き継いだ mikan の時計が進んでいて、重ならないように見える", first: 202, after: 30 * time.Second, open: true, want: 2},
		{name: "前のセグメントを書く間に時計が戻り、重ならないように見える", first: 202, after: time.Second, endedAfter: -5 * time.Minute, open: true, want: 2},
		{name: "つなぎ直す前に時計が戻り、長く重なるように見える", first: 204, after: time.Second, endedAfter: 5 * time.Minute, open: true, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			last, _ := testSegment(t, lastFirst, origin, true)
			if tt.endedAfter != 0 {
				last.endedAt = new(origin.Add(tt.endedAfter))
			}
			next, _ := testSegment(t, tt.first, origin.Add(tt.after), true)
			for i := range next.index {
				next.index[i].PTS += int64(tt.ptsShift/time.Second) * ts.PTSClock
				// 受信は GOP の途中から始まるので、最初の I フレームは、ファイルの先頭より後ろにある。
				next.index[i].Offset += ts.PacketSize
			}
			if tt.open {
				next.open, next.endedAt = true, nil
			}
			tl := &fakeTimeline{segments: []*segment{last, next}, recording: true, joins: nil}

			pieces, wait, err := newStreamer(nil, time.Millisecond).following(t.Context(), tl, last, framesPerSegment*ts.PacketSize, true)
			require.NoError(t, err)
			assert.Equal(t, tt.wantWait, wait)
			if tt.want < 0 {
				assert.Empty(t, pieces)

				return
			}
			require.Len(t, pieces, 1)
			assert.Same(t, next, pieces[0].segment)
			assert.Equal(t, int64(tt.want+1)*ts.PacketSize, pieces[0].from)
		})
	}
}

// TestStreamerFollowingSkipsCoveredSegment は、途切れた間に PTS が戻っても、次のセグメントがその後のセグメントとすべて重なっていれば、
// 飛ばして、その後のセグメントから流すことを確認する。
func TestStreamerFollowingSkipsCoveredSegment(t *testing.T) {
	t.Parallel()

	origin := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	last, _ := testSegment(t, 200, origin, true)
	next, _ := testSegment(t, 0, origin.Add(10*time.Minute), true)
	third, _ := testSegment(t, 0, origin.Add(10*time.Minute), true)
	for _, seg := range []*segment{next, third} {
		for i := range seg.index {
			seg.index[i].Offset += ts.PacketSize
		}
	}
	tl := &fakeTimeline{segments: []*segment{last, next, third}, recording: true, joins: nil}

	pieces, wait, err := newStreamer(nil, time.Millisecond).following(t.Context(), tl, last, framesPerSegment*ts.PacketSize, true)
	require.NoError(t, err)
	assert.False(t, wait)
	require.Len(t, pieces, 1)
	assert.Same(t, third, pieces[0].segment)
	assert.Equal(t, int64(ts.PacketSize), pieces[0].from)
}

// TestTrimOverlap は、録画を開いたときに、引き継ぎで重なった区間だけを前のセグメントから切り詰め、途切れた間に PTS が戻ったときは
// 切り詰めないことを確認する (設計書 5.4)。
func TestTrimOverlap(t *testing.T) {
	t.Parallel()

	origin := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// first は、次のセグメントの最初の I フレームの番号。前のセグメントは 200〜203 番目。
		first byte
		// after は、前のセグメントの始まりから、次のセグメントの始まりまでの時間。endedAfter は、終わりまでの時間。
		after, endedAfter time.Duration
		// want は、前のセグメントを流し終えるバイトの位置。-1 なら終わりまで流す。
		want int64
	}{
		{name: "引き継ぎで重なった", first: 202, after: time.Second, endedAfter: 2 * time.Second, want: 2 * ts.PacketSize},
		{name: "前のセグメントを書く間に時計が戻った", first: 202, after: time.Second, endedAfter: -5 * time.Minute, want: 2 * ts.PacketSize},
		{name: "途切れた間に PTS が大きく戻った", first: 0, after: 10 * time.Minute, endedAfter: 2 * time.Second, want: -1},
		{name: "途切れた間に PTS が 1 分に満たない幅だけ戻った", first: 140, after: 10 * time.Minute, endedAfter: 2 * time.Second, want: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			prev, _ := testSegment(t, 200, origin, true)
			prev.endedAt = new(origin.Add(tt.endedAfter))
			next, _ := testSegment(t, tt.first, origin.Add(tt.after), true)

			tl := &fakeTimeline{segments: []*segment{prev, next}, recording: true, joins: nil}
			segments, err := tl.load(t.Context())
			require.NoError(t, err)
			pieces := trim(segments)
			require.Len(t, pieces, 2)
			assert.Equal(t, tt.want, pieces[0].to)
			assert.Zero(t, pieces[1].from)
		})
	}
}

// TestStreamerWriteSkipsDiscardedSegment は、追っかけ再生を開いたときに書き始めたばかりだったセグメントを、mikan が何も書かずに
// 消しても、流すのをやめず、その後のセグメントへ進むことを確認する。消した後は、同じ名前で次のセグメントのファイルを作るので、
// 前のセグメントを流し終えてから開くと、別のセグメントのファイルが開く。
func TestStreamerWriteSkipsDiscardedSegment(t *testing.T) {
	t.Parallel()

	origin := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// fromDiscarded は、消えるセグメントから流し始めるかどうか (録画の終わりの近くへシークしたとき)。
		fromDiscarded bool
		// removed は、消えるセグメントから流し始めるとき、開く前にファイルも消えているかどうか。
		removed bool
		// found は、消えるセグメントを、流し始めた後に following で見つけるかどうか。
		found     bool
		recording bool
	}{
		{name: "前のセグメントから流す", fromDiscarded: false, removed: false, found: false, recording: true},
		{name: "消えるセグメントから流す", fromDiscarded: true, removed: false, found: false, recording: true},
		{name: "開く前に消えたセグメントから流す", fromDiscarded: true, removed: true, found: false, recording: true},
		{name: "流し始めた後に見つけたセグメントが消える", fromDiscarded: false, removed: false, found: true, recording: true},
		{name: "前のセグメントを流す間に録画が終わった", fromDiscarded: false, removed: false, found: false, recording: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			first, firstData := testSegment(t, 0, origin, true)
			next, nextData := testSegment(t, 20, origin.Add(20*time.Second), true)
			discarded, _ := testSegment(t, 10, origin.Add(10*time.Second), false)
			discarded.open, discarded.endedAt, discarded.size, discarded.opener = true, nil, -1, next.opener
			pieces := []*piece{{segment: first, from: 0, to: -1}, {segment: discarded, from: 0, to: -1}}
			want := append(append([]byte{}, firstData...), nextData...)
			if tt.fromDiscarded {
				// 流し始めるときは、まだ消える前の空のファイルが開く。
				empty := filepath.Join(t.TempDir(), "empty.ts")
				require.NoError(t, os.WriteFile(empty, nil, 0o600))
				discarded.opener = func(context.Context) (File, error) { return os.Open(empty) }
				if tt.removed {
					require.NoError(t, os.Remove(empty))
				}
				pieces, want = pieces[1:], nextData
			}
			tl := &fakeTimeline{segments: []*segment{first, next}, recording: tt.recording, joins: nil}
			if tt.found {
				// 最初のセグメントを流し終えて並びを読み直すと、2 つ目と、その後の消えるセグメントがある。2 つ目を流す間に消える。
				second, secondData := testSegment(t, 5, origin.Add(5*time.Second), true)
				open := second.opener
				second.opener = func(ctx context.Context) (File, error) {
					tl.segments = []*segment{first, second, next}

					return open(ctx)
				}
				tl.segments = []*segment{first, second, discarded}
				pieces, want = pieces[:1], append(append(append([]byte{}, firstData...), secondData...), nextData...)
			}

			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			out := &cancelingWriter{buf: bytes.Buffer{}, want: len(want), cancel: cancel}
			err := newStreamer(nil, time.Millisecond).write(ctx, out, tl, pieces)
			if tt.recording {
				require.ErrorIs(t, err, context.Canceled)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tagsOf(want), tagsOf(out.buf.Bytes()))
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

// TestStreamerWriteContinuesAfterJoin は、録画を流している間にセグメントをつないで、元のセグメントのファイルが消えたり、
// 最初のセグメントの名前のファイルが、つないだファイルに置き換わったりしても、欠けも重なりもなく流し続けることを確認する (#2398)。
func TestStreamerWriteContinuesAfterJoin(t *testing.T) {
	t.Parallel()

	origin := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		// replaced は、最初のセグメントを開くときに、もう、つないだファイルに置き換わっているかどうか。
		replaced bool
		// pieces は、流し始めるときに分かっているセグメントの数。録画を開いた時点の並び。
		pieces int
		// removed は、流し始めた後に消えるセグメントの数 (最初のセグメントは消えずに置き換わる)。消えた後は開けない。
		removed int
		// growing は、録画を開いた時点で、最初のセグメントを書いている途中だった (大きさが分からない) かどうか。
		growing bool
		// pending は、つないだファイルを開いても、まだ置き換わる前の小さいファイルが開く回数。DB の記録を書き換えてから、
		// 後片付けのジョブがファイルを置き換えるまでの間に当たる。
		pending int
	}{
		{name: "2 つ目を開く前に消えた", replaced: true, pieces: 3, removed: 2, growing: false, pending: 0},
		{name: "最初のセグメントを流し終えた後につないだ", replaced: false, pieces: 1, removed: 0, growing: false, pending: 0},
		{name: "2 つ目を流し終えた後に消えた", replaced: false, pieces: 2, removed: 0, growing: false, pending: 0},
		{name: "書いている途中だった最初のセグメントを流し終えた後につないだ", replaced: false, pieces: 1, removed: 0, growing: true, pending: 0},
		{name: "つないだファイルに置き換わるのを待つ", replaced: false, pieces: 1, removed: 0, growing: false, pending: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			first, firstData := testSegment(t, 0, origin, true)
			second, secondData := testSegment(t, 10, origin.Add(10*time.Second), true)
			third, thirdData := testSegment(t, 20, origin.Add(20*time.Second), true)
			all := append(append(append([]byte{}, firstData...), secondData...), thirdData...)
			for _, seg := range []*segment{first, second, third} {
				seg.size = framesPerSegment * ts.PacketSize
			}
			// つないだファイルは、最初のセグメントと同じ ID で、3 つを続けたもの。
			joinedName := filepath.Join(t.TempDir(), "joined.ts")
			require.NoError(t, os.WriteFile(joinedName, all, 0o600))
			firstOpener := first.opener
			opens := 0
			joined := &segment{
				id: first.id, startedAt: origin, endedAt: third.endedAt, index: []ts.IndexEntry{}, size: int64(len(all)),
				opener: func(ctx context.Context) (File, error) {
					if opens++; opens <= tt.pending {
						return firstOpener(ctx)
					}

					return os.Open(joinedName)
				},
			}
			if tt.replaced {
				first.opener = joined.opener
			}
			if tt.growing {
				first.open, first.size = true, -1
			}
			missing := func(context.Context) (File, error) {
				return nil, &fs.PathError{Op: "open", Path: "segment.ts", Err: os.ErrNotExist}
			}
			for _, seg := range []*segment{second, third}[:tt.removed] {
				seg.opener = missing
			}
			size := int64(framesPerSegment * ts.PacketSize)
			tl := &fakeTimeline{segments: []*segment{joined}, recording: false, joins: map[uuid.UUID]fakeJoin{
				first.id: {segment: joined, shift: 0}, second.id: {segment: joined, shift: size}, third.id: {segment: joined, shift: 2 * size},
			}}
			pieces := []*piece{}
			for _, seg := range []*segment{first, second, third}[:tt.pieces] {
				pieces = append(pieces, &piece{segment: seg, from: 0, to: -1})
			}

			var out bytes.Buffer
			require.NoError(t, newStreamer(nil, time.Millisecond).write(t.Context(), &out, tl, pieces))
			assert.Equal(t, tagsOf(all), tagsOf(out.Bytes()))
			assert.GreaterOrEqual(t, opens, tt.pending, "the stream waits until the joined file replaces the first segment")
		})
	}
}
