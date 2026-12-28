package ts

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	fuzzServiceID  = 1
	fuzzPMTPID     = 0x0100
	fuzzVideoPID   = 0x0101
	fuzzAudioPID   = 0x0102
	fuzzCaptionPID = 0x0103
)

// fuzzInput は、ファジングの入力のバイト列を、先頭から順に取り出す。尽きたら 0 を返す。
type fuzzInput struct{ rest []byte }

func (in *fuzzInput) byte() byte {
	if b := in.take(1); len(b) == 1 {
		return b[0]
	}

	return 0
}

func (in *fuzzInput) take(n int) []byte {
	n = min(n, len(in.rest))
	taken := in.rest[:n]
	in.rest = in.rest[n:]

	return taken
}

// fuzzMux は、ファジングの入力から TS を組み立てる。
// 乱数のままの TS では CRC が合わず、セクションの内容を読む処理まで進まない。そこで、CRC と continuity_counter を正しく付ける。
type fuzzMux struct {
	out bytes.Buffer
	cc  map[uint16]byte
}

// payload は、data をパケットに分けて書く。最後のパケットの余りは、stuffing なら 0xFF で、そうでなければアダプテーションフィールドで埋める。
func (m *fuzzMux) payload(pid uint16, data []byte, stuffing bool) {
	for first := true; len(data) > 0; first = false {
		packet := bytes.Repeat([]byte{0xFF}, PacketSize)
		packet[0], packet[1], packet[2] = syncByte, byte(pid>>8), byte(pid&0xFF)
		if first {
			packet[1] |= 0x40
		}
		packet[3] = 0x10 | m.cc[pid]
		m.cc[pid] = (m.cc[pid] + 1) & 0x0F
		start := 4
		if room := PacketSize - 4; len(data) < room && !stuffing {
			length := room - len(data) - 1
			packet[3] |= 0x20
			packet[4] = byte(length & 0xFF)
			if length > 0 {
				packet[5] = 0
			}
			start = PacketSize - len(data)
		}
		data = data[copy(packet[start:], data):]
		m.out.Write(packet)
	}
}

// section は、正しい CRC を付けたセクションを書く。
func (m *fuzzMux) section(pid uint16, tableID byte, extension uint16, version byte, body []byte) {
	body = body[:min(len(body), maxSectionSize-12)]
	section := []byte{tableID, 0, 0}
	section = binary.BigEndian.AppendUint16(section, extension)
	section = append(section, 0xC1|version<<1&0x3E, 0, 0)
	section = append(section, body...)
	length := len(section) - 3 + 4
	section[1], section[2] = 0xF0|byte(length>>8&0x0F), byte(length&0xFF)
	section = binary.BigEndian.AppendUint32(section, crc32MPEG(section))
	m.payload(pid, append([]byte{0}, section...), true)
}

// timeSection は、TDT か TOT のセクションを書く。ほかのテーブルと違い、table_id_extension や version_number を持たず、
// 長さのすぐ後に JST_time が続く。CRC は TOT にだけ付く。日付と時刻は、読める値にして body の値で変える。
func (m *fuzzMux) timeSection(tableID byte, body []byte) {
	section := append([]byte{tableID, 0, 0, 0xEF, 0x3C, 0x12, 0x34, 0x56}, body...)
	if len(body) > 0 {
		section[4] += body[0]
		section[7] = body[0] % 6 << 4
	}
	length := len(section) - 3
	if tableID == tableIDTOT {
		length += 4
	}
	section[1], section[2] = 0x70|byte(length>>8&0x0F), byte(length&0xFF)
	if tableID == tableIDTOT {
		section = binary.BigEndian.AppendUint32(section, crc32MPEG(section))
	}
	m.payload(totPID, append([]byte{0}, section...), true)
}

// pes は、PTS を付けた PES を書く。
func (m *fuzzMux) pes(pid uint16, streamID byte, pts int64, es []byte) {
	header := []byte{
		0, 0, 1, streamID, 0, 0, 0x80, 0x80, 5,
		0x21 | byte(pts>>29&0x0E), byte(pts >> 22 & 0xFF), byte(pts>>14&0xFE) | 1, byte(pts >> 7 & 0xFF), byte(pts<<1&0xFE) | 1,
	}
	m.payload(pid, slices.Concat(header, es), false)
}

// fuzzTable は、固定の PID で届くテーブル。
type fuzzTable struct {
	pid     uint16
	tableID byte
}

// fuzzStream は、ファジングの入力から、PAT と PMT で始まる TS を組み立てる。
func fuzzStream(data []byte) []byte {
	in := &fuzzInput{rest: data}
	m := &fuzzMux{out: bytes.Buffer{}, cc: map[uint16]byte{}}
	videoType := []byte{streamTypeMPEG2Video, streamTypeH264, streamTypeHEVC}[int(in.byte())%3]
	m.section(patPID, tableIDPAT, 1, 0, []byte{0, fuzzServiceID, 0xE0 | fuzzPMTPID>>8, fuzzPMTPID & 0xFF})
	m.section(fuzzPMTPID, tableIDPMT, fuzzServiceID, 0, []byte{
		0xE0 | fuzzVideoPID>>8, fuzzVideoPID & 0xFF, 0xF0, 0,
		videoType, 0xE0 | fuzzVideoPID>>8, fuzzVideoPID & 0xFF, 0xF0, 0,
		streamTypeAACADTS, 0xE0 | fuzzAudioPID>>8, fuzzAudioPID & 0xFF, 0xF0, 0,
		streamTypePrivatePES, 0xE0 | fuzzCaptionPID>>8, fuzzCaptionPID & 0xFF, 0xF0, 3, 0x52, 1, 0x30,
	})
	tables := []fuzzTable{
		{pid: patPID, tableID: tableIDPAT},
		{pid: fuzzPMTPID, tableID: tableIDPMT},
		{pid: eitPID, tableID: tableIDEITPresentFollowingActual},
		{pid: nitPID, tableID: tableIDNITActual},
		{pid: nitPID, tableID: tableIDNITOther},
		{pid: sdtPID, tableID: tableIDSDTActual},
		{pid: sdtPID, tableID: tableIDSDTOther},
		{pid: bitPID, tableID: tableIDBIT},
		{pid: cdtPID, tableID: tableIDCDT},
	}
	pts := int64(PTSClock)
	for range 64 {
		if len(in.rest) == 0 {
			break
		}
		op := in.byte()
		size := int(in.byte())
		if op&0x80 != 0 {
			size *= 16
		}
		switch op & 0x07 {
		case 0:
			m.timeSection([]byte{tableIDTOT, tableIDTDT}[op>>3&1], in.take(size))
		case 1, 2:
			table := tables[int(in.byte())%len(tables)]
			version := in.byte()
			m.section(table.pid, table.tableID, uint16(version>>5), version, in.take(size))
		case 3:
			m.pes(fuzzVideoPID, 0xE0, pts, in.take(size))
		case 4:
			m.pes(fuzzAudioPID, 0xC0, pts, in.take(size))
		case 5:
			m.pes(fuzzCaptionPID, 0xBD, pts, in.take(size))
		case 6:
			// パケットの境界に合わないゴミ。
			m.out.Write(in.take(size))
		default:
			packet := bytes.Repeat([]byte{0xFF}, PacketSize)
			packet[0] = syncByte
			copy(packet[1:], in.take(PacketSize-1))
			m.out.Write(packet)
		}
		pts += int64(size) * 100
	}

	return m.out.Bytes()
}

// writeInChunks は、stream を、cuts の長さずつに区切って write に渡す。cuts が尽きたら、始めから繰り返す。cuts が空なら、区切らずに渡す。
func writeInChunks(stream, cuts []byte, write func(p []byte)) {
	for i := 0; len(stream) > 0; i++ {
		n := len(stream)
		if len(cuts) > 0 {
			n = min(1+int(cuts[i%len(cuts)]), n)
		}
		// 渡したスライスを、戻った後も持ち続けていれば気づけるように、コピーを渡して、後で上書きする。
		chunk := bytes.Clone(stream[:n])
		write(chunk)
		for j := range chunk {
			chunk[j] = 0xAA
		}
		stream = stream[n:]
	}
}

// fuzzResult は、TS の読み取りがまとめて返すもの。書き込みの区切り方で変わってはならない。
type fuzzResult struct {
	Stats     *Stats
	Present   *PresentFollowing
	Index     []byte
	Times     []time.Time
	Logos     []Logo
	NITs      []NIT
	SDTs      []SDT
	BITs      []BIT
	Structure *StreamStructure
	Cues      Cues
	Timeline  Timeline
	// Elapsed は、Captions のそれぞれの、Timeline で求めた時間。
	Elapsed     []time.Duration
	Captions    []Caption
	UnknownDRCS []DRCSGlyph
	// Segments は、Splitter が区切ったセグメントの内容。
	Segments map[int]*fuzzSegment
}

// fuzzSegment は、Splitter の書き込み先。閉じたか破棄したかも記録する。
type fuzzSegment struct {
	bytes.Buffer

	closed, aborted bool
}

var _ Segment = new(fuzzSegment)

func (s *fuzzSegment) Close() error {
	s.closed = true

	return nil
}

func (s *fuzzSegment) Abort() error {
	s.aborted = true

	return nil
}

func readFuzzStream(t *testing.T, stream, cuts []byte) *fuzzResult {
	t.Helper()

	got := &fuzzResult{
		Stats: nil, Present: nil, Index: []byte{}, Times: []time.Time{}, Logos: []Logo{}, NITs: []NIT{}, SDTs: []SDT{}, BITs: []BIT{},
		Structure: nil, Cues: Cues{}, Timeline: Timeline{runs: []*videoRun{}}, Elapsed: []time.Duration{}, Captions: []Caption{}, UnknownDRCS: []DRCSGlyph{},
		Segments: map[int]*fuzzSegment{},
	}
	var index bytes.Buffer
	indexWriter, err := NewIndexWriter(&index)
	require.NoError(t, err)
	collector := NewStructureCollector()
	analyzer := NewAnalyzer(&AnalyzerOptions{
		Index: indexWriter, CutoffPTS: new(int64(PTSClock * 2)),
		OnTOT:  func(at time.Time) { got.Times = append(got.Times, at) },
		OnLogo: func(logo *Logo) { got.Logos = append(got.Logos, *logo) },
		OnNIT: func(nit *NIT) {
			got.NITs = append(got.NITs, *nit)
			collector.OnNIT(nit)
		},
		OnSDT: func(sdt *SDT) {
			got.SDTs = append(got.SDTs, *sdt)
			collector.OnSDT(sdt)
		},
		OnBIT: func(bit *BIT) {
			got.BITs = append(got.BITs, *bit)
			collector.OnBIT(bit)
		},
		OnPresentFollowing: func(*PresentFollowingSection) {},
	})
	cues := NewCueScanner(0)
	captions := NewCaptionScanner(0, nil)
	splitter, err := NewSplitter([]int64{0, PTSClock * 2}, 0, time.Second, func(i int) (Segment, error) {
		require.NotContains(t, got.Segments, i)
		got.Segments[i] = &fuzzSegment{Buffer: bytes.Buffer{}, closed: false, aborted: false}

		return got.Segments[i], nil
	})
	require.NoError(t, err)
	writeInChunks(stream, cuts, func(p []byte) {
		for _, w := range []io.Writer{analyzer, cues, captions, splitter} {
			n, err := w.Write(p)
			require.NoError(t, err)
			require.Equal(t, len(p), n)
		}
	})
	require.NoError(t, splitter.Close())
	for i, segment := range got.Segments {
		require.True(t, segment.closed, "segment %d is not closed", i)
	}
	got.Stats = analyzer.Stats()
	got.Present = analyzer.PresentFollowing(fuzzServiceID)
	got.Index = index.Bytes()
	got.Structure = collector.Build(got.Stats)
	got.Cues = *cues.Cues()
	got.Timeline = *cues.Timeline()
	got.Captions = captions.Captions()
	for i := range got.Captions {
		elapsed, _ := got.Timeline.Elapsed(got.Captions[i].Packet, got.Captions[i].PTS)
		got.Elapsed = append(got.Elapsed, elapsed)
	}
	got.UnknownDRCS = captions.UnknownDRCS()

	return got
}

// FuzzStream は、どんな TS を読んでも落ちず、書き込みの区切り方で結果が変わらないことを確認する。
func FuzzStream(f *testing.F) {
	f.Add([]byte{0}, []byte{187})
	f.Add([]byte{0, 0, 2, 1, 2, 8, 1, 3, 3, 4, 1, 0x47, 0xFF, 0xFF, 0x00, 4, 0}, []byte{255, 200})
	f.Add([]byte{1, 0, 40, 2, 1, 0, 1, 0xE0, 0x10, 0x20, 0, 0, 0, 0x30, 0, 0x80, 10, 0x4D, 8, 'j', 'p', 'n', 2, 0x30, 0x21, 1, 0x21}, []byte{3, 255})
	f.Add([]byte{1, 3, 12, 0, 0, 1, 0x67, 0x64, 0, 0x28, 0xAC, 0, 0, 1, 0x65, 6, 3, 0x47, 1, 2, 3, 4, 0, 0, 1, 0x65}, []byte{0})
	f.Fuzz(func(t *testing.T, data, cuts []byte) {
		stream := fuzzStream(data)
		assert.Equal(t, readFuzzStream(t, stream, []byte{}), readFuzzStream(t, stream, cuts))
	})
}

// FuzzRawStream は、実際の TS の一部を書き換えたものを読んでも、落ちず、書き込みの区切り方で結果が変わらないことを確認する。
func FuzzRawStream(f *testing.F) {
	paths, err := filepath.Glob("../../../testdata/ts/*.ts")
	require.NoError(f, err)
	require.NotEmpty(f, paths)
	for _, path := range paths {
		stream, err := os.ReadFile(path)
		require.NoError(f, err)
		f.Add(stream[:min(len(stream), 40*PacketSize)], []byte{100, 7})
	}
	f.Fuzz(func(t *testing.T, stream, cuts []byte) {
		assert.Equal(t, readFuzzStream(t, stream, []byte{}), readFuzzStream(t, stream, cuts))
	})
}
