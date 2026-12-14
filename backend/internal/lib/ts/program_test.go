package ts_test

import (
	"encoding/binary"
	"hash/crc32"
	"math/bits"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

const (
	pmtPID     = 0x01F0
	programNum = 0x0400
)

// crcMPEG は、CRC-32/MPEG-2 を hash/crc32 から求める。
// hash/crc32 はビットを反転する方式なので、入力のビットを反転して計算し、結果を反転し直す。
func crcMPEG(b []byte) uint32 {
	reversed := make([]byte, len(b))
	for i, v := range b {
		reversed[i] = bits.Reverse8(v)
	}

	return bits.Reverse32(^crc32.ChecksumIEEE(reversed))
}

func TestCRCMPEGOracle(t *testing.T) {
	t.Parallel()

	// CRC-32/MPEG-2 の検査値。
	assert.Equal(t, uint32(0x0376E6E7), crcMPEG([]byte("123456789")))
}

// section は、section_syntax_indicator が 1 のセクションを作る。
func section(tableID byte, extension uint16, version byte, body []byte) []byte {
	length := 5 + len(body) + 4
	s := []byte{tableID}
	s = binary.BigEndian.AppendUint16(s, 0xB000|uint16(length&0x0FFF))
	s = binary.BigEndian.AppendUint16(s, extension)
	s = append(s, 0xC1|version<<1, 0x00, 0x00)
	s = append(s, body...)

	return binary.BigEndian.AppendUint32(s, crcMPEG(s))
}

func patSection(version byte, programs map[uint16]uint16) []byte {
	body := make([]byte, 0, 4*len(programs))
	for number, pid := range programs {
		body = binary.BigEndian.AppendUint16(body, number)
		body = binary.BigEndian.AppendUint16(body, 0xE000|pid)
	}

	return section(0x00, 0x7FE0, version, body)
}

type esEntry struct {
	streamType byte
	pid        uint16
	infoLength int
	// descriptors は、ES_info に入れる記述子。infoLength の埋め草の前に置く。
	descriptors []byte
}

// pmtSection は、program_number が programNum の PMT を作る。
func pmtSection(version byte, streams ...esEntry) []byte {
	return pmtSectionWithInfo(version, nil, streams...)
}

// caECMPID は、テストの PMT の CA 記述子が指す ECM の PID。
const caECMPID = 0x0121

// caDescriptor は、CA_system_id が 0x0005 で、CA_PID が caECMPID の CA 記述子を作る。
func caDescriptor() []byte {
	return binary.BigEndian.AppendUint16([]byte{0x09, 0x04, 0x00, 0x05}, 0xE000|caECMPID)
}

// pmtSectionWithInfo は、program_info に記述子の並び info を入れた PMT を作る。
func pmtSectionWithInfo(version byte, info []byte, streams ...esEntry) []byte {
	body := []byte{0xE1, 0x11}
	body = binary.BigEndian.AppendUint16(body, 0xF000|uint16(len(info)&0x0FFF))
	body = append(body, info...)
	for _, s := range streams {
		body = append(body, s.streamType)
		body = binary.BigEndian.AppendUint16(body, 0xE000|s.pid)
		body = binary.BigEndian.AppendUint16(body, 0xF000|uint16((len(s.descriptors)+s.infoLength)&0x0FFF))
		body = append(body, s.descriptors...)
		// 内容を読まない記述子の代わりに、0xFF で埋める。
		for range s.infoLength {
			body = append(body, 0xFF)
		}
	}

	return section(0x02, programNum, version, body)
}

// psiPackets は、セクションを順に詰めたパケットを作る。各セクションは新しいパケットから始める。
func psiPackets(pid uint16, cc *byte, sections ...[]byte) [][]byte {
	pkts := [][]byte{}
	for _, s := range sections {
		data := append([]byte{0x00}, s...)
		first := true
		for len(data) > 0 {
			p := make([]byte, ts.PacketSize)
			for i := range p {
				p[i] = 0xFF
			}
			p[0] = 0x47
			binary.BigEndian.PutUint16(p[1:3], pid&0x1FFF)
			if first {
				p[1] |= 0x40
			}
			p[3] = 0x10 | *cc&0x0F
			*cc++
			n := copy(p[4:], data)
			data = data[n:]
			first = false
			pkts = append(pkts, p)
		}
	}

	return pkts
}

func TestAnalyzerProgramsFromTestTS(t *testing.T) {
	t.Parallel()

	analyzer := ts.NewAnalyzer(nil)
	_, err := analyzer.Write(loadTestTS(t))
	require.NoError(t, err)

	assert.Equal(t, []*ts.Program{{
		Number:  programNum,
		PMTPID:  pmtPID,
		PCRPID:  videoPID,
		Version: 0,
		Streams: []*ts.Stream{
			{PID: videoPID, StreamType: 0x02, Kind: ts.StreamKindVideo},
			{PID: audioPID, StreamType: 0x0F, Kind: ts.StreamKindAudio},
		},
		ECMPIDs: []uint16{},
		CAs:     []ts.CA{},
	}}, analyzer.Stats().Programs)
}

func TestAnalyzerPrograms(t *testing.T) {
	t.Parallel()

	video := esEntry{streamType: 0x02, pid: 0x0111}
	audio := esEntry{streamType: 0x0F, pid: 0x0112}
	caption := esEntry{streamType: 0x06, pid: 0x0130}
	pat := map[uint16]uint16{programNum: pmtPID}

	tests := []struct {
		name string
		// build は、入力のパケットを作る。cc は PID ごとの continuity_counter。
		build       func(cc map[uint16]*byte) [][]byte
		wantStreams []ts.StreamKind
		wantVersion uint8
		// wantPID は、PMT の PID。0 なら pmtPID。
		wantPID uint16
	}{
		{
			name: "PAT and PMT",
			build: func(cc map[uint16]*byte) [][]byte {
				return append(psiPackets(0, cc[0], patSection(0, pat)), psiPackets(pmtPID, cc[pmtPID], pmtSection(0, video, audio))...)
			},
			wantStreams: []ts.StreamKind{ts.StreamKindVideo, ts.StreamKindAudio},
		},
		{
			name: "PMT version update",
			build: func(cc map[uint16]*byte) [][]byte {
				return append(psiPackets(0, cc[0], patSection(0, pat)),
					psiPackets(pmtPID, cc[pmtPID], pmtSection(0, video, audio), pmtSection(1, video, audio, caption))...)
			},
			wantStreams: []ts.StreamKind{ts.StreamKindVideo, ts.StreamKindAudio, ts.StreamKindOther},
			wantVersion: 1,
		},
		{
			// PAT で PMT の PID が移り、移った先の PMT の version_number が前と同じでも、移った先の PMT を読む (#1428)。
			name: "PMT moved to another PID with the same version",
			build: func(cc map[uint16]*byte) [][]byte {
				pkts := append(psiPackets(0, cc[0], patSection(0, pat)), psiPackets(pmtPID, cc[pmtPID], pmtSection(0, video, audio))...)
				pkts = append(pkts, psiPackets(0, cc[0], patSection(1, map[uint16]uint16{programNum: 0x01F1}))...)

				return append(pkts, psiPackets(0x01F1, cc[0x01F1], pmtSection(0, video, audio, caption))...)
			},
			wantStreams: []ts.StreamKind{ts.StreamKindVideo, ts.StreamKindAudio, ts.StreamKindOther},
			wantPID:     0x01F1,
		},
		{
			name: "PMT spanning several packets",
			build: func(cc map[uint16]*byte) [][]byte {
				long := esEntry{streamType: 0x0F, pid: 0x0113, infoLength: 400}
				// PMT は 3 パケットにまたがる。
				return append(psiPackets(0, cc[0], patSection(0, pat)), psiPackets(pmtPID, cc[pmtPID], pmtSection(0, video, long, audio))...)
			},
			wantStreams: []ts.StreamKind{ts.StreamKindVideo, ts.StreamKindAudio, ts.StreamKindAudio},
		},
		{
			name: "PMT with a broken CRC is ignored",
			build: func(cc map[uint16]*byte) [][]byte {
				pmt := pmtSection(0, video, audio)
				pmt[len(pmt)-1] ^= 0xFF

				return append(psiPackets(0, cc[0], patSection(0, pat)), psiPackets(pmtPID, cc[pmtPID], pmt)...)
			},
			wantStreams: nil,
		},
		{
			name: "PMT on a PID not listed in PAT is ignored",
			build: func(cc map[uint16]*byte) [][]byte {
				return append(psiPackets(0, cc[0], patSection(0, pat)), psiPackets(0x01F1, cc[0x01F1], pmtSection(0, video, audio))...)
			},
			wantStreams: nil,
		},
		{
			name: "PMT before PAT is ignored",
			build: func(cc map[uint16]*byte) [][]byte {
				return append(psiPackets(pmtPID, cc[pmtPID], pmtSection(0, video, audio)), psiPackets(0, cc[0], patSection(0, pat))...)
			},
			wantStreams: nil,
		},
		{
			name: "a program removed from a new PAT is forgotten",
			build: func(cc map[uint16]*byte) [][]byte {
				pkts := append(psiPackets(0, cc[0], patSection(0, pat)), psiPackets(pmtPID, cc[pmtPID], pmtSection(0, video, audio))...)

				return append(pkts, psiPackets(0, cc[0], patSection(1, map[uint16]uint16{0x0408: 0x01F8}))...)
			},
			wantStreams: nil,
		},
		{
			name: "a duplicated packet in the middle of a PMT is read once",
			build: func(cc map[uint16]*byte) [][]byte {
				long := esEntry{streamType: 0x0F, pid: 0x0113, infoLength: 400}
				pmt := psiPackets(pmtPID, cc[pmtPID], pmtSection(0, video, long, audio))

				return append(psiPackets(0, cc[0], patSection(0, pat)), pmt[0], pmt[1], pmt[1], pmt[2])
			},
			wantStreams: []ts.StreamKind{ts.StreamKindVideo, ts.StreamKindAudio, ts.StreamKindAudio},
		},
		{
			name: "PMT missing a middle packet is ignored",
			build: func(cc map[uint16]*byte) [][]byte {
				long := esEntry{streamType: 0x0F, pid: 0x0113, infoLength: 400}
				pmt := psiPackets(pmtPID, cc[pmtPID], pmtSection(0, video, long, audio))

				return append(psiPackets(0, cc[0], patSection(0, pat)), pmt[0], pmt[2])
			},
			wantStreams: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cc := map[uint16]*byte{0: new(byte), pmtPID: new(byte), 0x01F1: new(byte)}
			analyzer := ts.NewAnalyzer(nil)
			_, err := analyzer.Write(join(tt.build(cc)))
			require.NoError(t, err)

			programs := analyzer.Stats().Programs
			if tt.wantStreams == nil {
				assert.Empty(t, programs)

				return
			}
			require.Len(t, programs, 1)
			assert.Equal(t, uint16(programNum), programs[0].Number)
			wantPID := tt.wantPID
			if wantPID == 0 {
				wantPID = pmtPID
			}
			assert.Equal(t, wantPID, programs[0].PMTPID)
			assert.Equal(t, tt.wantVersion, programs[0].Version)
			kinds := []ts.StreamKind{}
			for _, s := range programs[0].Streams {
				kinds = append(kinds, s.Kind)
			}
			assert.Equal(t, tt.wantStreams, kinds)
		})
	}
}

// TestAnalyzerProgramsComponentTag は、PMT のストリーム識別記述子から component_tag を読むことを確認する (#827)。
func TestAnalyzerProgramsComponentTag(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		descriptors []byte
		want        *uint8
	}{
		{name: "stream identifier descriptor", descriptors: []byte{0x52, 0x01, 0x10}, want: new(uint8(0x10))},
		{name: "after another descriptor", descriptors: []byte{0x09, 0x02, 0xAA, 0xBB, 0x52, 0x01, 0x11}, want: new(uint8(0x11))},
		{name: "no descriptor", descriptors: nil, want: nil},
		{name: "truncated descriptor", descriptors: []byte{0x52, 0x05, 0x10}, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cc := map[uint16]*byte{0: new(byte), pmtPID: new(byte)}
			pat := map[uint16]uint16{programNum: pmtPID}
			audio := esEntry{streamType: 0x0F, pid: 0x0112, descriptors: tt.descriptors}
			pkts := append(psiPackets(0, cc[0], patSection(0, pat)), psiPackets(pmtPID, cc[pmtPID], pmtSection(0, audio))...)
			analyzer := ts.NewAnalyzer(nil)
			_, err := analyzer.Write(join(pkts))
			require.NoError(t, err)

			programs := analyzer.Stats().Programs
			require.Len(t, programs, 1)
			require.Len(t, programs[0].Streams, 1)
			assert.Equal(t, tt.want, programs[0].Streams[0].ComponentTag)
		})
	}
}

// TestAnalyzerContinuityAcrossPMTChanges は、PMT から外れた ES が戻ったとき、continuity_counter を数え直すことを確認する。
// 放送局は、番組の境目で解説放送の音声などを PMT から外し、戻すときに continuity_counter を 0 から始め直す。
// discontinuity_indicator は立たないが、パケットは欠けていないので、ドロップと数えない。
func TestAnalyzerContinuityAcrossPMTChanges(t *testing.T) {
	t.Parallel()

	video := esEntry{streamType: 0x02, pid: 0x0100}
	audio := esEntry{streamType: 0x0F, pid: 0x0110}
	second := esEntry{streamType: 0x0F, pid: 0x0111}
	caption := esEntry{streamType: 0x06, pid: 0x0130}
	pat := map[uint16]uint16{programNum: pmtPID}

	tests := []struct {
		name string
		// build は、PAT と最初の PMT (video、audio、second) の後に続くパケットを作る。
		build      func(pmtCC *byte) [][]byte
		wantSecond int64
		wantAudio  int64
	}{
		{
			name: "an ES re-added to the PMT restarts its counter",
			build: func(pmtCC *byte) [][]byte {
				pkts := [][]byte{esPacket(second.pid, 13, false, true), esPacket(second.pid, 14, false, true)}
				pkts = append(pkts, psiPackets(pmtPID, pmtCC, pmtSection(1, video, audio))...)
				pkts = append(pkts, psiPackets(pmtPID, pmtCC, pmtSection(2, video, audio, second))...)

				return append(pkts, esPacket(second.pid, 0, false, true), esPacket(second.pid, 1, false, true))
			},
			wantSecond: 0,
		},
		{
			// PMT に戻る前に ES のパケットが届いても、外れた時点で数え直しているので、ドロップと数えない。
			name: "an ES resuming before the PMT re-adds it restarts its counter",
			build: func(pmtCC *byte) [][]byte {
				pkts := [][]byte{esPacket(second.pid, 14, false, true)}
				pkts = append(pkts, psiPackets(pmtPID, pmtCC, pmtSection(1, video, audio))...)
				pkts = append(pkts, esPacket(second.pid, 0, false, true))
				pkts = append(pkts, psiPackets(pmtPID, pmtCC, pmtSection(2, video, audio, second))...)

				return append(pkts, esPacket(second.pid, 1, false, true))
			},
			wantSecond: 0,
		},
		{
			name: "an ES gap after the re-added PMT is still a drop",
			build: func(pmtCC *byte) [][]byte {
				pkts := psiPackets(pmtPID, pmtCC, pmtSection(1, video, audio))
				pkts = append(pkts, psiPackets(pmtPID, pmtCC, pmtSection(2, video, audio, second))...)

				return append(pkts, esPacket(second.pid, 0, false, true), esPacket(second.pid, 5, false, true))
			},
			wantSecond: 1,
		},
		{
			// 構成が変わっても、PMT に載り続けた ES は数え直さない。
			name: "an ES kept in an updated PMT keeps its counter",
			build: func(pmtCC *byte) [][]byte {
				pkts := [][]byte{esPacket(audio.pid, 3, false, true)}
				pkts = append(pkts, psiPackets(pmtPID, pmtCC, pmtSection(1, video, audio, second, caption))...)

				return append(pkts, esPacket(audio.pid, 9, false, true))
			},
			wantAudio: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			patCC, pmtCC := new(byte), new(byte)
			pkts := psiPackets(0, patCC, patSection(0, pat))
			pkts = append(pkts, psiPackets(pmtPID, pmtCC, pmtSection(0, video, audio, second))...)
			pkts = append(pkts, tt.build(pmtCC)...)

			analyzer := ts.NewAnalyzer(nil)
			_, err := analyzer.Write(join(pkts))
			require.NoError(t, err)

			stats := analyzer.Stats()
			assert.Equal(t, tt.wantSecond, statsOf(stats, second.pid).Drops, "second audio drops")
			assert.Equal(t, tt.wantAudio, statsOf(stats, audio.pid).Drops, "audio drops")
		})
	}
}

// TestAnalyzerContinuityAcrossECMChanges は、PMT の CA 記述子が外れて戻った ECM の PID の continuity_counter を数え直すことを確認する。
// 番組の境目で CA 記述子が外れると ECM は送られなくなり、戻るときに continuity_counter を振り直す。パケットは欠けていない。
func TestAnalyzerContinuityAcrossECMChanges(t *testing.T) {
	t.Parallel()

	video := esEntry{streamType: 0x02, pid: 0x0100}
	audio := esEntry{streamType: 0x0F, pid: 0x0110}
	// captionWithCA は、ES_info に CA 記述子を持つ字幕の ES。
	captionWithCA := esEntry{streamType: 0x06, pid: 0x0130, descriptors: caDescriptor()}
	pat := map[uint16]uint16{programNum: pmtPID}

	tests := []struct {
		name string
		// first は、最初の PMT。build は、その後に続くパケットを作る。
		first     []byte
		build     func(pmtCC *byte) [][]byte
		wantDrops int64
	}{
		{
			name:  "an ECM re-added to the program info restarts its counter",
			first: pmtSectionWithInfo(0, caDescriptor(), video, audio),
			build: func(pmtCC *byte) [][]byte {
				pkts := [][]byte{esPacket(caECMPID, 2, false, true)}
				pkts = append(pkts, psiPackets(pmtPID, pmtCC, pmtSection(1, video, audio))...)
				pkts = append(pkts, psiPackets(pmtPID, pmtCC, pmtSectionWithInfo(2, caDescriptor(), video, audio))...)

				return append(pkts, esPacket(caECMPID, 12, false, true), esPacket(caECMPID, 13, false, true))
			},
			wantDrops: 0,
		},
		{
			name:  "an ECM re-added to the ES info restarts its counter",
			first: pmtSection(0, video, audio, captionWithCA),
			build: func(pmtCC *byte) [][]byte {
				pkts := [][]byte{esPacket(caECMPID, 7, false, true)}
				pkts = append(pkts, psiPackets(pmtPID, pmtCC, pmtSection(1, video, audio))...)
				pkts = append(pkts, psiPackets(pmtPID, pmtCC, pmtSection(2, video, audio, captionWithCA))...)

				return append(pkts, esPacket(caECMPID, 0, false, true))
			},
			wantDrops: 0,
		},
		{
			// CA 記述子が載り続けたまま continuity_counter が飛べば、ECM が欠けたのでドロップと数える。
			name:  "an ECM kept in an updated PMT keeps its counter",
			first: pmtSectionWithInfo(0, caDescriptor(), video, audio),
			build: func(pmtCC *byte) [][]byte {
				pkts := [][]byte{esPacket(caECMPID, 2, false, true)}
				pkts = append(pkts, psiPackets(pmtPID, pmtCC, pmtSectionWithInfo(1, caDescriptor(), video))...)

				return append(pkts, esPacket(caECMPID, 12, false, true))
			},
			wantDrops: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			patCC, pmtCC := new(byte), new(byte)
			pkts := psiPackets(0, patCC, patSection(0, pat))
			pkts = append(pkts, psiPackets(pmtPID, pmtCC, tt.first)...)
			pkts = append(pkts, tt.build(pmtCC)...)
			analyzer := ts.NewAnalyzer(nil)
			_, err := analyzer.Write(join(pkts))
			require.NoError(t, err)

			stats := analyzer.Stats()
			assert.Equal(t, tt.wantDrops, statsOf(stats, caECMPID).Drops, "ECM drops")
		})
	}
}

// patEntry は、PAT の 1 つの番組。
type patEntry struct {
	number uint16
	pid    uint16
}

// orderedPATSection は、entries の順に番組を載せた PAT を作る。
func orderedPATSection(version byte, entries ...patEntry) []byte {
	body := make([]byte, 0, 4*len(entries))
	for _, e := range entries {
		body = binary.BigEndian.AppendUint16(body, e.number)
		body = binary.BigEndian.AppendUint16(body, 0xE000|e.pid)
	}

	return section(0x00, 0x7FE0, version, body)
}

// numberedPMTSection は、program_number が number で、映像のストリームを 1 つ持つ PMT を作る。
func numberedPMTSection(number uint16) []byte {
	body := []byte{0xE1, 0x11, 0xF0, 0x00, 0x02}
	body = binary.BigEndian.AppendUint16(body, 0xE111)
	body = binary.BigEndian.AppendUint16(body, 0xF000)

	return section(0x02, number, 0, body)
}

// TestAnalyzerProgramLimit は、PAT から集める番組の数を上限までに抑え、上限の後の番組の PMT を読まないことを確認する (#2373)。
// PMT の PID かどうかは、すべてのパケットで見分けるので、細工したファイルで番組を増やして時間を使わせないためである。
// 同じ PMT の PID を複数の番組で分け合うときと、バージョンを変えずに PID を移したときも、PMT の PID を正しく見分けることを確認する。
func TestAnalyzerProgramLimit(t *testing.T) {
	t.Parallel()

	const limit = ts.MaxProgramsForTest
	// many は、番組 1 から count までを、PMT の PID 0x0100 からに 1 つずつ割り当てる。
	many := func(count int) []patEntry {
		entries := make([]patEntry, 0, count)
		for i := range count {
			entries = append(entries, patEntry{number: uint16(i + 1), pid: uint16(0x0100 + i)})
		}

		return entries
	}
	tests := []struct {
		name string
		pats [][]byte
		// pmts は、PMT を送る PID と program_number の組。
		pmts []patEntry
		want []uint16
	}{
		{
			name: "上限までの番組の PMT は読む",
			pats: [][]byte{orderedPATSection(0, many(limit)...)},
			pmts: []patEntry{{number: 1, pid: 0x0100}, {number: limit, pid: 0x0100 + limit - 1}},
			want: []uint16{1, limit},
		},
		{
			name: "上限の後の番組の PMT は読まない",
			pats: [][]byte{orderedPATSection(0, many(limit+1)...)},
			pmts: []patEntry{{number: 1, pid: 0x0100}, {number: limit + 1, pid: 0x0100 + limit}},
			want: []uint16{1},
		},
		{
			name: "同じバージョンのセクションを重ねても、上限の後の番組は足さない",
			pats: [][]byte{orderedPATSection(0, many(limit)...), orderedPATSection(0, patEntry{number: 0xFFFF, pid: 0x1FF0})},
			pmts: []patEntry{{number: 0xFFFF, pid: 0x1FF0}},
			want: []uint16{},
		},
		{
			name: "上限に達した後も、既にある番組の PID は移す",
			pats: [][]byte{orderedPATSection(0, many(limit)...), orderedPATSection(0, patEntry{number: 1, pid: 0x1FF0})},
			pmts: []patEntry{{number: 1, pid: 0x1FF0}},
			want: []uint16{1},
		},
		{
			name: "PMT の PID を分け合う番組の一方を移しても、もう一方の PMT を読む",
			pats: [][]byte{
				orderedPATSection(0, patEntry{number: 1, pid: 0x0100}, patEntry{number: 2, pid: 0x0100}),
				orderedPATSection(0, patEntry{number: 1, pid: 0x0101}),
			},
			pmts: []patEntry{{number: 1, pid: 0x0101}, {number: 2, pid: 0x0100}},
			want: []uint16{1, 2},
		},
		{
			name: "バージョンが変わって PAT から消えた PID の PMT は読まない",
			pats: [][]byte{
				orderedPATSection(0, patEntry{number: 1, pid: 0x0100}, patEntry{number: 2, pid: 0x0101}),
				orderedPATSection(1, patEntry{number: 1, pid: 0x0100}),
			},
			pmts: []patEntry{{number: 1, pid: 0x0100}, {number: 2, pid: 0x0101}},
			want: []uint16{1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			analyzer := ts.NewAnalyzer(nil)
			cc := map[uint16]*byte{}
			counter := func(pid uint16) *byte {
				if cc[pid] == nil {
					cc[pid] = new(byte(0))
				}

				return cc[pid]
			}
			for _, p := range psiPackets(0, counter(0), tt.pats...) {
				_, err := analyzer.Write(p)
				require.NoError(t, err)
			}
			for _, pmt := range tt.pmts {
				for _, p := range psiPackets(pmt.pid, counter(pmt.pid), numberedPMTSection(pmt.number)) {
					_, err := analyzer.Write(p)
					require.NoError(t, err)
				}
			}
			programs := analyzer.Stats().Programs
			got := make([]uint16, 0, len(programs))
			for _, program := range programs {
				got = append(got, program.Number)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestAnalyzerProgramCAs は、PMT の CA 記述子から、CA_system_id と ECM の PID の組を読むことを確認する (#2790)。
func TestAnalyzerProgramCAs(t *testing.T) {
	t.Parallel()

	// ES_info の CA 記述子は、program_info と同じ組と、別の CA_system_id の組を持つ。
	other := binary.BigEndian.AppendUint16([]byte{0x09, 0x04, 0x00, 0x0A}, 0xE000|0x0130)
	caption := esEntry{streamType: 0x06, pid: 0x0130, descriptors: append(caDescriptor(), other...)}
	var patCC, pmtCC byte
	pkts := append(psiPackets(0, &patCC, patSection(0, map[uint16]uint16{programNum: pmtPID})),
		psiPackets(pmtPID, &pmtCC, pmtSectionWithInfo(0, caDescriptor(), esEntry{streamType: 0x02, pid: 0x0111}, caption))...)
	analyzer := ts.NewAnalyzer(nil)
	for _, pkt := range pkts {
		_, err := analyzer.Write(pkt)
		require.NoError(t, err)
	}

	programs := analyzer.Stats().Programs
	require.Len(t, programs, 1)
	assert.Equal(t, []ts.CA{{SystemID: 0x0005, PID: caECMPID}, {SystemID: 0x000A, PID: 0x0130}}, programs[0].CAs)
	assert.Equal(t, []uint16{caECMPID, 0x0130}, programs[0].ECMPIDs)
}
