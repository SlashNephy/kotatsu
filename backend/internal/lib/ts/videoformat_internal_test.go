package ts

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// gopPictures は、テストの MPEG-2 の GOP のピクチャの数。
	gopPictures = 15
	// intraPictureSize と interPictureSize は、テストの MPEG-2 の I ピクチャとそれ以外のピクチャの大きさ。
	// 29.97 fps なら、およそ 20 Mbps になる。
	intraPictureSize = 260_000
	interPictureSize = 70_000
)

// mpeg2SequenceHeader は、1440x1080、29.97 fps の sequence_header を返す。
func mpeg2SequenceHeader() []byte {
	return []byte{0, 0, 1, sequenceHeaderCode, 0x5A, 0x04, 0x38, 0x34, 0xFF, 0xFF, 0xE0, 0x18}
}

// mpeg2Header は、mpeg2SequenceHeader に、インターレースの sequence_extension を続けたものを返す。
func mpeg2Header() []byte {
	return append(mpeg2SequenceHeader(), 0, 0, 1, 0xB5, 0x14, 0x42, 0, 1, 0, 0)
}

// mpeg2Format は、mpeg2Header の映像の形式を返す。
func mpeg2Format() *VideoFormat {
	return &VideoFormat{Codec: "mpeg2", Width: 1440, Height: 1080, Interlaced: true, FrameRate: 30000.0 / 1001}
}

// h264Format は、testdata の test-h264-1080i.ts の映像の形式を返す。
func h264Format() *VideoFormat {
	return &VideoFormat{Codec: "h264", Width: 1440, Height: 1080, Interlaced: true, FrameRate: 30000.0 / 1001}
}

// hevcFormat は、testdata の test-hevc.ts と test-hevc-main10.ts の映像の形式を返す。
func hevcFormat() *VideoFormat {
	return &VideoFormat{Codec: "hevc", Width: 320, Height: 180, Interlaced: false, FrameRate: 0}
}

// mpeg2Picture は、1 ピクチャ分のエレメンタリーストリームを作る。スライスは 68 個にする。
func mpeg2Picture(pictureType byte, size int) []byte {
	const sliceCount = 68
	es := append(make([]byte, 0, size+sliceCount*4), 0, 0, 1, pictureStartCode, 0, pictureType<<3, 0xFF, 0xF8)
	for i := range sliceCount {
		es = append(es, 0, 0, 1, byte(i+1))
		es = append(es, bytes.Repeat([]byte{0x5A}, size/sliceCount-4)...)
	}

	return es
}

// mpeg2Pictures は、GOP の first 番目のピクチャから、count 個のピクチャを作る。GOP の先頭には、header を付ける。
func mpeg2Pictures(first, count int, header []byte) [][]byte {
	pictures := make([][]byte, 0, count)
	for i := first; i < first+count; i++ {
		if i%gopPictures == 0 {
			pictures = append(pictures, slices.Concat(header, mpeg2Picture(pictureTypeI, intraPictureSize)))
		} else {
			pictures = append(pictures, mpeg2Picture(2, interPictureSize))
		}
	}

	return pictures
}

// videoStream は、PES ごとのエレメンタリーストリーム pictures を持つ TS を作る。
func videoStream(streamType byte, pictures [][]byte) []byte {
	m := &fuzzMux{out: bytes.Buffer{}, cc: map[uint16]byte{}}
	m.section(patPID, tableIDPAT, 1, 0, []byte{0, fuzzServiceID, 0xE0 | fuzzPMTPID>>8, fuzzPMTPID & 0xFF})
	m.section(fuzzPMTPID, tableIDPMT, fuzzServiceID, 0, []byte{
		0xE0 | fuzzVideoPID>>8, fuzzVideoPID & 0xFF, 0xF0, 0,
		streamType, 0xE0 | fuzzVideoPID>>8, fuzzVideoPID & 0xFF, 0xF0, 0,
	})
	for i, es := range pictures {
		m.pes(fuzzVideoPID, 0xE0, int64(i+1)*3003, es)
	}

	return m.out.Bytes()
}

// readVideoFormat は、stream を解析して、読んだ映像の形式を返す。
func readVideoFormat(t *testing.T, stream []byte) *VideoFormat {
	t.Helper()

	analyzer := NewAnalyzer(nil)
	_, err := analyzer.Write(stream)
	require.NoError(t, err)

	return analyzer.Stats().Video
}

// testVideoES は、testdata の TS の映像のエレメンタリーストリームを返す。
func testVideoES(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "ts", name))
	require.NoError(t, err)
	analyzer := NewAnalyzer(nil)
	_, err = analyzer.Write(data)
	require.NoError(t, err)
	require.NotNil(t, analyzer.video)
	es := []byte{}
	for packet := range slices.Chunk(data, PacketSize) {
		pkt := parsePacket(packet)
		if pkt.pid != analyzer.video.pid {
			continue
		}
		payload := pkt.payload
		if pkt.payloadUnitStart {
			var ok bool
			payload, _, ok = parsePESHeader(payload)
			require.True(t, ok)
		}
		es = append(es, payload...)
	}

	return es
}

// TestVideoFormatFromMiddleOfGOP は、GOP のどのピクチャから始まる TS でも、次のシーケンスヘッダーから映像の形式を読むことを確認する。
func TestVideoFormatFromMiddleOfGOP(t *testing.T) {
	t.Parallel()

	for first := range gopPictures {
		t.Run(strconv.Itoa(first), func(t *testing.T) {
			t.Parallel()

			stream := videoStream(streamTypeMPEG2Video, mpeg2Pictures(first, gopPictures, mpeg2Header()))
			assert.Equal(t, mpeg2Format(), readVideoFormat(t, stream))
		})
	}
}

// TestVideoFormatAfterLeadingVideo は、シーケンスヘッダーか SPS の前に長い映像があっても、映像の形式を読むことを確認する。
func TestVideoFormatAfterLeadingVideo(t *testing.T) {
	t.Parallel()

	const pictureSize = 50 << 10
	filler := bytes.Repeat([]byte{0x5A}, pictureSize)
	mpeg2ES := slices.Concat(mpeg2Header(), mpeg2Picture(pictureTypeI, pictureSize))
	// H.264 の SPS の後ろに NAL ユニットを続けたもの。SPS は途中で切れていて読めない。
	brokenH264 := append([]byte{0, 0, 1, 0x67, 0x64, 0, 0, 1, 0x41, 0x9A}, filler...)
	tests := []struct {
		name       string
		streamType byte
		// leading は、es の前に count 回繰り返す PES。
		leading []byte
		count   int
		es      []byte
		want    *VideoFormat
	}{
		{
			name: "MPEG-2 without any start code", streamType: streamTypeMPEG2Video,
			leading: filler, count: 40, es: mpeg2ES, want: mpeg2Format(),
		},
		{
			name: "MPEG-2 after a sequence header without its extension", streamType: streamTypeMPEG2Video,
			leading: slices.Concat(mpeg2SequenceHeader(), mpeg2Picture(pictureTypeI, pictureSize)), count: 40, es: mpeg2ES, want: mpeg2Format(),
		},
		{
			name: "MPEG-2 after a sequence header without any start code", streamType: streamTypeMPEG2Video,
			leading: slices.Concat(mpeg2SequenceHeader(), filler, filler), count: 20, es: mpeg2ES, want: mpeg2Format(),
		},
		{
			name: "H.264", streamType: streamTypeH264,
			leading: append([]byte{0, 0, 0, 1, 0x41, 0x9A}, filler...), count: 40, es: testVideoES(t, "test-h264-1080i.ts"), want: h264Format(),
		},
		{
			name: "H.264 after broken SPSs", streamType: streamTypeH264,
			leading: brokenH264, count: 40, es: testVideoES(t, "test-h264-1080i.ts"), want: h264Format(),
		},
		{
			// 0x02 0x01 は、IRAP でないピクチャ (TRAIL_R) の NAL ユニットのヘッダー。
			name: "HEVC just below 512 KiB", streamType: streamTypeHEVC,
			leading: append([]byte{0, 0, 0, 1, 0x02, 0x01}, filler...), count: 10, es: testVideoES(t, "test-hevc-main10.ts"), want: hevcFormat(),
		},
		{
			name: "HEVC beyond 512 KiB", streamType: streamTypeHEVC,
			leading: append([]byte{0, 0, 0, 1, 0x02, 0x01}, filler...), count: 11, es: testVideoES(t, "test-hevc-main10.ts"), want: hevcFormat(),
		},
		{
			name: "HEVC 2 MB", streamType: streamTypeHEVC,
			leading: append([]byte{0, 0, 0, 1, 0x02, 0x01}, filler...), count: 40, es: testVideoES(t, "test-hevc.ts"), want: hevcFormat(),
		},
		{
			name: "MPEG-2 without a sequence header", streamType: streamTypeMPEG2Video,
			leading: mpeg2Picture(2, pictureSize), count: 40, es: mpeg2Picture(pictureTypeI, pictureSize), want: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pictures := append(slices.Repeat([][]byte{tt.leading}, tt.count), tt.es)
			assert.Equal(t, tt.want, readVideoFormat(t, videoStream(tt.streamType, pictures)))
		})
	}
}

// TestVideoFormatAcrossPackets は、シーケンスヘッダーがパケットの境界のどこにかかっても、映像の形式を読むことを確認する。
func TestVideoFormatAcrossPackets(t *testing.T) {
	t.Parallel()

	for offset := range PacketSize {
		es := slices.Concat(bytes.Repeat([]byte{0x5A}, offset), mpeg2Header(), mpeg2Picture(pictureTypeI, intraPictureSize))
		assert.Equal(t, mpeg2Format(), readVideoFormat(t, videoStream(streamTypeMPEG2Video, [][]byte{es})), "offset %d", offset)
	}
}

// TestVideoFormatAfterPacketLoss は、パケットが欠けても、後のシーケンスヘッダーから映像の形式を読むことを確認する。
func TestVideoFormatAfterPacketLoss(t *testing.T) {
	t.Parallel()

	// GOP の最後のピクチャから始め、シーケンスヘッダーを 2 回含める。
	stream := videoStream(streamTypeMPEG2Video, mpeg2Pictures(gopPictures-1, gopPictures+2, mpeg2Header()))
	headerAt := bytes.Index(stream, mpeg2SequenceHeader()) / PacketSize * PacketSize
	require.Positive(t, headerAt)
	tests := []struct {
		name string
		at   int
	}{
		{name: "before the sequence header", at: headerAt - 100*PacketSize},
		{name: "just before the sequence header", at: headerAt - PacketSize},
		{name: "the sequence header", at: headerAt},
		{name: "just after the sequence header", at: headerAt + PacketSize},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			lost := slices.Concat(stream[:tt.at], stream[tt.at+PacketSize:])
			assert.Equal(t, mpeg2Format(), readVideoFormat(t, lost))
		})
	}
}

// TestVideoFormatAfterPacketLossInHeader は、シーケンスヘッダーの途中でパケットが欠けても、
// 次のシーケンスヘッダーから映像の形式を読むことを確認する。
func TestVideoFormatAfterPacketLossInHeader(t *testing.T) {
	t.Parallel()

	// 1 パケット目には、PES のヘッダーの 14 バイトの後に、シーケンスヘッダーの先頭の 6 バイトだけが入る。
	const headBytes = 6
	filler := bytes.Repeat([]byte{0x5A}, PacketSize-4-14-headBytes)
	picture := slices.Concat(filler, mpeg2Header(), mpeg2Picture(pictureTypeI, intraPictureSize))
	pictures := append([][]byte{picture}, mpeg2Pictures(1, gopPictures, mpeg2Header())...)
	stream := videoStream(streamTypeMPEG2Video, pictures)
	next := bytes.Index(stream, mpeg2SequenceHeader()[:headBytes]) + headBytes
	require.Zero(t, next%PacketSize)
	lost := slices.Concat(stream[:next], stream[next+PacketSize:])
	assert.Equal(t, mpeg2Format(), readVideoFormat(t, lost))
}

// firstPayloadSize は、fuzzMux の PES の最初のパケットに入る、エレメンタリーストリームの長さ。
// パケットのヘッダーは 4 バイト、PES のヘッダーは 14 バイト。
const firstPayloadSize = PacketSize - 4 - 14

// brokenPackets は、ペイロードを読めなくなるパケットの壊れ方を返す。どれも、壊した後のパケットを返す。欠けたなら空を返す。
func brokenPackets() map[string]func(packet []byte) []byte {
	return map[string]func(packet []byte) []byte{
		"lost": func([]byte) []byte { return []byte{} },
		"transport error": func(packet []byte) []byte {
			packet[1] |= 0x80

			return packet
		},
		"scrambled": func(packet []byte) []byte {
			packet[3] |= 0x80

			return packet
		},
		"malformed adaptation field": func(packet []byte) []byte {
			packet[3] |= 0x20
			packet[4] = 0xFF

			return packet
		},
		"PES start without a header": func(packet []byte) []byte {
			packet[1] |= 0x40

			return packet
		},
	}
}

// breakPacket は、映像の PID の n 番目 (0 から) のパケットを broken で壊した TS を返す。
func breakPacket(t *testing.T, stream []byte, n int, broken func(packet []byte) []byte) []byte {
	t.Helper()

	out := make([]byte, 0, len(stream))
	video := 0
	for packet := range slices.Chunk(stream, PacketSize) {
		if parsePacket(packet).pid == fuzzVideoPID {
			if video == n {
				packet = broken(bytes.Clone(packet))
			}
			video++
		}
		out = append(out, packet...)
	}
	require.Greater(t, video, n)

	return out
}

// TestVideoFormatAcrossBrokenPacket は、SPS の途中でパケットを読めなくなっても、SPS の前半と、欠けた後の映像をつないで
// 誤った形式を読まず、次の SPS から形式を読むことを確認する。
func TestVideoFormatAcrossBrokenPacket(t *testing.T) {
	t.Parallel()

	filler := bytes.Repeat([]byte{0x5A}, 10*PacketSize)
	h264ES, hevcES := testVideoES(t, "test-h264-1080i.ts"), testVideoES(t, "test-hevc-main10.ts")
	h264SPS, hevcSPS := indexVideoHeader(codecH264, h264ES), indexVideoHeader(codecHEVC, hevcES)
	require.GreaterOrEqual(t, h264SPS, 0)
	require.GreaterOrEqual(t, hevcSPS, 0)
	// パケットの先頭ごとに、H.264 の SPS の NAL ユニットのヘッダーと同じ値を置いた映像。
	fakeSPS := bytes.Repeat(append([]byte{0x67, 0x42, 0x10, 0x1E}, filler[:PacketSize-4-4]...), 10)
	tests := []struct {
		name       string
		streamType byte
		// head は、最初のパケットの末尾に置く、途中で切れるバイト列。
		head []byte
		// rest は、最初のパケットの後に続く映像。その最初のパケットを壊す。
		rest []byte
		// next は、SPS のないピクチャ、es は、SPS のあるピクチャ。
		next, es []byte
		want     *VideoFormat
	}{
		{
			// profile_idc、constraint_set フラグ、level_idc までで切る。
			name: "H.264 SPS", streamType: streamTypeH264, head: h264ES[h264SPS : h264SPS+7], rest: filler,
			next: append([]byte{0, 0, 1, 0x41, 0x9A}, filler...), es: h264ES, want: h264Format(),
		},
		{
			// profile_tier_level までで切る。
			name: "HEVC SPS", streamType: streamTypeHEVC, head: hevcES[hevcSPS : hevcSPS+18], rest: filler,
			next: append([]byte{0, 0, 1, 0x02, 0x01}, filler...), es: hevcES, want: hevcFormat(),
		},
		{
			name: "H.264 start code", streamType: streamTypeH264, head: []byte{0, 0, 1}, rest: fakeSPS,
			next: append([]byte{0, 0, 1, 0x41, 0x9A}, filler...), es: h264ES, want: h264Format(),
		},
	}
	for _, tt := range tests {
		first := slices.Concat(bytes.Repeat([]byte{0x5A}, firstPayloadSize-len(tt.head)), tt.head, tt.rest)
		stream := videoStream(tt.streamType, [][]byte{first, tt.next, tt.es})
		for name, broken := range brokenPackets() {
			t.Run(tt.name+"/"+name, func(t *testing.T) {
				t.Parallel()

				assert.Equal(t, tt.want, readVideoFormat(t, breakPacket(t, stream, 1, broken)))
			})
		}
	}
}

// TestVideoFormatJustAfterBrokenPacket は、映像に 1 つしかないシーケンスヘッダーの直前でパケットを読めなくなっても、
// そのシーケンスヘッダーから形式を読むことを確認する。
func TestVideoFormatJustAfterBrokenPacket(t *testing.T) {
	t.Parallel()

	leading := bytes.Repeat([]byte{0x5A}, firstPayloadSize+PacketSize-4)
	stream := videoStream(streamTypeMPEG2Video, [][]byte{leading, slices.Concat(mpeg2Header(), mpeg2Picture(pictureTypeI, intraPictureSize))})
	for name, broken := range brokenPackets() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, mpeg2Format(), readVideoFormat(t, breakPacket(t, stream, 1, broken)))
		})
	}
}

// TestVideoFormatProbeBuffer は、映像の形式を読めない映像が続いても、バッファが伸び続けないことを確認する。
func TestVideoFormatProbeBuffer(t *testing.T) {
	t.Parallel()

	const pictureSize = 1 << 20
	filler := bytes.Repeat([]byte{0x5A}, pictureSize)
	tests := []struct {
		name string
		es   []byte
		// want は、バッファの容量の上限。
		want int
	}{
		{name: "without any start code", es: filler, want: 1 << 10},
		{name: "without a sequence header", es: mpeg2Picture(pictureTypeI, pictureSize), want: 1 << 10},
		// append は、容量を必要な長さの 2 倍までしか伸ばさない。
		{name: "after a sequence header", es: slices.Concat(mpeg2SequenceHeader(), filler), want: 2 * (maxVideoHeaderBytes + PacketSize)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			analyzer := NewAnalyzer(nil)
			for packet := range slices.Chunk(videoStream(streamTypeMPEG2Video, [][]byte{tt.es, tt.es}), PacketSize) {
				_, err := analyzer.Write(packet)
				require.NoError(t, err)
				if analyzer.videoProbe != nil {
					require.LessOrEqual(t, cap(analyzer.videoProbe.buf), tt.want)
				}
			}
			require.NotNil(t, analyzer.videoProbe)
		})
	}
}

// BenchmarkAnalyzerVideoFormat は、映像の形式を読む処理が、録画の解析にかける負荷を計測する。
func BenchmarkAnalyzerVideoFormat(b *testing.B) {
	const pictureSize = 100 << 10
	filler := bytes.Repeat([]byte{0x5A}, pictureSize)
	repeat := func(es []byte) [][]byte { return slices.Repeat([][]byte{es}, 200) }
	benchmarks := []struct {
		name       string
		streamType byte
		pictures   [][]byte
	}{
		{name: "MPEG-2", streamType: streamTypeMPEG2Video, pictures: mpeg2Pictures(0, 240, mpeg2Header())},
		{name: "MPEG-2 without headers", streamType: streamTypeMPEG2Video, pictures: mpeg2Pictures(0, 240, []byte{})},
		{name: "MPEG-2 without extensions", streamType: streamTypeMPEG2Video, pictures: mpeg2Pictures(0, 240, mpeg2SequenceHeader())},
		// 続きの来ないシーケンスヘッダーを、上限までバッファし続ける。
		{name: "MPEG-2 with broken headers", streamType: streamTypeMPEG2Video, pictures: repeat(slices.Concat(mpeg2SequenceHeader(), filler))},
		// 読めないシーケンスヘッダーや SPS を、1 つのパケットに詰められるだけ詰める。
		{name: "MPEG-2 with dense broken headers", streamType: streamTypeMPEG2Video, pictures: repeat(bytes.Repeat([]byte{0, 0, 1, sequenceHeaderCode, 0xFF}, pictureSize/5))},
		{name: "H.264 with dense broken SPSs", streamType: streamTypeH264, pictures: repeat(bytes.Repeat([]byte{0, 0, 1, 0x67, 0xFF}, pictureSize/5))},
		{name: "HEVC without SPSs", streamType: streamTypeHEVC, pictures: repeat(append([]byte{0, 0, 1, 0x02, 0x01}, filler...))},
		// どの PES も IRAP で始まるので、I フレームの探索は PES の先頭だけで終わる。
		{name: "HEVC IRAPs without SPSs", streamType: streamTypeHEVC, pictures: repeat(append([]byte{0, 0, 1, 0x26, 0x01}, filler...))},
	}
	for _, bb := range benchmarks {
		b.Run(bb.name, func(b *testing.B) {
			stream := videoStream(bb.streamType, bb.pictures)
			b.SetBytes(int64(len(stream)))
			b.ReportAllocs()
			for b.Loop() {
				analyzer := NewAnalyzer(nil)
				_, _ = analyzer.Write(stream)
			}
		})
	}
}
