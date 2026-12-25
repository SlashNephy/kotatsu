package ts

import "io"

// CM の区間を見分ける手掛かりのうち、TS の中にあるもの (#479)。
//
// CueScanner は、1 つのサービスについて、映像の最初と最後の時刻と、音声の構成が変わった時刻を集める。
// CM と本編の境目では、5.1ch とステレオや、デュアルモノとステレオのように、音声の構成が変わることがある。
// 映像と音声をデコードせずに分かる。
//
// 字幕の本文の有無は、手掛かりにしない。字幕の付いた CM が多く、本文が届いたことで本編とみなすと、CM の区間が途切れるため。

const (
	// adtsChannelUnknown は、ADTS のヘッダーを読めていないときの channel_configuration。
	adtsChannelUnknown = -1
	// stableAudioPES は、channel_configuration が変わったとみなすまでに、新しい値が続く PES の数。
	// PES の始まりが ADTS のフレームの始まりとそろっていないと、たまたま同期語に見えるバイトを読み違えるため。
	stableAudioPES = 10
	// maxVideoDisorder は、映像の PES の PTS が飛んだとみなさない差の上限 (ティック)。PES は表示の順に並ばないので、PTS は少し戻る。
	// 並べ替えは I フレームの間隔 (0.5 秒ほど) に収まるので、それより長くとる。
	maxVideoDisorder = PTSClock
	// stableVideoPES は、映像の PES の PTS が飛んだとみなすまでに、飛んだ先で続く PES の数。
	// 受信の乱れで壊れた PTS は、いくつか続いても値がそろわないので、途切れて飛んだ PTS と見分けられる。
	stableVideoPES = 10
)

// VideoRewind は、映像の PTS が戻った所。録画が途切れた間に放送局の PTS が戻ると、つないだファイルの途中にできる (設計書 5.4)。
type VideoRewind struct {
	// Packet は、戻った後の最初の映像の PES が始まるパケットの番号。CaptionScanner の Caption.Packet と同じく、TS の先頭から数える。
	Packet int64
	// BeforePacket は、戻る前の最後の映像の PES が始まるパケットの番号。この番号から Packet までに届いた字幕は、番号だけでは戻る前と後のどちらか分からない。
	BeforePacket int64
	// Before と After は、戻る前の最後の映像の PES と、戻った後の最初の映像の PES の PTS。
	Before int64
	After  int64
}

// videoRun は、PTS が飛ばずに続く映像の PES の並び。
type videoRun struct {
	// packet と lastPacket は、最初と最後の PES が始まるパケットの番号。first と last は、その PTS。
	packet, lastPacket int64
	first, last        int64
	// count は、PES の数。
	count int
}

// distance は、最後の PES の PTS と pts の差の大きさを返す。
func (r *videoRun) distance(pts int64) int64 {
	d := PTSDiff(r.last, pts)

	return max(d, -d)
}

// Cues は、CueScanner が集めた手掛かり。時刻はすべて PTS (90 kHz、33 ビット) のまま持つ。
type Cues struct {
	// FirstVideoPTS と LastVideoPTS は、サービスの映像の、最初と最後の PES の PTS。映像がなければ nil。
	FirstVideoPTS *int64
	LastVideoPTS  *int64
	// VideoTicks は、FirstVideoPTS から LastVideoPTS までのティックの数。PES ごとに前の PES の PTS との差を足して数えるので、
	// 録画が PTS の半周 (約 13 時間 15 分) より長くても、負の側に回り込まない (#2318)。
	VideoTicks int64
	// FirstKeyframePTS は、サービスの映像の、最初の I フレームの PES の PTS。見つからなければ nil。
	// 録画のインデックス (Splitter) と同じ探し方なので、再生の時間の 0 (インデックスの最初の I フレーム) と同じ所になる (#1811)。
	// 録画の先頭の、最初の I フレームより前の PES は、デコードできず、再生にも入らない。
	FirstKeyframePTS *int64
	// FirstAudioPTS は、サービスの最初の音声の、最初の PES の PTS。音声がなければ nil。
	// 音声から作った字幕 (#1682) の時刻を、再生の時間 (FirstKeyframePTS を 0 にしたもの) にそろえるのに使う。
	FirstAudioPTS *int64
	// AudioChanges は、音声の構成 (音声のストリームの数か、最初の音声の channel_configuration) が変わった PTS。
	// 録画の始まりで構成を初めて知ったときは含めない。
	AudioChanges []int64
	// VideoRewinds は、サービスの映像の PTS が maxVideoDisorder を超えて戻った所を、届いた順に並べたもの。
	// 壊れた PTS、一時だけ飛んで元の続きに戻った所、PTS の一周、最初の I フレームより前は含めない。
	VideoRewinds []VideoRewind
}

// CueScanner は、TS を流し読みして、サービスの Cues を集める。io.Writer として、ファイルを読む経路に挟んで使う。
type CueScanner struct {
	serviceID uint16
	programs  *programTable
	sections  map[uint16]*sectionAssembler
	// generation は、programs の世代のうち、ストリームの役割を決め直したもの。
	generation int
	videoPID   uint16
	// iframes は、サービスの映像から、最初の I フレームを探す。I フレームの探し方を知らない映像なら nil。
	iframes    *iframeDetector
	audioPID   uint16
	audioCount int
	// channels は、最初の音声の、続けて読めた ADTS の channel_configuration。
	channels int
	// pending は、channels と違う値を読み始めた PES の PTS と、その値、続いた PES の数。
	pendingPTS      int64
	pendingChannels int
	pendingCount    int
	// layoutKnown は、音声の構成を一度でも読んだかどうか。初めて読んだときは、変わったとみなさない。
	layoutKnown bool
	// layoutChanged は、PMT で音声の構成が変わり、次の音声の PTS で変わった時刻を記録するのを待っていること。
	layoutChanged bool
	// packets は、読んだパケットの数。firstKeyframePacket は、最初の I フレームを見つけたパケットの番号。まだなければ 0。
	packets             int64
	firstKeyframePacket int64
	// videoRuns は、映像の PES の並びを、PTS が飛んだ所で分けたもの。videoCandidate は、飛んだ先で続くかを確認している並び。なければ count が 0。
	videoRuns      []videoRun
	videoCandidate videoRun
	carry          [PacketSize]byte
	carryLen       int
	cues           Cues
}

// NewCueScanner は、サービス serviceID (program_number) の手掛かりを集める CueScanner を返す。
// serviceID が 0 か、PAT にないときは、映像のある番組のうち program_number が最も小さいものを読む。
// 録画は録画したサービスだけの TS なので、FFmpeg が読む最初の映像と音声 (0:v:0、0:a:0) と同じものになる。
func NewCueScanner(serviceID uint16) *CueScanner {
	return &CueScanner{
		serviceID: serviceID, programs: newProgramTable(), sections: map[uint16]*sectionAssembler{},
		generation: -1, videoPID: NullPID, iframes: nil, audioPID: NullPID, audioCount: 0,
		channels: adtsChannelUnknown, pendingPTS: noPTS, pendingChannels: adtsChannelUnknown, pendingCount: 0,
		layoutKnown: false, layoutChanged: false, packets: 0, firstKeyframePacket: 0, videoRuns: []videoRun{},
		videoCandidate: videoRun{packet: 0, lastPacket: 0, first: 0, last: 0, count: 0},
		carry:          [PacketSize]byte{}, carryLen: 0,
		cues: Cues{FirstVideoPTS: nil, LastVideoPTS: nil, VideoTicks: 0, FirstKeyframePTS: nil, FirstAudioPTS: nil, AudioChanges: []int64{}, VideoRewinds: []VideoRewind{}},
	}
}

var _ io.Writer = new(CueScanner)

// Write は、TS を読む。パケットの区切りは、書き込みの区切りとそろっていなくてよい。同期を失ったら、次の sync byte まで読み飛ばす。
func (s *CueScanner) Write(p []byte) (int, error) {
	n := len(p)
	if s.carryLen > 0 {
		copied := copy(s.carry[s.carryLen:], p)
		s.carryLen += copied
		p = p[copied:]
		if s.carryLen < PacketSize {
			return n, nil
		}
		s.handle(s.carry[:])
		s.carryLen = 0
	}
	for len(p) > 0 {
		if p[0] != syncByte {
			p = p[1:]

			continue
		}
		if len(p) < PacketSize {
			s.carryLen = copy(s.carry[:], p)

			break
		}
		s.handle(p[:PacketSize])
		p = p[PacketSize:]
	}

	return n, nil
}

// Cues は、ここまでに集めた手掛かりを返す。
func (s *CueScanner) Cues() *Cues {
	s.cues.VideoRewinds = s.videoRewinds()

	return &s.cues
}

// videoRewinds は、映像の並びの境目のうち、PTS が戻った所を返す。
func (s *CueScanner) videoRewinds() []VideoRewind {
	rewinds := []VideoRewind{}
	for i := 1; i < len(s.videoRuns); i++ {
		before, run := &s.videoRuns[i-1], &s.videoRuns[i]
		if run.packet > s.firstKeyframePacket && PTSDiff(before.last, run.first) < 0 {
			rewinds = append(rewinds, VideoRewind{Packet: run.packet, BeforePacket: before.lastPacket, Before: before.last, After: run.first})
		}
	}

	return rewinds
}

// trackVideo は、映像の PES の PTS を並びに足す。最後の並びから maxVideoDisorder を超えて飛んだ PES は、新しい並びの候補にする。
// 候補が stableVideoPES 個続いたら並びに加え、続かなければ PTS が壊れていただけとみなして破棄する。
func (s *CueScanner) trackVideo(pts int64) {
	var run *videoRun
	nearest := int64(maxVideoDisorder)
	if n := len(s.videoRuns); n > 0 && s.videoRuns[n-1].distance(pts) <= nearest {
		run = &s.videoRuns[n-1]
		nearest = run.distance(pts)
	}
	// 少しだけ戻ったときは、最後の並びと候補のどちらの続きにも見えるので、近いほうの続きとする。
	candidate := &s.videoCandidate
	if candidate.count > 0 && candidate.distance(pts) <= nearest {
		run = candidate
	}
	switch run {
	case candidate:
	case nil:
		*candidate = videoRun{packet: s.packets, lastPacket: s.packets, first: pts, last: pts, count: 0}
		run = candidate
	default:
		candidate.count = 0
	}
	run.lastPacket, run.last = s.packets, pts
	run.count++
	if run == candidate && candidate.count == stableVideoPES {
		s.addVideoRun(*candidate)
		candidate.count = 0
	}
}

// addVideoRun は、映像の PES の並び run を足す。run が、1 つ前の並びから最後の並びの長さだけ進んだ所から始まるなら、
// 最後の並びの PTS が壊れていただけなので、最後の並びを破棄して 1 つ前の並びの続きにする。
func (s *CueScanner) addVideoRun(run videoRun) {
	if n := len(s.videoRuns); n > 1 {
		previous, last := &s.videoRuns[n-2], &s.videoRuns[n-1]
		if d := PTSDiff(previous.last, run.first) - PTSDiff(last.first, last.last); max(d, -d) <= maxVideoDisorder {
			previous.lastPacket, previous.last = run.lastPacket, run.last
			s.videoRuns = s.videoRuns[:n-1]

			return
		}
	}
	s.videoRuns = append(s.videoRuns, run)
}

func (s *CueScanner) handle(b []byte) {
	s.packets++
	pkt := parsePacket(b)
	if pkt.malformed || pkt.transportError || pkt.scrambling != 0 || pkt.payload == nil {
		return
	}
	if pkt.pid == patPID || s.programs.isPMTPID(pkt.pid) {
		s.handlePSI(&pkt)

		return
	}
	if pkt.pid == s.videoPID && s.iframes != nil && s.cues.FirstKeyframePTS == nil {
		if entry, ok := s.iframes.feed(&pkt, 0); ok {
			s.cues.FirstKeyframePTS = new(entry.PTS)
			s.firstKeyframePacket = s.packets
		}
	}
	if !pkt.payloadUnitStart {
		return
	}
	switch pkt.pid {
	case NullPID:
	case s.videoPID:
		if _, pts, ok := parsePESHeader(pkt.payload); ok && pts != noPTS {
			if s.cues.FirstVideoPTS == nil {
				s.cues.FirstVideoPTS = new(pts)
			} else {
				s.cues.VideoTicks += PTSDiff(*s.cues.LastVideoPTS, pts)
			}
			s.cues.LastVideoPTS = new(pts)
			s.trackVideo(pts)
		}
	case s.audioPID:
		s.handleAudio(&pkt)
	}
}

func (s *CueScanner) handlePSI(pkt *packet) {
	assembler := s.sections[pkt.pid]
	if assembler == nil {
		assembler = newSectionAssembler()
		s.sections[pkt.pid] = assembler
	}
	assembler.feed(pkt.payloadUnitStart, pkt.payload, func(section []byte) {
		if pkt.pid == patPID {
			s.programs.handlePAT(section)
		} else {
			s.programs.handlePMT(pkt.pid, section)
		}
	})
	if s.generation != s.programs.generation {
		s.generation = s.programs.generation
		s.assign()
	}
}

// assign は、PMT から、サービスの映像と最初の音声の PID を決め直す。音声のストリームの数が変わったら、構成が変わったとみなす。
func (s *CueScanner) assign() {
	program := s.programs.programs[s.serviceID]
	if program == nil {
		program = s.programs.firstVideoProgram()
	}
	if program == nil {
		return
	}
	s.videoPID, s.audioPID = NullPID, NullPID
	audios := 0
	for _, stream := range program.Streams {
		switch {
		case stream.Kind == StreamKindVideo && s.videoPID == NullPID:
			s.videoPID = stream.PID
			if s.iframes == nil || s.iframes.pid != stream.PID || s.iframes.streamType != stream.StreamType {
				s.iframes = newIFrameDetector(stream.PID, stream.StreamType)
			}
		case stream.Kind == StreamKindAudio:
			if s.audioPID == NullPID {
				s.audioPID = stream.PID
			}
			audios++
		}
	}
	if s.audioCount != 0 && audios != s.audioCount {
		s.layoutChanged = true
	}
	s.audioCount = audios
}

// handleAudio は、最初の音声の PES の始まりで、ADTS の channel_configuration を読み、構成が変わった時刻を記録する。
// 新しい値が stableAudioPES 個の PES で続いたら、続き始めた PES の PTS で変わったとみなす。
func (s *CueScanner) handleAudio(pkt *packet) {
	data, pts, ok := parsePESHeader(pkt.payload)
	if !ok || pts == noPTS {
		return
	}
	if s.cues.FirstAudioPTS == nil {
		s.cues.FirstAudioPTS = new(pts)
	}
	channels := adtsChannels(data)
	if channels == adtsChannelUnknown {
		return
	}
	if channels == s.channels && !s.layoutChanged {
		s.pendingCount = 0

		return
	}
	if s.pendingCount == 0 || channels != s.pendingChannels {
		s.pendingPTS, s.pendingChannels, s.pendingCount = pts, channels, 0
	}
	s.pendingCount++
	if s.pendingCount < stableAudioPES {
		return
	}
	if s.layoutKnown {
		s.cues.AudioChanges = append(s.cues.AudioChanges, s.pendingPTS)
	}
	s.channels, s.layoutKnown, s.layoutChanged, s.pendingCount = channels, true, false, 0
}

// adtsChannels は、ES の先頭の ADTS のヘッダーから channel_configuration を読む。ADTS で始まっていなければ adtsChannelUnknown を返す。
// ARIB のデュアルモノは channel_configuration が 0 (プログラムコンフィギュレーションエレメントで示す) になるので、ステレオと見分けられる。
func adtsChannels(data []byte) int {
	// 同期語 (12 ビット) と、0 に決まっている layer (2 ビット) を確認する。
	if len(data) < 4 || data[0] != 0xFF || data[1]&0xF6 != 0xF0 {
		return adtsChannelUnknown
	}

	return int(data[2]&0x01)<<2 | int(data[3]>>6)
}
