package ts_test

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// segmentBuffer は、Splitter が書いたセグメント。置いたか破棄したかも控える。
type segmentBuffer struct {
	bytes.Buffer

	cut     int
	closed  bool
	aborted bool
	// closeErr は、Close が返すエラー。
	closeErr error
}

func (b *segmentBuffer) Close() error {
	b.closed = true

	return b.closeErr
}

func (b *segmentBuffer) Abort() error {
	b.aborted = true

	return nil
}

var _ ts.Segment = new(segmentBuffer)

// TestSplitterCutsAtKeyframes は、Splitter が、区切りの PTS に届いた I フレームの PES の先頭でセグメントを切り、
// 各セグメントの先頭に PAT と PMT をコピーすることを確認する (#806)。
// test-hevc-main10.ts の IRAP の PTS は、129003 から 45045 (0.5 秒) ごとに並ぶ。
func TestSplitterCutsAtKeyframes(t *testing.T) {
	t.Parallel()

	input := loadTestTSFile(t, "test-hevc-main10.ts")
	keyframes, _ := analyzeWithIndex(t, input)
	require.Equal(t, []int64{129003, 174048, 219093, 264138, 309183, 354228, 399273, 444318}, ptsOf(keyframes))

	tests := []struct {
		name string
		cuts []int64
		// origin と interval は、cuts を使い切った後の区切りの起点と間隔。
		origin   int64
		interval time.Duration
		// chunk は、Splitter に一度に書く大きさ。パケットの境界をまたいで書いても切れることを確認する。
		chunk int
		// wantCuts は、セグメントを始めた区切りの添え字。
		wantCuts []int
		// wantPTS は、各セグメントの最初の I フレームの PTS。
		wantPTS []int64
	}{
		{
			name:     "every other keyframe",
			cuts:     []int64{129003, 219093, 309183, 399273},
			interval: time.Hour,
			chunk:    ts.PacketSize,
			wantCuts: []int{0, 1, 2, 3},
			wantPTS:  []int64{129003, 219093, 309183, 399273},
		},
		{
			// 区切りが I フレームの間にあれば、その後の最初の I フレームで切る。最初の区切りより前は破棄する。
			name:     "cuts between keyframes",
			cuts:     []int64{150000, 250000},
			interval: time.Hour,
			chunk:    1000,
			wantCuts: []int{0, 1},
			wantPTS:  []int64{174048, 264138},
		},
		{
			// 1 つの I フレームで 2 つの区切りを越えたら、越えた区切りのセグメントは作らない。
			name:     "skipped cut",
			cuts:     []int64{129003, 150000, 160000, 309183},
			interval: time.Hour,
			chunk:    4096,
			wantCuts: []int{0, 2, 3},
			wantPTS:  []int64{129003, 174048, 309183},
		},
		{
			// 区切りを使い切った後は、origin から interval ごとの区切りに届いた最初の I フレームで切る。
			name:     "interval after cuts",
			cuts:     []int64{174048},
			origin:   174048,
			interval: 900 * time.Millisecond,
			chunk:    ts.PacketSize,
			wantCuts: []int{0, 1, 2, 3},
			wantPTS:  []int64{174048, 264138, 354228, 444318},
		},
		{
			// 区切りは、セグメントを始めた I フレームからでなく、origin から数える (#2400)。
			// 始めた I フレームから数えると、2 つ目は 174048 + 90000 以上の 264138 になる。
			name:     "interval from the origin",
			cuts:     []int64{174048},
			origin:   129003,
			interval: time.Second,
			chunk:    ts.PacketSize,
			wantCuts: []int{0, 1, 2, 3},
			wantPTS:  []int64{174048, 219093, 309183, 399273},
		},
		{
			// 1 つの I フレームで、使い切った後の区切りを 2 つ以上越えたら、届いた区切りの番号で始める。
			name:     "skipped intervals after cuts",
			cuts:     []int64{129003},
			origin:   129003,
			interval: 200 * time.Millisecond,
			chunk:    ts.PacketSize,
			wantCuts: []int{0, 2, 5, 7, 10, 12, 15, 17},
			wantPTS:  []int64{129003, 174048, 219093, 264138, 309183, 354228, 399273, 444318},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			segments := []*segmentBuffer{}
			splitter, err := ts.NewSplitter(tt.cuts, tt.origin, tt.interval, func(i int) (ts.Segment, error) {
				segment := &segmentBuffer{Buffer: bytes.Buffer{}, cut: i, closed: false, aborted: false, closeErr: nil}
				segments = append(segments, segment)

				return segment, nil
			})
			require.NoError(t, err)
			for rest := input; len(rest) > 0; {
				n := min(tt.chunk, len(rest))
				_, err := splitter.Write(rest[:n])
				require.NoError(t, err)
				rest = rest[n:]
			}
			require.NoError(t, splitter.Close())

			cuts, firstPTS := make([]int, 0, len(segments)), make([]int64, 0, len(segments))
			// written は、セグメントの先頭にコピーした PAT と PMT を除いて、書いた大きさ。
			written := 0
			for _, segment := range segments {
				assert.True(t, segment.closed)
				cuts = append(cuts, segment.cut)
				data := segment.Bytes()
				entries, stats := analyzeWithIndex(t, data)
				require.NotEmpty(t, entries)
				require.NotEmpty(t, stats.Programs, "each segment starts with PAT and PMT")
				firstPTS = append(firstPTS, entries[0].PTS)
				assert.Equal(t, int64(2*ts.PacketSize), entries[0].Offset, "the keyframe follows PAT and PMT")
				written += len(data) - 2*ts.PacketSize
			}
			assert.Equal(t, tt.wantCuts, cuts)
			assert.Equal(t, tt.wantPTS, firstPTS)
			// 最初のセグメントの I フレームから後は、1 パケットも欠けない。
			first := keyframes[0]
			for _, k := range keyframes {
				if k.PTS == tt.wantPTS[0] {
					first = k
				}
			}
			assert.Equal(t, len(input)-int(first.Offset), written)
		})
	}
}

// TestSplitterReportsCreateFailure は、セグメントを開けなかったら、それまでに読んだバイト数とエラーを返し、
// 以後も同じエラーを返すことを確認する。
func TestSplitterReportsCreateFailure(t *testing.T) {
	t.Parallel()

	input := loadTestTSFile(t, "test-hevc-main10.ts")
	errFull := errors.New("disk full")
	splitter, err := ts.NewSplitter([]int64{129003, 219093}, 0, time.Hour, func(i int) (ts.Segment, error) {
		if i == 1 {
			return nil, errFull
		}

		return &segmentBuffer{Buffer: bytes.Buffer{}, cut: i, closed: false, aborted: false, closeErr: nil}, nil
	})
	require.NoError(t, err)

	n, err := splitter.Write(input)
	require.ErrorIs(t, err, errFull)
	assert.Positive(t, n)
	assert.Less(t, n, len(input), "the bytes after the failed packet are not consumed")
	assert.Zero(t, n%ts.PacketSize)
	_, err = splitter.Write(input)
	require.ErrorIs(t, err, errFull)
	require.ErrorIs(t, splitter.Close(), errFull)
}

// TestSplitterAbortDiscardsTheCurrentSegment は、Abort が、書きかけのセグメントを置かずに破棄し、
// 書き終えたセグメントには触らないことを確認する (#1094)。以後の Write と Close は ErrAborted を返す。
func TestSplitterAbortDiscardsTheCurrentSegment(t *testing.T) {
	t.Parallel()

	input := loadTestTSFile(t, "test-hevc-main10.ts")
	segments := []*segmentBuffer{}
	splitter, err := ts.NewSplitter([]int64{129003, 219093}, 0, time.Hour, func(i int) (ts.Segment, error) {
		segment := &segmentBuffer{Buffer: bytes.Buffer{}, cut: i, closed: false, aborted: false, closeErr: nil}
		segments = append(segments, segment)

		return segment, nil
	})
	require.NoError(t, err)
	_, err = splitter.Write(input)
	require.NoError(t, err)

	require.NoError(t, splitter.Abort())
	require.Len(t, segments, 2)
	assert.True(t, segments[0].closed)
	assert.False(t, segments[0].aborted)
	assert.False(t, segments[1].closed, "the partial segment is not put")
	assert.True(t, segments[1].aborted)
	_, err = splitter.Write(input)
	require.ErrorIs(t, err, ts.ErrAborted)
	require.ErrorIs(t, splitter.Close(), ts.ErrAborted)
	require.NoError(t, splitter.Abort(), "aborting twice does nothing")
}

// TestSplitterAbortDiscardsTheSegmentThatFailedToClose は、セグメントを置くのに失敗したときも、
// Abort がそのセグメントを破棄することを確認する。置けなかった一時ファイルを残さないため。
func TestSplitterAbortDiscardsTheSegmentThatFailedToClose(t *testing.T) {
	t.Parallel()

	input := loadTestTSFile(t, "test-hevc-main10.ts")
	errRename := errors.New("rename failed")
	segments := []*segmentBuffer{}
	splitter, err := ts.NewSplitter([]int64{129003, 219093}, 0, time.Hour, func(i int) (ts.Segment, error) {
		segment := &segmentBuffer{Buffer: bytes.Buffer{}, cut: i, closed: false, aborted: false, closeErr: errRename}
		segments = append(segments, segment)

		return segment, nil
	})
	require.NoError(t, err)

	_, err = splitter.Write(input)
	require.ErrorIs(t, err, errRename)
	require.NoError(t, splitter.Abort())
	require.Len(t, segments, 1, "no segment is started after the failure")
	assert.True(t, segments[0].aborted)
}

// TestNewSplitterRejectsShortInterval は、使い切った後の区切りの間隔が PTS の 1 ティックに満たなければ、Splitter を作らないことを確認する。
// 区切りが進まず、I フレームを受け取るたびに止まらなくなるからである。
func TestNewSplitterRejectsShortInterval(t *testing.T) {
	t.Parallel()

	for _, interval := range []time.Duration{0, -time.Second, time.Microsecond} {
		_, err := ts.NewSplitter([]int64{0}, 0, interval, func(int) (ts.Segment, error) { return new(segmentBuffer), nil })
		assert.Error(t, err, interval)
	}
}
