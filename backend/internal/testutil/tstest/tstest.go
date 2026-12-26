// Package tstest は、テストで読ませる、映像と ARIB 字幕を持つ合成の TS を作る。
package tstest

import (
	"encoding/binary"
	"hash/crc32"
	"math/bits"
	"slices"
	"time"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

const (
	// pmtPID は、合成した TS の PMT の PID。
	pmtPID = 0x01F0
	// videoPID は、合成した TS の映像 (MPEG-2) の PID。
	videoPID = 0x0111
	// captionPID は、合成した TS の字幕 (component_tag 0x30) の PID。
	captionPID = 0x0130
	// tdtPID は、TDT と TOT の PID。
	tdtPID = 0x0014
)

// Stream は、1 つの番組の TS を、パケットを足しながら作る。
type Stream struct {
	serviceID uint16
	packets   [][]byte
	// cc は、PID ごとの continuity_counter。
	cc map[uint16]byte
}

// NewStream は、program_number が serviceID で、映像と字幕を持つ番組の PAT と PMT を書いた Stream を返す。
func NewStream(serviceID uint16) *Stream {
	s := &Stream{serviceID: serviceID, packets: [][]byte{}, cc: map[uint16]byte{}}

	return s.Tables()
}

// Tables は、PAT と PMT を足す。放送と同じく、途中から読んでも番組の構成が分かるよう、繰り返し足すのに使う。
func (s *Stream) Tables() *Stream {
	serviceID := s.serviceID
	pat := binary.BigEndian.AppendUint16(nil, serviceID)
	pat = binary.BigEndian.AppendUint16(pat, 0xE000|pmtPID)
	s.section(0x0000, section(0x00, 0x7FE0, pat))
	pmt := []byte{0xE0 | videoPID>>8, videoPID & 0xFF, 0xF0, 0x00}
	pmt = append(pmt, 0x02)
	pmt = binary.BigEndian.AppendUint16(pmt, 0xE000|videoPID)
	pmt = append(pmt, 0xF0, 0x00)
	pmt = append(pmt, 0x06)
	pmt = binary.BigEndian.AppendUint16(pmt, 0xE000|captionPID)
	// stream_identifier_descriptor で component_tag を 0x30 にする。
	pmt = append(pmt, 0xF0, 0x03, 0x52, 0x01, 0x30)
	s.section(pmtPID, section(0x02, serviceID, pmt))

	return s
}

// Keyframe は、PTS が pts の、MPEG-2 の I フレームの PES を足す。
func (s *Stream) Keyframe(pts uint64) *Stream {
	s.pes(videoPID, 0xE0, pts, []byte{0x00, 0x00, 0x01, 0x00, 0x00, 0x08})

	return s
}

// Frame は、PTS が pts の、MPEG-2 の P フレームの PES を足す。
func (s *Stream) Frame(pts uint64) *Stream {
	s.pes(videoPID, 0xE0, pts, []byte{0x00, 0x00, 0x01, 0x00, 0x00, 0x10})

	return s
}

// PCR は、PCR の基準部が base (90 kHz) の、映像の PID (PMT の PCR_PID) のアダプテーションフィールドだけのパケットを足す。
// ペイロードを持たないので、continuity_counter は進めない。
func (s *Stream) PCR(base uint64) *Stream {
	p := make([]byte, ts.PacketSize)
	for i := range p {
		p[i] = 0xFF
	}
	p[0] = 0x47
	binary.BigEndian.PutUint16(p[1:3], videoPID)
	p[3] = 0x20 | s.cc[videoPID]&0x0F
	p[4] = ts.PacketSize - 5
	p[5] = 0x10
	// PCR は、基準部 33 ビット、予約 6 ビット (1)、拡張部 9 ビット (0) の 48 ビット。
	var pcr [8]byte
	binary.BigEndian.PutUint64(pcr[:], base<<15|0x3F<<9)
	copy(p[6:12], pcr[2:])
	s.packets = append(s.packets, p)

	return s
}

// TDT は、放送の現在の時刻が at の TDT を足す。at は日本標準時で渡す。
func (s *Stream) TDT(at time.Time) *Stream {
	s.section(tdtPID, append([]byte{0x70, 0x70, 0x05}, jstTime(at)...))

	return s
}

// TOT は、放送の現在の時刻が at の、CRC を付けた TOT を足す。at は日本標準時で渡す。記述子は入れない。
func (s *Stream) TOT(at time.Time) *Stream {
	sec := append([]byte{0x73, 0x70, 0x0B}, jstTime(at)...)
	sec = append(sec, 0xF0, 0x00)
	s.section(tdtPID, binary.BigEndian.AppendUint32(sec, crcMPEG(sec)))

	return s
}

// jstTime は、JST_time (MJD の 16 ビットと、時、分、秒の BCD の 24 ビット) の符号化を返す。
func jstTime(at time.Time) []byte {
	bcd := func(v int) byte { return byte((v/10<<4 | v%10) & 0xFF) }
	// MJD 40587 は 1970-01-01。
	days := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC).Unix() / (24 * 60 * 60)

	return append(binary.BigEndian.AppendUint16(nil, uint16((days+40587)&0xFFFF)), bcd(at.Hour()), bcd(at.Minute()), bcd(at.Second()))
}

// Management は、PTS が pts の、日本語の 1 言語のグループ A の字幕管理を足す。
func (s *Stream) Management(pts uint64) *Stream {
	s.captionGroup(pts, 0x00, []byte{0x00, 0x01, 0x00, 'j', 'p', 'n', 0x00, 0x00, 0x00, 0x00})

	return s
}

// Statement は、PTS が pts の、グループ A の第 1 言語の字幕文を足す。body は字幕文の本文 (8 単位符号)。
func (s *Stream) Statement(pts uint64, body []byte) *Stream {
	s.captionUnits(pts, dataUnit(0x20, body))

	return s
}

// DRCSStatement は、PTS が pts の、グループ A の第 1 言語の字幕文を、外字の定義と一緒に足す。外字は、1 バイトの DRCS-1 (終端の符号 0x41) の
// 符号 0x21 に、2 階調で幅 width と高さ height の画像 pattern を定義する。本文 body で、DRCS-1 を G1 に指示して 0x21 を書けば、外字を書ける。
func (s *Stream) DRCSStatement(pts uint64, width, height byte, pattern, body []byte) *Stream {
	drcs := append([]byte{0x01, 0x41, 0x21, 0x01, 0x00, 0x00, width, height}, pattern...)
	s.captionUnits(pts, slices.Concat(dataUnit(0x30, drcs), dataUnit(0x20, body)))

	return s
}

// dataUnit は、パラメーターが parameter で、内容が body のデータユニットを返す。
func dataUnit(parameter byte, body []byte) []byte {
	unit := make([]byte, 0, 5+len(body))
	unit = append(unit, 0x1F, parameter, byte(len(body)>>16&0xFF), byte(len(body)>>8&0xFF), byte(len(body)&0xFF))

	return append(unit, body...)
}

// Interrupt は、ここでパケットが欠けたことにする。この後のパケットの continuity_counter は、どの PID でも続かなくなる。
func (s *Stream) Interrupt() *Stream {
	for pid := range s.cc {
		s.cc[pid] += 5
	}

	return s
}

// Bytes は、足したパケットをつないで返す。
func (s *Stream) Bytes() []byte {
	return slices.Concat(s.packets...)
}

// captionUnits は、データユニットの並び units を入れた、グループ A の第 1 言語の字幕文のデータグループを足す。
func (s *Stream) captionUnits(pts uint64, units []byte) {
	group := append([]byte{0x00, byte(len(units) >> 16 & 0xFF), byte(len(units) >> 8 & 0xFF), byte(len(units) & 0xFF)}, units...)
	s.captionGroup(pts, 0x01, group)
}

// captionGroup は、data_group_id が groupID のデータグループを入れた字幕の PES を足す。
func (s *Stream) captionGroup(pts uint64, groupID byte, group []byte) {
	dataGroup := append([]byte{groupID << 2, 0x00, 0x00, byte(len(group) >> 8 & 0xFF), byte(len(group) & 0xFF)}, group...)
	// CRC_16 は読まないので、0 で埋める。
	dataGroup = append(dataGroup, 0x00, 0x00)
	s.pes(captionPID, 0xBD, pts, append([]byte{0x80, 0xFF, 0xF0}, dataGroup...))
}

// pes は、PTS が pts で、内容が data の PES を、184 バイトずつのパケットに分けて足す。
func (s *Stream) pes(pid uint16, streamID byte, pts uint64, data []byte) {
	header := append([]byte{0x80, 0x80, 0x05}, encodePTS(pts)...)
	pes := []byte{0x00, 0x00, 0x01, streamID}
	pes = binary.BigEndian.AppendUint16(pes, uint16((len(header)+len(data))&0xFFFF))
	pes = append(append(pes, header...), data...)
	s.split(pid, pes)
}

// section は、セクション sec を、pointer_field を付けてパケットに分けて足す。
func (s *Stream) section(pid uint16, sec []byte) {
	s.split(pid, append([]byte{0x00}, sec...))
}

// split は、data を、最初のパケットに payload_unit_start_indicator を立てて、184 バイトずつのパケットに分けて足す。
func (s *Stream) split(pid uint16, data []byte) {
	for first := true; len(data) > 0; first = false {
		p := make([]byte, ts.PacketSize)
		for i := range p {
			p[i] = 0xFF
		}
		p[0] = 0x47
		binary.BigEndian.PutUint16(p[1:3], pid&0x1FFF)
		if first {
			p[1] |= 0x40
		}
		p[3] = 0x10 | s.cc[pid]&0x0F
		s.cc[pid]++
		n := copy(p[4:], data)
		data = data[n:]
		s.packets = append(s.packets, p)
	}
}

// section は、section_syntax_indicator が 1 で、CRC を付けたセクションを作る。
func section(tableID byte, extension uint16, body []byte) []byte {
	length := 5 + len(body) + 4
	s := []byte{tableID}
	s = binary.BigEndian.AppendUint16(s, 0xB000|uint16(length&0x0FFF))
	s = binary.BigEndian.AppendUint16(s, extension)
	s = append(s, 0xC1, 0x00, 0x00)
	s = append(s, body...)

	return binary.BigEndian.AppendUint32(s, crcMPEG(s))
}

// crcMPEG は、CRC-32/MPEG-2 を返す。
func crcMPEG(b []byte) uint32 {
	reversed := make([]byte, len(b))
	for i, v := range b {
		reversed[i] = bits.Reverse8(v)
	}

	return bits.Reverse32(^crc32.ChecksumIEEE(reversed))
}

// encodePTS は、PES のヘッダーの PTS の 5 バイトの符号化を返す。
func encodePTS(pts uint64) []byte {
	high := binary.BigEndian.AppendUint64(nil, pts>>29)
	mid := binary.BigEndian.AppendUint16(nil, uint16(pts>>15&0x7FFF)<<1|0x01)
	low := binary.BigEndian.AppendUint16(nil, uint16(pts&0x7FFF)<<1|0x01)

	return []byte{0x21 | high[7]&0x0E, mid[0], mid[1], low[0], low[1]}
}
