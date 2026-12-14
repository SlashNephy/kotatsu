package ts

import (
	"cmp"
	"maps"
	"slices"
)

//go:generate go tool go-enum --values --nocomments

// StreamKind は、エレメンタリーストリームの大まかな種類。
//
// ENUM(
// video
// audio
// other // 字幕、データ放送、その他のストリーム。
// )
type StreamKind string

// stream_type の値 (ISO/IEC 13818-1、ARIB STD-B10)。
const (
	streamTypeMPEG1Video = 0x01
	streamTypeMPEG2Video = 0x02
	streamTypeMPEG1Audio = 0x03
	streamTypeMPEG2Audio = 0x04
	streamTypeAACADTS    = 0x0F
	streamTypeAACLATM    = 0x11
	streamTypeH264       = 0x1B
	streamTypeHEVC       = 0x24
)

// Program は、PMT が表す番組 (サービス) の構成。
type Program struct {
	// Number は program_number。ARIB ではサービス ID と同じ値になる。
	Number uint16
	PMTPID uint16
	PCRPID uint16
	// Version は PMT の version_number。構成が変わると増える。
	Version uint8
	// Streams は、PMT に書かれた順のエレメンタリーストリーム。
	Streams []*Stream
	// ECMPIDs は、PMT の CA 記述子 (program_info と ES_info) が指す ECM の PID。昇順で、重なりを除く。
	// ECM は ES としては PMT に載らないが、番組の境目で CA 記述子が外れて送られなくなり、戻るときに continuity_counter を振り直す。
	ECMPIDs []uint16
	// CAs は、PMT の CA 記述子 (program_info と ES_info) の CA_system_id と CA_PID の組 (#2790)。CA_PID、CA_system_id の昇順で、重なりを除く。
	CAs []CA
}

// CA は、CA 記述子の CA_system_id と CA_PID の組。
type CA struct {
	SystemID uint16
	PID      uint16
}

// Stream はエレメンタリーストリーム。
type Stream struct {
	PID uint16
	// StreamType は stream_type。0x02 は MPEG-2 映像、0x1B は H.264、0x24 は HEVC、0x0F は AAC (ADTS) を表す。
	StreamType uint8
	Kind       StreamKind
	// ComponentTag は、ストリーム識別記述子の component_tag (#827)。EPG の映像と音声のコンポーネントと対応づける。
	// 記述子がなければ nil。
	ComponentTag *uint8
}

// descriptorTagStreamIdentifier は、ストリーム識別記述子 (stream_identifier_descriptor) の記述子タグ。
const descriptorTagStreamIdentifier = 0x52

// descriptorTagCA は、限定受信方式記述子 (CA_descriptor) の記述子タグ。
const descriptorTagCA = 0x09

// caPIDs は、記述子の並びから、CA 記述子の CA_system_id と CA_PID (ECM の PID) を集めて ecm に足す。
func caPIDs(descriptors []byte, ecm map[CA]bool) {
	for len(descriptors) >= 2 {
		tag, length := descriptors[0], int(descriptors[1])
		if 2+length > len(descriptors) {
			return
		}
		// CA_system_id (16 ビット) の後の 13 ビットが CA_PID。
		if tag == descriptorTagCA && length >= 4 {
			ecm[CA{SystemID: uint16(descriptors[2])<<8 | uint16(descriptors[3]), PID: uint16(descriptors[4]&0x1F)<<8 | uint16(descriptors[5])}] = true
		}
		descriptors = descriptors[2+length:]
	}
}

// componentTag は、PMT の ES_info の記述子の並びから、ストリーム識別記述子の component_tag を読む。なければ nil。
func componentTag(descriptors []byte) *uint8 {
	for len(descriptors) >= 2 {
		tag, length := descriptors[0], int(descriptors[1])
		if 2+length > len(descriptors) {
			return nil
		}
		if tag == descriptorTagStreamIdentifier && length >= 1 {
			return new(descriptors[2])
		}
		descriptors = descriptors[2+length:]
	}

	return nil
}

// streamKind は、stream_type から大まかな種類を決める。
func streamKind(streamType uint8) StreamKind {
	switch streamType {
	case streamTypeMPEG1Video, streamTypeMPEG2Video, streamTypeH264, streamTypeHEVC:
		return StreamKindVideo
	case streamTypeMPEG1Audio, streamTypeMPEG2Audio, streamTypeAACADTS, streamTypeAACLATM:
		return StreamKindAudio
	default:
		return StreamKindOther
	}
}

// programTable は、PAT と PMT から分かった番組の構成。
type programTable struct {
	// patVersion は、最後に読んだ PAT の version_number。まだ読んでいなければ -1。
	patVersion int
	// pmtPIDs は、program_number から PMT の PID への対応。program_number 0 (NIT) は含めない。maxPrograms までに抑える。
	pmtPIDs map[uint16]uint16
	// isPMT は、pmtPIDs にある PMT の PID の集合。パケットごとに見分けるので、PID (13 ビット) を添字にしたビットの並びにする。
	isPMT [pidCount / 64]uint64
	// programs は、program_number ごとの、最後に読んだ PMT の内容。
	programs map[uint16]*Program
	// generation は、PAT か PMT を読んで構成が変わるたびに増える。
	generation int
	// transportStreamID は、最後に読んだ PAT の transport_stream_id (#830)。まだ読んでいなければ nil。
	transportStreamID *uint16
}

// maxPrograms は、PAT から集める番組の数の上限 (#2373)。上限に達した後は、新しい番組を足さない。
// 細工したファイルで番組を増やし、メモリと時間を使わせないためである。
const maxPrograms = 256

// pidCount は、PID (13 ビット) の取りうる値の数。
const pidCount = 1 << 13

func newProgramTable() *programTable {
	return &programTable{
		patVersion: -1, pmtPIDs: map[uint16]uint16{}, isPMT: [pidCount / 64]uint64{}, programs: map[uint16]*Program{}, generation: 0,
		transportStreamID: nil,
	}
}

// isPMTPID は、pid が PAT に書かれた PMT の PID かどうかを返す。
func (t *programTable) isPMTPID(pid uint16) bool {
	return pid < pidCount && t.isPMT[pid/64]&(1<<(pid%64)) != 0
}

// rebuildPMTPIDs は、pmtPIDs から PMT の PID の集合を作り直す。
func (t *programTable) rebuildPMTPIDs() {
	clear(t.isPMT[:])
	for _, pid := range t.pmtPIDs {
		t.isPMT[pid/64] |= 1 << (pid % 64)
	}
}

// handlePAT は PAT のセクションを読む。バージョンが変わったら、PAT から消えた番組の構成も破棄する。
func (t *programTable) handlePAT(section []byte) {
	header := parseSectionHeader(section)
	if header == nil || header.tableID != tableIDPAT || !header.currentNext {
		return
	}
	t.transportStreamID = new(header.tableIDExtension)
	// PAT は 100 ミリ秒ほどの間隔で同じ内容が繰り返し届くので、構成が変わったときだけ世代を進める。
	changed := false
	if int(header.version) != t.patVersion {
		t.patVersion = int(header.version)
		clear(t.pmtPIDs)
		changed = true
	}

	for entry := header.body; len(entry) >= 4; entry = entry[4:] {
		number := uint16(entry[0])<<8 | uint16(entry[1])
		pid := uint16(entry[2]&0x1F)<<8 | uint16(entry[3])
		if number == 0 {
			continue
		}
		current, ok := t.pmtPIDs[number]
		if !ok && len(t.pmtPIDs) >= maxPrograms {
			continue
		}
		if !ok || current != pid {
			t.pmtPIDs[number] = pid
			changed = true
		}
	}
	maps.DeleteFunc(t.programs, func(number uint16, _ *Program) bool {
		_, ok := t.pmtPIDs[number]

		return !ok
	})
	if changed {
		t.rebuildPMTPIDs()
		t.generation++
	}
}

// handlePMT は PMT のセクションを読む。
// 前に読んだ同じ番組の PMT と比較して、外れた ES と加わった ES の PID と、CA 記述子から外れた ECM と加わった ECM の PID を返す。
// 最初に読んだ PMT では空を返す。
func (t *programTable) handlePMT(pid uint16, section []byte) []uint16 {
	header := parseSectionHeader(section)
	if header == nil || header.tableID != tableIDPMT || !header.currentNext || len(header.body) < 4 {
		return []uint16{}
	}
	number := header.tableIDExtension
	if t.pmtPIDs[number] != pid {
		return []uint16{}
	}
	// 同じ PID の同じバージョンは読み飛ばす。PAT で PID が移ったら、バージョンが同じでも内容が違いうるので読む (#1428)。
	previous := t.programs[number]
	if previous != nil && previous.Version == header.version && previous.PMTPID == pid {
		return []uint16{}
	}

	body := header.body
	program := &Program{
		Number:  number,
		PMTPID:  pid,
		PCRPID:  uint16(body[0]&0x1F)<<8 | uint16(body[1]),
		Version: header.version,
		Streams: []*Stream{},
		ECMPIDs: []uint16{},
		CAs:     []CA{},
	}
	programInfoLength := int(body[2]&0x0F)<<8 | int(body[3])
	if 4+programInfoLength > len(body) {
		return []uint16{}
	}
	ecm := map[CA]bool{}
	caPIDs(body[4:4+programInfoLength], ecm)
	for entry := body[4+programInfoLength:]; len(entry) >= 5; {
		streamType := entry[0]
		esInfoLength := int(entry[3]&0x0F)<<8 | int(entry[4])
		var tag *uint8
		if 5+esInfoLength <= len(entry) {
			tag = componentTag(entry[5 : 5+esInfoLength])
			caPIDs(entry[5:5+esInfoLength], ecm)
		}
		program.Streams = append(program.Streams, &Stream{
			PID:          uint16(entry[1]&0x1F)<<8 | uint16(entry[2]),
			StreamType:   streamType,
			Kind:         streamKind(streamType),
			ComponentTag: tag,
		})
		if 5+esInfoLength > len(entry) {
			break
		}
		entry = entry[5+esInfoLength:]
	}
	// slices.Sorted は、要素がなければ nil を返すので、ECM のない PMT では空のスライスのままにする。
	if len(ecm) > 0 {
		program.CAs = slices.SortedFunc(maps.Keys(ecm), func(a, b CA) int {
			return cmp.Or(cmp.Compare(a.PID, b.PID), cmp.Compare(a.SystemID, b.SystemID))
		})
		pids := map[uint16]bool{}
		for _, ca := range program.CAs {
			pids[ca.PID] = true
		}
		program.ECMPIDs = slices.Sorted(maps.Keys(pids))
	}
	t.programs[number] = program
	t.generation++

	return changedStreamPIDs(previous, program)
}

// changedStreamPIDs は、previous と current の一方にだけ載っている ES の PID と、CA 記述子が指す ECM の PID を、昇順に返す。
// previous が nil なら空を返す。
func changedStreamPIDs(previous, current *Program) []uint16 {
	if previous == nil {
		return []uint16{}
	}
	pids := map[uint16]int{}
	for _, s := range previous.Streams {
		pids[s.PID] |= 1
	}
	for _, pid := range previous.ECMPIDs {
		pids[pid] |= 1
	}
	for _, s := range current.Streams {
		pids[s.PID] |= 2
	}
	for _, pid := range current.ECMPIDs {
		pids[pid] |= 2
	}
	changed := []uint16{}
	for _, pid := range slices.Sorted(maps.Keys(pids)) {
		if pids[pid] != 3 {
			changed = append(changed, pid)
		}
	}

	return changed
}

// firstVideo は、program_number が最も小さい番組の、最初の映像のストリームを返す。
func (t *programTable) firstVideo() (*Stream, bool) {
	for _, number := range slices.Sorted(maps.Keys(t.programs)) {
		for _, s := range t.programs[number].Streams {
			if s.Kind == StreamKindVideo {
				return s, true
			}
		}
	}

	return nil, false
}

// firstVideoProgram は、映像のある番組のうち、program_number が最も小さいものを返す。なければ nil を返す。
func (t *programTable) firstVideoProgram() *Program {
	for _, number := range slices.Sorted(maps.Keys(t.programs)) {
		if slices.ContainsFunc(t.programs[number].Streams, func(s *Stream) bool { return s.Kind == StreamKindVideo }) {
			return t.programs[number]
		}
	}

	return nil
}

// snapshot は、番組の構成を program_number の昇順に並べて複製する。
func (t *programTable) snapshot() []*Program {
	programs := make([]*Program, 0, len(t.programs))
	for _, number := range slices.Sorted(maps.Keys(t.programs)) {
		p := *t.programs[number]
		streams := make([]*Stream, 0, len(p.Streams))
		for _, s := range p.Streams {
			copied := *s
			streams = append(streams, &copied)
		}
		p.Streams = streams
		programs = append(programs, &p)
	}

	return programs
}
