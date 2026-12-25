package ts_test

import (
	"encoding/binary"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// secondAudioPID は、合成した TS の、2 つ目の音声の PID。
const secondAudioPID = 0x0113

// encodePTS は、PES のヘッダーの PTS の 5 バイトの符号化を返す。
// 33 ビットを、上から順に 3 ビットと 15 ビットずつに分け、それぞれの後ろに marker_bit を置く。
func encodePTS(pts uint64) []byte {
	high := binary.BigEndian.AppendUint64(nil, pts>>29)
	mid := binary.BigEndian.AppendUint16(nil, uint16(pts>>15&0x7FFF)<<1|0x01)
	low := binary.BigEndian.AppendUint16(nil, uint16(pts&0x7FFF)<<1|0x01)

	return []byte{0x21 | high[7]&0x0E, mid[0], mid[1], low[0], low[1]}
}

// pesPacket は、PTS が pts で、内容が data の PES を、1 つのパケットに入れて作る。
func pesPacket(pid uint16, cc *byte, streamID byte, pts uint64, data []byte) []byte {
	p := make([]byte, ts.PacketSize)
	for i := range p {
		p[i] = 0xFF
	}
	p[0] = 0x47
	binary.BigEndian.PutUint16(p[1:3], pid&0x1FFF)
	p[1] |= 0x40
	p[3] = 0x10 | *cc&0x0F
	*cc++
	pes := append([]byte{0x00, 0x00, 0x01, streamID, 0x00, 0x00, 0x80, 0x80, 0x05}, encodePTS(pts)...)
	copy(p[4:], append(pes, data...))

	return p
}

// adts は、channel_configuration が channels の ADTS のヘッダーを返す。
func adts(channels byte) []byte {
	return []byte{0xFF, 0xF1, 0x50 | channels>>2&0x01, channels << 6, 0x00, 0x1F, 0xFC}
}

func TestCueScanner(t *testing.T) {
	t.Parallel()

	var patCC, pmtCC, videoCC, audioCC byte
	streams := make([]esEntry, 0, 3)
	streams = append(streams, esEntry{streamType: 0x02, pid: videoPID}, esEntry{streamType: 0x0F, pid: audioPID})
	pkts := psiPackets(0x0000, &patCC, patSection(0, map[uint16]uint16{programNum: pmtPID}))
	pkts = append(pkts, psiPackets(pmtPID, &pmtCC, pmtSection(0, streams...))...)
	// 録画の先頭の映像は、I フレームの前の P ピクチャから始まる (MPEG-2 の picture header の picture_coding_type が 2)。
	pkts = append(pkts, pesPacket(videoPID, &videoCC, 0xE0, 1000, []byte{0x00, 0x00, 0x01, 0x00, 0x00, 0x10}))
	pkts = append(pkts, pesPacket(videoPID, &videoCC, 0xE0, 2000, []byte{0x00, 0x00, 0x01, 0x00, 0x00, 0x08}))
	pkts = append(pkts, pesPacket(videoPID, &videoCC, 0xE0, 3000, []byte{0x00, 0x00, 0x01, 0x00, 0x00, 0x08}))
	audio := func(pts uint64, channels byte, n uint64) {
		for i := range n {
			pkts = append(pkts, pesPacket(audioPID, &audioCC, 0xC0, pts+i, adts(channels)))
		}
	}
	// 録画の始まりで初めて知った構成は、変わったとみなさない。
	audio(4000, 2, 12)
	// ステレオから 5.1ch に変わったら、新しい値が続き始めた PES の PTS を記録する。
	audio(10000, 6, 12)
	// 1 つの PES だけ違う値を読んでも (ADTS の始まりとそろっていないときなど)、変わったとみなさない。
	audio(15000, 2, 1)
	pkts = append(pkts, pesPacket(audioPID, &audioCC, 0xC0, 15500, []byte{0x00, 0x00, 0x00, 0x00}))
	audio(16000, 6, 12)
	// PMT で音声のストリームが増えたら、次に続いた音声の PTS を記録する。
	pkts = append(pkts, psiPackets(pmtPID, &pmtCC, pmtSection(1, append(streams, esEntry{streamType: 0x0F, pid: secondAudioPID})...))...)
	audio(30000, 6, 12)
	pkts = append(pkts, pesPacket(videoPID, &videoCC, 0xE0, 40000, nil))

	scanner := ts.NewCueScanner(programNum)
	// パケットの区切りとそろわない大きさで書いても、同じに読める。
	data := join(pkts)
	for len(data) > 0 {
		n := min(len(data), 100)
		_, err := scanner.Write(data[:n])
		require.NoError(t, err)
		data = data[n:]
	}

	cues := scanner.Cues()
	require.NotNil(t, cues.FirstVideoPTS)
	require.NotNil(t, cues.LastVideoPTS)
	require.NotNil(t, cues.FirstKeyframePTS)
	assert.Equal(t, int64(1000), *cues.FirstVideoPTS)
	assert.Equal(t, int64(40000), *cues.LastVideoPTS)
	assert.Equal(t, int64(2000), *cues.FirstKeyframePTS)
	require.NotNil(t, cues.FirstAudioPTS)
	assert.Equal(t, int64(4000), *cues.FirstAudioPTS)
	assert.Equal(t, []int64{10000, 30000}, cues.AudioChanges)
}

// TestCueScannerVideoTicks は、最初の映像の PES から最後の映像の PES までのティックの数を、PTS の半周を超えても数えることを確認する (#2318)。
func TestCueScannerVideoTicks(t *testing.T) {
	t.Parallel()

	const hour = 3600 * ts.PTSClock
	tests := []struct {
		name string
		// first は、最初の映像の PES の PTS。PES は 1 時間おきに hours 個続ける。
		first uint64
		hours int64
	}{
		{name: "PTS の差が半周 (約 13 時間 15 分) を超えても、負の側に回り込まない", first: 1000, hours: 20},
		{name: "33 ビットの PTS が一周する直前から始まっても、続けて数える", first: 1<<33 - 1000, hours: 20},
		{name: "映像の PES が 1 つなら、0 になる", first: 1000, hours: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var patCC, pmtCC, videoCC byte
			pkts := psiPackets(0x0000, &patCC, patSection(0, map[uint16]uint16{programNum: pmtPID}))
			pkts = append(pkts, psiPackets(pmtPID, &pmtCC, pmtSection(0, esEntry{streamType: 0x02, pid: videoPID}))...)
			for i := range tt.hours + 1 {
				pkts = append(pkts, pesPacket(videoPID, &videoCC, 0xE0, (tt.first+uint64(i*hour))%(1<<33), nil))
			}

			scanner := ts.NewCueScanner(programNum)
			_, err := scanner.Write(join(pkts))
			require.NoError(t, err)
			assert.Equal(t, tt.hours*hour, scanner.Cues().VideoTicks)
		})
	}
}

// TestCueScannerVideoJumps は、映像の PTS が飛んだ所だけを返し、表示の順の並べ替え、一周、一時だけの飛び、壊れた PTS を
// 含めないことを確認する。
func TestCueScannerVideoJumps(t *testing.T) {
	t.Parallel()

	const (
		sec   = ts.PTSClock
		wrap  = 1 << 33
		start = 1000 * sec
		// frame は、映像の PES の間隔。
		frame = sec / 30
	)
	// video は、PTS が from から続く、1 秒分の映像の PES の PTS を返す。最後の PES は from+29*frame になる。
	video := func(from uint64) []uint64 {
		pts := make([]uint64, 0, 30)
		for i := range uint64(30) {
			pts = append(pts, (from+i*frame)%wrap)
		}

		return pts
	}
	tests := []struct {
		name string
		// pts は、映像の PES の PTS。
		pts []uint64
		// keyframe は、最初の I フレームの PES の番号。それより前の PES は P フレームにする。
		keyframe int
		// want は、飛んだ所。パケットの番号は、映像の PES の番号 (0 から) で書く。
		want []ts.VideoJump
	}{
		{name: "PTS が続いている", pts: slices.Concat(video(start), video(start+sec)), want: []ts.VideoJump{}},
		{
			name: "表示の順の並べ替えで少し戻る",
			pts:  slices.Concat(video(start), []uint64{start + sec + 3*frame, start + sec, start + sec + frame, start + sec + 2*frame}, video(start+sec+4*frame)),
			want: []ts.VideoJump{},
		},
		{
			name: "途切れて先へ飛ぶ", pts: slices.Concat(video(start), video(start+600*sec)),
			want: []ts.VideoJump{{BeforePacket: 29, Packet: 30, Before: start + 29*frame, After: start + 600*sec}},
		},
		{name: "一周する", pts: video(wrap - sec/2), want: []ts.VideoJump{}},
		{
			name: "途切れて戻る", pts: slices.Concat(video(start), video(start-300*sec)),
			want: []ts.VideoJump{{BeforePacket: 29, Packet: 30, Before: start + 29*frame, After: start - 300*sec}},
		},
		{
			name: "途切れて 1 秒半戻る", pts: slices.Concat(video(start), video(start+29*frame-sec*3/2)),
			want: []ts.VideoJump{{BeforePacket: 29, Packet: 30, Before: start + 29*frame, After: start + 29*frame - sec*3/2}},
		},
		{
			name: "一周した後に、一周の前へ戻る", pts: slices.Concat(video(wrap-15*frame), video(wrap-100*sec)),
			want: []ts.VideoJump{{BeforePacket: 29, Packet: 30, Before: 14 * frame, After: wrap - 100*sec}},
		},
		{
			name: "2 回戻る", pts: slices.Concat(video(start), video(start-100*sec), video(start-500*sec)),
			want: []ts.VideoJump{
				{BeforePacket: 29, Packet: 30, Before: start + 29*frame, After: start - 100*sec},
				{BeforePacket: 59, Packet: 60, Before: start - 100*sec + 29*frame, After: start - 500*sec},
			},
		},
		{name: "先へ飛んだ PTS が、元の続きに戻る", pts: slices.Concat(video(start), video(start+500*sec), video(start+2*sec)), want: []ts.VideoJump{}},
		{name: "戻った PTS が、元の続きに戻る", pts: slices.Concat(video(start), video(start-500*sec), video(start+2*sec)), want: []ts.VideoJump{}},
		{name: "先へ壊れた PTS が 1 つある", pts: slices.Concat(video(start), []uint64{start + 500*sec}, video(start+sec)), want: []ts.VideoJump{}},
		{name: "違う値に壊れた PTS が続く", pts: slices.Concat(video(start), []uint64{start + 500*sec, start + 900*sec, start - 50*sec}, video(start+sec)), want: []ts.VideoJump{}},
		{
			name: "先へ壊れた PTS と、映像の欠けが重なる", pts: slices.Concat(video(start), []uint64{start + 500*sec}, video(start+sec*5/2)),
			want: []ts.VideoJump{{BeforePacket: 29, Packet: 31, Before: start + 29*frame, After: start + sec*5/2}},
		},
		{
			name: "前へ壊れた PTS と、映像の欠けが重なる", pts: slices.Concat(video(start), []uint64{start - 50*sec}, video(start+sec*5/2)),
			want: []ts.VideoJump{{BeforePacket: 29, Packet: 31, Before: start + 29*frame, After: start + sec*5/2}},
		},
		{
			name: "1 秒ほど前へ壊れた PTS と、表示の順の並べ替えが重なる",
			pts:  slices.Concat(video(start), []uint64{start + 28*frame - sec, start + 28*frame}, video(start+sec)),
			want: []ts.VideoJump{},
		},
		{
			name: "壊れた PTS の後に、途切れて戻る", pts: slices.Concat(video(start), []uint64{start + 500*sec}, video(start-300*sec)),
			want: []ts.VideoJump{{BeforePacket: 29, Packet: 31, Before: start + 29*frame, After: start - 300*sec}},
		},
		{name: "最初の I フレームより前で戻る", pts: slices.Concat(video(start), video(start-500*sec)), keyframe: 30, want: []ts.VideoJump{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var patCC, pmtCC, videoCC byte
			pkts := psiPackets(0x0000, &patCC, patSection(0, map[uint16]uint16{programNum: pmtPID}))
			pkts = append(pkts, psiPackets(pmtPID, &pmtCC, pmtSection(0, esEntry{streamType: 0x02, pid: videoPID}))...)
			first := int64(len(pkts)) + 1
			for i, pts := range tt.pts {
				// MPEG-2 の picture header の picture_coding_type は、I ピクチャが 1、P ピクチャが 2。
				picture := byte(0x08)
				if i < tt.keyframe {
					picture = 0x10
				}
				pkts = append(pkts, pesPacket(videoPID, &videoCC, 0xE0, pts, []byte{0x00, 0x00, 0x01, 0x00, 0x00, picture}))
			}

			scanner := ts.NewCueScanner(programNum)
			_, err := scanner.Write(join(pkts))
			require.NoError(t, err)
			got := make([]ts.VideoJump, 0, len(tt.want))
			for _, jump := range scanner.Cues().VideoJumps {
				jump.BeforePacket -= first
				jump.Packet -= first
				got = append(got, jump)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestCueScannerServiceFallback(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		serviceID uint16
	}{
		{name: "PAT にあるサービスは、そのまま読む", serviceID: programNum},
		// FFmpeg が読む最初の映像 (0:v:0) と同じ番組を読む。
		{name: "サービス ID が 0 なら、映像のある最初の番組を読む", serviceID: 0},
		{name: "PAT にないサービスなら、映像のある最初の番組を読む", serviceID: programNum + 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var patCC, pmtCC, videoCC byte
			pkts := psiPackets(0x0000, &patCC, patSection(0, map[uint16]uint16{programNum: pmtPID}))
			pkts = append(pkts, psiPackets(pmtPID, &pmtCC, pmtSection(0, esEntry{streamType: 0x02, pid: videoPID}))...)
			pkts = append(pkts, pesPacket(videoPID, &videoCC, 0xE0, 1000, nil))

			scanner := ts.NewCueScanner(tt.serviceID)
			_, err := scanner.Write(join(pkts))
			require.NoError(t, err)
			require.NotNil(t, scanner.Cues().FirstVideoPTS)
			assert.Equal(t, int64(1000), *scanner.Cues().FirstVideoPTS)
			// 音声のない番組では、最初の音声の PTS も分からない。
			assert.Nil(t, scanner.Cues().FirstAudioPTS)
		})
	}
}
