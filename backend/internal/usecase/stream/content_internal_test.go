package stream

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"testing"
	"testing/iotest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errInjected は、テストで差し込むエラー。
var errInjected = errors.New("injected")

// fakeFile は、メモリーのバイト列を読む File。ReadAt と Close にエラーを差し込める。
type fakeFile struct {
	*bytes.Reader

	stat fs.FileInfo
	// readAtErr は、ReadAt が読めた分と一緒に返すエラー。nil なら bytes.Reader のとおりに返す。
	readAtErr error
	// readAtLimit は、readAtErr を返すときに、1 回の ReadAt で読む最大のバイト数。
	readAtLimit int
	closeErr    error
	closed      bool
}

var _ File = new(fakeFile)

func (f *fakeFile) ReadAt(p []byte, off int64) (int, error) {
	if f.readAtErr == nil {
		return f.Reader.ReadAt(p, off)
	}
	n, _ := f.Reader.ReadAt(p[:min(len(p), f.readAtLimit)], off)

	return n, f.readAtErr
}

func (f *fakeFile) Stat() (fs.FileInfo, error) {
	return f.stat, nil
}

func (f *fakeFile) Close() error {
	f.closed = true

	return f.closeErr
}

// fakeFileInfo は、大きさだけを返す fs.FileInfo。
type fakeFileInfo struct {
	fs.FileInfo

	size int64
}

func (i *fakeFileInfo) Size() int64 {
	return i.size
}

func newFakeFile(data []byte) *fakeFile {
	return &fakeFile{
		Reader: bytes.NewReader(data), stat: &fakeFileInfo{FileInfo: nil, size: int64(len(data))},
		readAtErr: nil, readAtLimit: 0, closeErr: nil, closed: false,
	}
}

// testContent は、ファイル、PAT と PMT のようなメモリーのバイト列、ファイルの 3 つの範囲を並べた Content と、その内容を返す。
// 1 つ目のファイルは先頭の 3 バイトを飛ばして読む。
func testContent(t *testing.T) (*Content, []byte) {
	t.Helper()

	first := bytes.Repeat([]byte("first-"), 100)
	prelude := bytes.Repeat([]byte("PSI"), 70)
	second := bytes.Repeat([]byte("second-"), 90)
	c := &Content{
		parts: []*contentPart{
			{file: newFakeFile(first), from: 3, data: nil, size: int64(len(first)) - 3},
			{file: nil, from: 0, data: prelude, size: int64(len(prelude))},
			{file: newFakeFile(second), from: 0, data: nil, size: int64(len(second))},
		},
		size:   int64(len(first)) - 3 + int64(len(prelude)) + int64(len(second)),
		offset: 0,
	}
	want := append(append(append([]byte{}, first[3:]...), prelude...), second...)

	return c, want
}

// TestContentRead は、小さいバッファで続けて読んでも、範囲の境目でバイトを落としたり重ねたりしないことを確認する (#2350)。
func TestContentRead(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		reader func(io.Reader) io.Reader
	}{
		{name: "1 バイトずつ", reader: iotest.OneByteReader},
		{name: "187 バイトずつ", reader: func(r io.Reader) io.Reader { return &chunkReader{r: r, size: 187} }},
		{name: "大きいバッファ", reader: func(r io.Reader) io.Reader { return r }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c, want := testContent(t)
			assert.Equal(t, int64(len(want)), c.Size())
			got, err := io.ReadAll(tt.reader(c))
			require.NoError(t, err)
			assert.Equal(t, want, got)
			// 読み終えた後は io.EOF を返す。
			n, err := c.Read(make([]byte, 1))
			assert.Zero(t, n)
			assert.ErrorIs(t, err, io.EOF)
		})
	}
}

// chunkReader は、1 回の Read で、size バイトまでしか読まない。
type chunkReader struct {
	r    io.Reader
	size int
}

func (r *chunkReader) Read(p []byte) (int, error) {
	return r.r.Read(p[:min(len(p), r.size)])
}

// TestContentSeek は、Seek の戻り値と、その後に読む内容が、各範囲の境目や末尾でも合うことを確認する (#2350)。
func TestContentSeek(t *testing.T) {
	t.Parallel()

	_, whole := testContent(t)
	size := int64(len(whole))
	// 1 つ目のファイルの範囲は 597 バイト、PAT と PMT の範囲は 210 バイト。
	const firstEnd, preludeEnd = 597, 597 + 210
	tests := []struct {
		name string
		// read は、シークの前に読むバイト数。
		read   int64
		offset int64
		whence int
		want   int64
	}{
		{name: "始まりから、2 つ目の範囲の始まり", read: 0, offset: firstEnd, whence: io.SeekStart, want: firstEnd},
		{name: "始まりから、1 つ目の範囲の終わりの 1 バイト手前", read: 0, offset: firstEnd - 1, whence: io.SeekStart, want: firstEnd - 1},
		{name: "今の位置から、3 つ目の範囲の始まり", read: 10, offset: preludeEnd - 10, whence: io.SeekCurrent, want: preludeEnd},
		{name: "今の位置から、戻る", read: 700, offset: -200, whence: io.SeekCurrent, want: 500},
		{name: "終わりから、最後の 1 バイト", read: 0, offset: -1, whence: io.SeekEnd, want: size - 1},
		{name: "末尾", read: 0, offset: 0, whence: io.SeekEnd, want: size},
		{name: "末尾より先", read: 0, offset: 100, whence: io.SeekEnd, want: size + 100},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c, _ := testContent(t)
			_, err := io.ReadFull(c, make([]byte, tt.read))
			require.NoError(t, err)
			got, err := c.Seek(tt.offset, tt.whence)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			rest, err := io.ReadAll(c)
			require.NoError(t, err)
			if tt.want >= size {
				assert.Empty(t, rest)

				return
			}
			assert.Equal(t, whole[tt.want:], rest)
		})
	}
}

// TestContentSeekFailureKeepsPosition は、シークに失敗しても、読む位置を変えないことを確認する (#2350)。
func TestContentSeekFailureKeepsPosition(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		offset int64
		whence int
	}{
		{name: "始まりより前", offset: -1, whence: io.SeekStart},
		{name: "今の位置から始まりより前", offset: -101, whence: io.SeekCurrent},
		{name: "終わりから始まりより前", offset: -2000, whence: io.SeekEnd},
		{name: "不正な whence", offset: 0, whence: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c, whole := testContent(t)
			_, err := io.ReadFull(c, make([]byte, 100))
			require.NoError(t, err)
			_, err = c.Seek(tt.offset, tt.whence)
			require.Error(t, err)
			rest, err := io.ReadAll(c)
			require.NoError(t, err)
			assert.Equal(t, whole[100:], rest)
		})
	}
}

// TestContentReadError は、ファイルの読み出しが一部のバイトとエラーを返したら、読めたバイト数と元のエラーを返し、
// 読めた分だけ位置を進めることを確認する (#2350)。
func TestContentReadError(t *testing.T) {
	t.Parallel()

	c, whole := testContent(t)
	file, ok := c.parts[0].file.(*fakeFile)
	require.True(t, ok)
	file.readAtErr, file.readAtLimit = errInjected, 5

	buf := make([]byte, 50)
	n, err := c.Read(buf)
	require.ErrorIs(t, err, errInjected)
	assert.Equal(t, 5, n)
	assert.Equal(t, whole[:5], buf[:n])
	// 次の読み出しは読めた分の続きから始める。
	file.readAtErr = nil
	rest, err := io.ReadAll(c)
	require.NoError(t, err)
	assert.Equal(t, whole[5:], rest)
}

// TestContentClose は、1 本のファイルを閉じられなくても、ほかのファイルを閉じ、そのエラーを返すことを確認する (#2350)。
func TestContentClose(t *testing.T) {
	t.Parallel()

	c, _ := testContent(t)
	first, ok := c.parts[0].file.(*fakeFile)
	require.True(t, ok)
	second, ok := c.parts[2].file.(*fakeFile)
	require.True(t, ok)
	first.closeErr = errInjected

	require.ErrorIs(t, c.Close(), errInjected)
	assert.True(t, first.closed)
	assert.True(t, second.closed)
}

// TestRecordingContent は、録画を終えた録画の 2 つのセグメントを、続けて 1 本として読めることと、
// 2 つ目のセグメントを開けなければ、開いた 1 つ目を閉じてエラーを返すことを確認する (#2350)。
func TestRecordingContent(t *testing.T) {
	t.Parallel()

	origin := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	newSegments := func(t *testing.T) ([]*segment, []byte) {
		t.Helper()

		first, data1 := testSegment(t, 0, origin, true)
		second, data2 := testSegment(t, framesPerSegment, origin.Add(time.Minute), true)

		return []*segment{first, second}, append(append([]byte{}, data1...), data2...)
	}

	t.Run("2 つのセグメントを続けて読む", func(t *testing.T) {
		t.Parallel()

		segments, want := newSegments(t)
		r := &Recording{streamer: newStreamer(nil, 0), timeline: nil, InProgress: false, segments: segments, skip: 0}
		c, err := r.Content(t.Context())
		require.NoError(t, err)
		t.Cleanup(func() { _ = c.Close() })
		assert.Equal(t, int64(len(want)), c.Size())
		got, err := io.ReadAll(iotest.OneByteReader(c))
		require.NoError(t, err)
		assert.Equal(t, want, got)
	})

	t.Run("2 つ目を開けなければ、1 つ目を閉じる", func(t *testing.T) {
		t.Parallel()

		segments, _ := newSegments(t)
		opened := []*fakeFile{}
		segments[0].opener = func(context.Context) (File, error) {
			file := newFakeFile(make([]byte, 0))
			opened = append(opened, file)

			return file, nil
		}
		segments[1].opener = func(context.Context) (File, error) { return nil, errInjected }
		r := &Recording{streamer: newStreamer(nil, 0), timeline: nil, InProgress: false, segments: segments, skip: 0}
		_, err := r.Content(t.Context())
		require.ErrorIs(t, err, errInjected)
		require.Len(t, opened, 1)
		assert.True(t, opened[0].closed)
	})

	t.Run("録画中の録画は開かない", func(t *testing.T) {
		t.Parallel()

		segments, _ := newSegments(t)
		r := &Recording{streamer: newStreamer(nil, 0), timeline: nil, InProgress: true, segments: segments, skip: 0}
		_, err := r.Content(t.Context())
		require.Error(t, err)
	})
}
