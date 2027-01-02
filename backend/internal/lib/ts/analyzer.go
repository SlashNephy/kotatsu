package ts

import (
	"io"
	"maps"
	"slices"
	"sync"
	"time"
)

// Analyzer は、書き込まれる TS を流し読みし、PID ごとの統計と、PAT と PMT が表す番組の構成を記録する。
// インデックスの書き込み先を渡せば、MPEG-2 映像の I フレームの位置と PTS をインデックスに追記していく。
//
// 録画ファイルへの書き込みと並べて io.MultiWriter で使う。パケットの途中で区切られた書き込みも受け付ける。
// Write は 1 つの goroutine から呼ぶ。Stats は、Write と並行に別の goroutine から呼んでよい。
type Analyzer struct {
	mu sync.Mutex
	// offset は、これまでに受け取ったバイト数。
	offset int64
	// framer は、書き込みをパケットに切り分ける。同期している間は、次のパケットの先頭を確認しない。
	framer   packetFramer
	packets  int64
	pids     map[uint16]*pidState
	programs *programTable
	// eit は、EIT[p/f] で放送中とされた番組の音声の構成。
	eit *eitTable
	// sections は、PAT と PMT の PID ごとの、組み立て中のセクション。
	sections map[uint16]*sectionAssembler

	index *IndexWriter
	// indexErr は、インデックスの書き込みで起きたエラー。起きたら、それ以降はインデックスを書かない。
	// 録画の書き込みを止めないよう、Write からは返さない。
	indexErr error
	iframes  int64
	// video は、I フレームを探す映像の PID の状態。I フレームの探し方を知っている映像がまだ見つかっていなければ nil。
	video *iframeDetector
	// programsGeneration は、video を選んだときの番組の構成の世代。
	programsGeneration int
	// firstPTS は、最初に見つけた I フレームの PTS。まだなければ nil。
	firstPTS *int64
	// videoProbe は、映像の形式を読むために、シーケンスヘッダーか SPS を探す。読み終えたら nil にする。
	videoProbe *videoFormatProbe
	// videoFormat は、読んだ映像の形式 (#1310)。まだ読んでいなければ nil。
	videoFormat *VideoFormat
	// onTOT は、TDT か TOT を読んだときに呼ぶ (#1309)。nil なら TOT を読まない。
	onTOT func(time.Time)
	// pcrPID は、最初の映像の番組の PCR_PID。まだ分からないか、PCR がなければ NullPID。最初の I フレームを見つけた後は変えない。
	pcrPID uint16
	// pcr は、pcrPID で最後に読んだ PCR の基準部 (90 kHz)。まだ読んでいなければ noPCR。TOT を読むときだけ読む。
	pcr int64
	// clock は、最初に読めた TOT と PCR の組。まだなければ nil。
	clock *broadcastClock
	// cutoffPTS と beforeCutoff は、AnalyzerOptions.CutoffPTS と、そこに届いたときの PID ごとの統計。届いていなければ nil。
	cutoffPTS    *int64
	beforeCutoff []*PIDStats
	// lastPTS は、最後に見つけた I フレームの PTS。まだ見つかっていなければ nil。
	lastPTS *int64
	// onLogo は、CDT でロゴを読んだときに呼ぶ (#1308)。nil なら CDT を読まない。
	onLogo func(*Logo)
	onNIT  func(*NIT)
	onSDT  func(*SDT)
	// onBIT は、BIT を読んだときに呼ぶ (#2790)。nil なら BIT を読まない。
	onBIT func(*BIT)
	// onPresentFollowing は、EIT[p/f] (自 TS) のセクションを読んだときに呼ぶ (#2034)。nil なら呼ばない。
	onPresentFollowing func(*PresentFollowingSection)
}

// maxFirstFrameDistance は、最初の I フレームと TOT の間が、これより離れていれば、PCR が飛んだとみなす長さ。
const maxFirstFrameDistance = time.Minute

// broadcastClock は、TOT の時刻と、その TOT が届いた時点の PCR の基準部の組。
type broadcastClock struct {
	at  time.Time
	pcr int64
}

// timeOf は、PTS が pts のフレームを表示する放送時刻を返す。TOT から maxFirstFrameDistance より離れていれば false を返す。
func (c *broadcastClock) timeOf(pts int64) (time.Time, bool) {
	distance := time.Duration(PTSDiff(c.pcr, pts)) * time.Second / pcrBaseHz
	if distance.Abs() > maxFirstFrameDistance {
		return time.Time{}, false
	}

	return c.at.Add(distance), true
}

// AnalyzerOptions は Analyzer の設定。
type AnalyzerOptions struct {
	// Index はインデックスの書き込み先。nil ならインデックスを作らない。
	Index *IndexWriter
	// CutoffPTS は、PID ごとの統計を控えておく位置。PTS がこの値に届いた I フレームを見つけたときの統計を、
	// Stats.PIDsBeforeCutoff に返す。引き継ぎで重なった区間を、古いセグメントの集計から除くのに使う (#525)。nil なら控えない。
	CutoffPTS *int64
	// OnTOT は、TDT か TOT を読んだときに、放送の現在の時刻を受け取る (#1309)。Write の中で呼ぶので、すぐに返す。nil なら呼ばない。
	OnTOT func(time.Time)
	// OnLogo は、CDT でロゴを読んだときに、そのロゴを受け取る (#1308)。Write の中で呼ぶので、すぐに返す。nil なら呼ばない。
	OnLogo func(*Logo)
	// OnNIT と OnSDT は、NIT と SDT のセクションを読んだときに、それを受け取る (#1519)。actual と other の両方を渡す。
	// Write の中で呼ぶので、すぐに返す。nil なら呼ばない。
	OnNIT func(*NIT)
	OnSDT func(*SDT)
	// OnBIT は、BIT のセクションを読んだときに、それを受け取る (#2790)。Write の中で呼ぶので、すぐに返す。nil なら呼ばない。
	OnBIT func(*BIT)
	// OnPresentFollowing は、EIT[p/f] (自 TS) のセクションを読んだときに、そのサービスと番組の有無を受け取る (#2034)。
	// Write の中で呼ぶので、すぐに返す。nil なら呼ばない。
	OnPresentFollowing func(*PresentFollowingSection)
}

var _ io.Writer = new(Analyzer)

// pidState は、PID ごとの状態と統計。
type pidState struct {
	stats PIDStats
	// lastCC は、最後にペイロードを持っていたパケットの continuity_counter。まだなければ -1。
	lastCC int
	// duplicated は、直前のパケットが重複 (同じ continuity_counter の再送) だったかどうか。重複は 1 回だけ許される。
	duplicated bool
}

// PIDStats は、PID ごとの統計。
type PIDStats struct {
	PID     uint16
	Packets int64
	// Drops は、continuity_counter が不連続になった回数。抜けたパケットの数ではない。
	// 連続した 10 パケットが抜けても 1 回と数える。
	Drops int64
	// Errors は、transport_error_indicator が立っていたパケットの数。
	Errors int64
	// Scrambled は、transport_scrambling_control が 0 以外だったパケットの数。
	Scrambled int64
	// Payloads は、ペイロードを持ち、transport_error_indicator が立っておらず、ヘッダーを読めたパケットの数 (#1517)。
	// スクランブルされたままかを決める割合の分母にする。ペイロードのないパケットはスクランブルの対象にならず、誤りのあるパケットはヘッダーを信用できないからである。
	Payloads int64
	// ScrambledPayloads は、Payloads のうち、transport_scrambling_control が 0 以外だったパケットの数 (#1517)。
	ScrambledPayloads int64
}

// Stats は、解析した TS 全体の統計。
type Stats struct {
	// Bytes は、受け取ったバイト数。
	Bytes   int64
	Packets int64
	// SyncLosses は、パケットの先頭に sync byte がなく、次の sync byte を探し直した回数。
	SyncLosses int64
	// PIDs は、PID の昇順に並べた統計。null パケットの PID は含めない。
	PIDs []*PIDStats
	// Programs は、最後に読んだ PAT と PMT が表す番組の構成。program_number の昇順に並べる。
	Programs []*Program
	// TransportStreamID は、最後に読んだ PAT の transport_stream_id (#830)。まだ読んでいなければ nil。
	TransportStreamID *uint16
	// IFrames は、見つけた I フレームの数。
	IFrames int64
	// IndexError は、インデックスの書き込みで起きたエラー。起きていなければ nil。
	IndexError error
	// Events は、EIT[p/f] で放送中とされた番組と、その音声の構成。サービス ID、eventId の順に並べる。
	Events []*EventAudio
	// FirstPTS は、最初に見つけた I フレームの PTS。見つからなければ nil。
	FirstPTS *int64
	// FirstFrameAt は、最初に見つけた I フレームを表示する放送時刻。TOT の時刻を、TOT が届いた時点の PCR と FirstPTS の差だけずらして求める。
	// OnTOT を渡していないか、TOT、PCR、I フレームのどれかを読めないか、PCR が飛んでいれば nil。
	FirstFrameAt *time.Time
	// PIDsBeforeCutoff は、AnalyzerOptions.CutoffPTS に届いたときの、PID ごとの統計。届かなければ nil。
	PIDsBeforeCutoff []*PIDStats
	// Video は、最初の映像のシーケンスヘッダーか SPS から読んだ映像の形式 (#1310)。読めなければ nil。
	Video *VideoFormat
}

// NewAnalyzer は Analyzer を作る。opts は nil でもよい。
func NewAnalyzer(opts *AnalyzerOptions) *Analyzer {
	var index *IndexWriter
	var cutoff *int64
	var onTOT func(time.Time)
	var onLogo func(*Logo)
	var onNIT func(*NIT)
	var onSDT func(*SDT)
	var onBIT func(*BIT)
	var onPresentFollowing func(*PresentFollowingSection)
	if opts != nil {
		index, cutoff, onTOT, onLogo, onNIT, onSDT = opts.Index, opts.CutoffPTS, opts.OnTOT, opts.OnLogo, opts.OnNIT, opts.OnSDT
		onBIT, onPresentFollowing = opts.OnBIT, opts.OnPresentFollowing
	}

	return &Analyzer{
		mu:       sync.Mutex{},
		offset:   0,
		framer:   newPacketFramer(false, true),
		packets:  0,
		pids:     map[uint16]*pidState{},
		programs: newProgramTable(),
		sections: map[uint16]*sectionAssembler{},
		eit:      newEITTable(),

		index:              index,
		indexErr:           nil,
		iframes:            0,
		video:              nil,
		programsGeneration: -1,
		firstPTS:           nil,
		videoProbe:         nil,
		videoFormat:        nil,
		onTOT:              onTOT,
		pcrPID:             NullPID,
		pcr:                noPCR,
		clock:              nil,
		cutoffPTS:          cutoff,
		beforeCutoff:       nil,
		lastPTS:            nil,
		onLogo:             onLogo,
		onNIT:              onNIT,
		onSDT:              onSDT,
		onBIT:              onBIT,
		onPresentFollowing: onPresentFollowing,
	}
}

// Write は p を解析する。エラーは返さない。
func (a *Analyzer) Write(p []byte) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	base := a.offset
	a.offset += int64(len(p))
	a.framer.feed(p, base, func(b []byte, offset int64) bool {
		a.handle(b, offset)

		return false
	})

	return len(p), nil
}

// Stats は、ここまでの統計を返す。
func (a *Analyzer) Stats() *Stats {
	a.mu.Lock()
	defer a.mu.Unlock()

	return &Stats{
		Bytes:      a.offset,
		Packets:    a.packets,
		SyncLosses: a.framer.syncLosses,
		PIDs:       a.pidStats(),
		Programs:   a.programs.snapshot(),

		TransportStreamID: a.programs.transportStreamID,
		IFrames:           a.iframes,
		IndexError:        a.indexErr,
		Events:            a.eit.snapshot(),

		FirstPTS:         a.firstPTS,
		FirstFrameAt:     a.firstFrameAt(),
		Video:            a.videoFormat,
		PIDsBeforeCutoff: a.beforeCutoff,
	}
}

// VideoFormat は、これまでに読んだ映像の形式を返す。まだ読んでいなければ nil を返す。Stats と違い、ほかの集計を作らない。
func (a *Analyzer) VideoFormat() *VideoFormat {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.videoFormat
}

// PresentFollowing は、これまでに読んだ EIT[p/f] (自 TS) が示す、サービス serviceID の放送中と次の番組を返す。
// まだ読んでいなければ nil を返す。書き込みと並行して呼べる。
func (a *Analyzer) PresentFollowing(serviceID uint16) *PresentFollowing {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.eit.presentFollowing(serviceID)
}

// EventInfo は、これまでに読んだ EIT[p/f] (自 TS) で、サービス serviceID の放送中か次の番組として最後に読んだ、
// 番組 eventID の情報を返す (#1500)。まだ読んでいなければ nil を返す。書き込みと並行して呼べる。
func (a *Analyzer) EventInfo(serviceID, eventID uint16) *EventInfo {
	a.mu.Lock()
	defer a.mu.Unlock()

	detail := a.eit.detail(serviceID, eventID)
	if detail == nil {
		return nil
	}

	return parseEventInfo(detail.descriptors)
}

// EventTime は、これまでに読んだ EIT[p/f] (自 TS) で、サービス serviceID の放送中か次の番組として最後に読んだ、
// 番組 eventID の開始と長さを返す (#1734)。まだ読んでいなければ nil を返す。書き込みと並行して呼べる。
func (a *Analyzer) EventTime(serviceID, eventID uint16) *EventTime {
	a.mu.Lock()
	defer a.mu.Unlock()

	detail := a.eit.detail(serviceID, eventID)
	if detail == nil {
		return nil
	}
	copied := *detail.time

	return &copied
}

// firstFrameAt は、最初に見つけた I フレームを表示する放送時刻を返す。分からなければ nil を返す。
func (a *Analyzer) firstFrameAt() *time.Time {
	if a.clock == nil || a.firstPTS == nil {
		return nil
	}
	at, ok := a.clock.timeOf(*a.firstPTS)
	if !ok {
		return nil
	}

	return &at
}

// pidStats は、PID ごとの統計を、PID の昇順にコピーして返す。
func (a *Analyzer) pidStats() []*PIDStats {
	pids := make([]*PIDStats, 0, len(a.pids))
	for _, pid := range slices.Sorted(maps.Keys(a.pids)) {
		copied := a.pids[pid].stats
		pids = append(pids, &copied)
	}

	return pids
}

// handle は 1 パケットを処理する。offset は、パケットの先頭の位置 (受け取ったバイト列の先頭からのバイト数)。
func (a *Analyzer) handle(b []byte, offset int64) {
	a.packets++
	pkt := parsePacket(b)
	if pkt.pid == NullPID {
		return
	}

	state := a.pids[pkt.pid]
	if state == nil {
		state = &pidState{
			stats:  PIDStats{PID: pkt.pid, Packets: 0, Drops: 0, Errors: 0, Scrambled: 0, Payloads: 0, ScrambledPayloads: 0},
			lastCC: -1, duplicated: false,
		}
		a.pids[pkt.pid] = state
	}
	state.stats.Packets++
	if pkt.transportError {
		// 誤りのあるパケットは、ヘッダーも信用できないので、continuity_counter も見ない。
		// 次のパケットを基準に数え直し、1 つの誤りをドロップとしても数えないようにする。
		state.stats.Errors++
		state.lastCC = -1
		a.discardPayload(pkt.pid)

		return
	}
	if pkt.malformed {
		// アダプテーションフィールドの長さが壊れていて、ペイロードの位置もフラグも分からない。
		// 誤りと同じく、次のパケットを基準に数え直す。
		state.lastCC = -1
		a.discardPayload(pkt.pid)

		return
	}
	a.observePCR(&pkt)
	if pkt.hasPayload {
		state.stats.Payloads++
		if pkt.scrambling != 0 {
			state.stats.ScrambledPayloads++
		}
	}
	result := state.checkContinuity(&pkt)
	if pkt.scrambling != 0 {
		// スクランブルされたペイロードは読めない。
		state.stats.Scrambled++
		a.discardPayload(pkt.pid)

		return
	}
	if pkt.payload == nil || result == continuityDuplicate {
		// 重複したパケットのペイロードは、直前のパケットで読んでいる。
		return
	}
	a.handlePSI(&pkt, result == continuityDropped)
	a.handleVideo(&pkt, offset, result == continuityDropped)
}

// observePCR は、最初の映像の番組の PCR を控える。TOT と組にするので、TOT を読まないなら控えない。
func (a *Analyzer) observePCR(pkt *packet) {
	if a.onTOT != nil && pkt.pcr != noPCR && pkt.pid == a.pcrPID {
		a.pcr = pkt.pcr / 300
	}
}

// followPCRPID は、番組の構成が変わったときに、読む PCR の PID を、最初の映像の番組のものに合わせる。
// PMT は番組の順に届くとは限らない。PID が変われば、別の番組の PCR から作った組を、I フレームの PTS と比較しないように破棄する。
// 最初の I フレームを見つけた後は、その番組の PCR を読み続ける。
func (a *Analyzer) followPCRPID() {
	if a.firstPTS != nil {
		return
	}
	pid := uint16(NullPID)
	if program := a.programs.firstVideoProgram(); program != nil {
		pid = program.PCRPID
	}
	if pid != a.pcrPID {
		a.pcrPID, a.pcr, a.clock = pid, noPCR, nil
	}
}

// discardPayload は、ペイロードを読めなかった PID の、組み立て中のセクション、I フレームの探索、映像の形式の探索を破棄する。
// 欠けたペイロードをまたいでつなぐと、壊れたセクションや誤った映像の形式を読んだり、別の PES の位置をインデックスに書いたりしてしまうからである。
func (a *Analyzer) discardPayload(pid uint16) {
	if assembler := a.sections[pid]; assembler != nil {
		assembler.reset()
	}
	if a.video != nil && a.video.pid == pid {
		a.resetVideo()
	}
}

// handleVideo は、映像のパケットから I フレームを探し、見つけたらインデックスに追記する。
func (a *Analyzer) handleVideo(pkt *packet, offset int64, dropped bool) {
	if a.programsGeneration != a.programs.generation {
		a.programsGeneration = a.programs.generation
		a.followPCRPID()
		video, ok := a.programs.firstVideo()
		switch {
		case !ok:
			a.video = nil
		case a.video == nil || a.video.pid != video.PID || a.video.streamType != video.StreamType:
			a.video = newIFrameDetector(video.PID, video.StreamType)
			// I フレームを探せない符号化方式の映像 (newIFrameDetector が nil を返す) では、形式も読まない。
			if a.video != nil && a.videoFormat == nil {
				a.videoProbe = newVideoFormatProbe(a.video.codec)
			}
		}
	}
	if a.video == nil || a.video.pid != pkt.pid {
		return
	}
	if dropped {
		a.resetVideo()
	}
	a.probeVideoFormat(pkt)

	entry, ok := a.video.feed(pkt, offset)
	if !ok {
		return
	}
	a.iframes++
	if a.firstPTS == nil {
		a.firstPTS = new(entry.PTS)
	}
	if a.beforeCutoff == nil && a.reachedCutoff(entry.PTS) {
		a.beforeCutoff = a.pidStats()
	}
	a.lastPTS = new(entry.PTS)
	if a.index != nil && a.indexErr == nil {
		a.indexErr = a.index.Append(entry)
	}
}

// reachedCutoff は、PTS が pts の I フレームで、cutoffPTS に届いたかを返す。
// pts が cutoffPTS と同じか、前の I フレームから pts まで進む間に cutoffPTS を過ぎたら、届いたとする。
// cutoffPTS と pts の差の符号だけで決めると、差が半周 (約 13 時間 15 分) を超えるセグメントで、最初の I フレームから届いたことになる (#2318 と同じ)。
// 最初の I フレームには前の I フレームがないので、cutoffPTS を過ぎてから MaxKeyframeInterval より短ければ届いたとする。
func (a *Analyzer) reachedCutoff(pts int64) bool {
	if a.cutoffPTS == nil {
		return false
	}
	step := int64(MaxKeyframeInterval/time.Second) * PTSClock
	if a.lastPTS != nil {
		step = PTSDiff(*a.lastPTS, pts)
	}
	passed := PTSDiff(*a.cutoffPTS, pts)

	return passed == 0 || (passed > 0 && passed < step)
}

// resetVideo は、I フレームと映像の形式の、探索の途中の状態を破棄する。映像のパケットが欠けたときに呼ぶ。
func (a *Analyzer) resetVideo() {
	a.video.reset()
	if a.videoProbe != nil {
		a.videoProbe.reset()
	}
}

// probeVideoFormat は、映像のパケットから映像の形式を探し、読み終えたら保持する (#1310)。
func (a *Analyzer) probeVideoFormat(pkt *packet) {
	if a.videoProbe == nil {
		return
	}
	a.videoProbe.feed(pkt)
	if a.videoProbe.format != nil {
		a.videoFormat = a.videoProbe.format
		a.videoProbe = nil
	}
}

// handlePSI は、PAT、PMT、EIT と、OnTOT があれば TOT、OnLogo があれば CDT、OnNIT があれば NIT、OnSDT があれば SDT、
// OnBIT があれば BIT のパケットからセクションを組み立てて読む。
func (a *Analyzer) handlePSI(pkt *packet, dropped bool) {
	pid := pkt.pid
	if !a.readsPSI(pid) {
		return
	}

	assembler := a.sections[pid]
	if assembler == nil {
		assembler = newSectionAssembler()
		a.sections[pid] = assembler
	}
	if dropped {
		// 途中のパケットが欠けたセクションは、組み立てても CRC で弾かれるので、破棄して次の始まりを待つ。
		assembler.reset()
	}
	assembler.feed(pkt.payloadUnitStart, pkt.payload, func(section []byte) {
		a.handleSection(pid, section)
	})
}

// readsPSI は、pid のセクションを組み立てて読むかどうかを返す。受け取る先がないテーブルは、組み立てない。
func (a *Analyzer) readsPSI(pid uint16) bool {
	switch pid {
	case patPID, eitPID:
		return true
	case totPID:
		return a.onTOT != nil
	case cdtPID:
		return a.onLogo != nil
	case nitPID:
		return a.onNIT != nil
	case sdtPID:
		return a.onSDT != nil
	case bitPID:
		return a.onBIT != nil
	default:
		return a.programs.isPMTPID(pid)
	}
}

// handleSection は、pid で組み立てたセクションを読む。
func (a *Analyzer) handleSection(pid uint16, section []byte) {
	switch pid {
	case patPID:
		a.programs.handlePAT(section)
	case eitPID:
		a.eit.handle(section)
		if a.onPresentFollowing != nil {
			if pf, ok := parsePresentFollowingSection(section); ok {
				a.onPresentFollowing(pf)
			}
		}
	case totPID:
		if at, ok := parseTOT(section); ok {
			if a.clock == nil && a.pcr != noPCR {
				a.clock = &broadcastClock{at: at, pcr: a.pcr}
			}
			a.onTOT(at)
		}
	case cdtPID:
		if logo, ok := parseCDTLogo(section); ok {
			a.onLogo(logo)
		}
	case nitPID:
		if nit, ok := parseNIT(section); ok {
			a.onNIT(nit)
		}
	case sdtPID:
		// SDT の PID は、BAT も運ぶ。BAT は parseSDT が破棄する。
		if sdt, ok := parseSDT(section); ok {
			a.onSDT(sdt)
		}
	case bitPID:
		if bit, ok := parseBIT(section); ok {
			a.onBIT(bit)
		}
	default:
		// PMT から外れた ES と、加わった ES は、continuity_counter を数え直す。
		// 放送局は、番組の境目で解説放送の音声などを PMT から外し、戻すときに continuity_counter を 0 から始め直す。
		// discontinuity_indicator は立たないが、パケットは欠けていないので、ドロップと数えない。
		// CA 記述子が指す ECM も、番組の境目で外れて送られなくなり、戻るときに continuity_counter を振り直すので、同じく数え直す。
		for _, changed := range a.programs.handlePMT(pid, section) {
			if state := a.pids[changed]; state != nil {
				state.lastCC = -1
				state.duplicated = false
			}
		}
	}
}

// continuity は、continuity_counter を確認した結果。
type continuity int

const (
	// continuityOK は、連続しているか、確認しようがない (最初のパケット、ペイロードがない、意図的な不連続) ことを表す。
	continuityOK continuity = iota
	// continuityDuplicate は、直前のパケットの再送であることを表す。ペイロードは二重に読んではいけない。
	continuityDuplicate
	// continuityDropped は、パケットが欠けたことを表す。
	continuityDropped
)

// checkContinuity は、continuity_counter の不連続を数える。
//
//   - ペイロードを持たないパケットでは continuity_counter は増えないので、見ない
//   - discontinuity_indicator が立っていれば、不連続は意図的なので数えない。
//     ペイロードを持たないパケットで立っていれば、次のパケットを基準に数え直す
//   - 同じ値の再送 (重複) は 1 回だけ許す
func (s *pidState) checkContinuity(pkt *packet) continuity {
	if !pkt.hasPayload {
		if pkt.discontinuity {
			s.lastCC = -1
		}

		return continuityOK
	}
	cc := int(pkt.continuityCounter)
	defer func() { s.lastCC = cc }()

	if s.lastCC < 0 || pkt.discontinuity {
		s.duplicated = false

		return continuityOK
	}
	if cc == s.lastCC && !s.duplicated {
		s.duplicated = true

		return continuityDuplicate
	}
	s.duplicated = false
	if cc != (s.lastCC+1)&0x0F {
		s.stats.Drops++

		return continuityDropped
	}

	return continuityOK
}
