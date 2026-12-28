package ts

// PID の種類 (#473)。PMT に書かれたストリームは、映像、音声、そのほか。PSI と SI は、PAT、PMT、PMT の CA 記述子が指す ECM と、決まった PID のテーブル。
const (
	PIDKindVideo   = "video"
	PIDKindAudio   = "audio"
	PIDKindOther   = "other"
	PIDKindPSI     = "psi"
	PIDKindUnknown = "unknown"
)

// PID の役割 (#2789)。種類 (PIDKind*) より細かく、PID が何を運んでいるかを表す。映像と音声の ES には役割を付けない。
// PMT、ECM、PCR は PMT を読まないと決まらないので、解析のときに決めて記録する。決まった PID と ES の役割は、PID の番号と、
// stream_type と component_tag から決まるので、記録する前に録ったセグメントでも PIDRoleOf で決められる。
const (
	PIDRolePAT  = "pat"
	PIDRoleCAT  = "cat"
	PIDRoleNIT  = "nit"
	PIDRoleSDT  = "sdt"
	PIDRoleEIT  = "eit"
	PIDRoleRST  = "rst"
	PIDRoleTOT  = "tot"
	PIDRoleSDTT = "sdtt"
	PIDRoleBIT  = "bit"
	PIDRoleCDT  = "cdt"
	PIDRolePMT  = "pmt"
	PIDRoleECM  = "ecm"
	// PIDRolePCR は、映像や音声と別の PID で PCR だけを送る PID。
	PIDRolePCR = "pcr"
	// PIDRoleCaption は字幕、PIDRoleSuperimpose は文字スーパー、PIDRoleData はデータ放送 (データカルーセルとイベントメッセージ)。
	PIDRoleCaption     = "caption"
	PIDRoleSuperimpose = "superimpose"
	PIDRoleData        = "data"
)

// 文字スーパーの component_tag の範囲 (ARIB STD-B24 第 1 編 第 3 部)。字幕の 0x30〜0x37 に続く。
const (
	superimposeComponentTagFirst = 0x38
	superimposeComponentTagLast  = 0x3F
)

// PIDQuality は、PID ごとの品質の集計と、その PID の種類。録画のセグメントごとに JSON で記録する (#473)。
type PIDQuality struct {
	PID       uint16 `json:"pid"`
	Kind      string `json:"kind"`
	Packets   int64  `json:"packets"`
	Drops     int64  `json:"drops"`
	Errors    int64  `json:"errors"`
	Scrambled int64  `json:"scrambled"`
	// Payloads と ScrambledPayloads は、PIDStats の同じ名前の数 (#1517)。記録する前に録ったセグメントでは nil。
	Payloads          *int64 `json:"payloads,omitempty"`
	ScrambledPayloads *int64 `json:"scrambledPayloads,omitempty"`
	// StreamType は、PMT の stream_type (#827)。PMT に載っていない PID と、記録する前に録ったセグメントでは nil。
	StreamType *uint8 `json:"streamType,omitempty"`
	// ComponentTag は、ストリーム識別記述子の component_tag (#827)。記述子がなければ nil。
	ComponentTag *uint8 `json:"componentTag,omitempty"`
	// Role は、PID の役割 (PIDRole*、#2789)。役割のない PID (映像、音声、不明) と、記録する前に録ったセグメントでは空。
	Role string `json:"role,omitempty"`
}

// PIDQualities は、PID ごとの統計 pids に、stats の PMT と決まった PID から分かる種類と役割を添える。
// pids は、stats.PIDs か、引き継ぎで重なった区間を除いた stats.PIDsBeforeCutoff を渡す。
func PIDQualities(stats *Stats, pids []*PIDStats) []PIDQuality {
	kinds := map[uint16]string{}
	streams := map[uint16]*Stream{}
	roles := pmtRoles(stats.Programs)
	for _, program := range stats.Programs {
		kinds[program.PMTPID] = PIDKindPSI
		// CA 記述子が指す ECM は、ES ではなくセクションで送るテーブルなので、番組情報とみなす。
		for _, pid := range program.ECMPIDs {
			kinds[pid] = PIDKindPSI
		}
		for _, stream := range program.Streams {
			streams[stream.PID] = stream
			switch stream.Kind {
			case StreamKindVideo:
				kinds[stream.PID] = PIDKindVideo
			case StreamKindAudio:
				kinds[stream.PID] = PIDKindAudio
			case StreamKindOther:
				kinds[stream.PID] = PIDKindOther
			}
		}
	}
	result := make([]PIDQuality, 0, len(pids))
	for _, pid := range pids {
		kind, ok := kinds[pid.PID]
		switch {
		case ok:
		case isSIPID(pid.PID):
			kind = PIDKindPSI
		default:
			kind = PIDKindUnknown
		}
		var streamType, componentTag *uint8
		role, ok := roles[pid.PID]
		if stream, isStream := streams[pid.PID]; isStream {
			streamType = new(stream.StreamType)
			componentTag = stream.ComponentTag
		} else if !ok {
			role = fixedPIDRole(pid.PID)
		}
		quality := PIDQuality{
			PID: pid.PID, Kind: kind, Packets: pid.Packets, Drops: pid.Drops, Errors: pid.Errors, Scrambled: pid.Scrambled,
			Payloads: new(pid.Payloads), ScrambledPayloads: new(pid.ScrambledPayloads),
			StreamType: streamType, ComponentTag: componentTag, Role: role,
		}
		result = append(result, quality)
	}

	return result
}

// pmtRoles は、PMT から分かる PID の役割を返す。1 つの PID が複数の役割を持つときは、ES、PMT、ECM、PCR の順に優先する。
// PCR は多くの番組で映像の PID で送るので、ES の役割 (映像と音声には役割を付けない) を優先する。
// ECM と PMT は、複数の番組で同じ PID を使うことがある。
func pmtRoles(programs []*Program) map[uint16]string {
	roles := map[uint16]string{}
	for _, program := range programs {
		// 決まった PID は PCR を送らないので、壊れた PMT の PCR_PID で、そのテーブルの役割を上書きしない。
		if program.PCRPID != NullPID && !isSIPID(program.PCRPID) {
			roles[program.PCRPID] = PIDRolePCR
		}
	}
	for _, program := range programs {
		for _, pid := range program.ECMPIDs {
			roles[pid] = PIDRoleECM
		}
	}
	for _, program := range programs {
		roles[program.PMTPID] = PIDRolePMT
	}
	for _, program := range programs {
		for _, stream := range program.Streams {
			if role := streamRole(stream.StreamType, stream.ComponentTag); role != "" {
				roles[stream.PID] = role
			} else {
				delete(roles, stream.PID)
			}
		}
	}

	return roles
}

// streamRole は、PMT の ES の stream_type と component_tag から役割を決める。字幕・データでないものは空を返す。
func streamRole(streamType uint8, componentTag *uint8) string {
	switch streamType {
	case streamTypePrivatePES:
		switch {
		case componentTag == nil:
			return ""
		case *componentTag >= captionComponentTagFirst && *componentTag <= captionComponentTagLast:
			return PIDRoleCaption
		case *componentTag >= superimposeComponentTagFirst && *componentTag <= superimposeComponentTagLast:
			return PIDRoleSuperimpose
		default:
			return ""
		}
	case streamTypeDSMCCTypeB, streamTypeDSMCCTypeC, streamTypeDSMCCTypeD:
		return PIDRoleData
	default:
		return ""
	}
}

// PIDRoleOf は、記録した PID の役割を返す。記録する前に録ったセグメントでは、PID の番号と、stream_type と component_tag から決める。
// PMT、ECM、PCR は、記録がなければ分からないので空を返す。
func PIDRoleOf(quality *PIDQuality) string {
	switch {
	case quality.Role != "":
		return quality.Role
	case quality.StreamType != nil:
		return streamRole(*quality.StreamType, quality.ComponentTag)
	default:
		return fixedPIDRole(quality.PID)
	}
}

// JudgedDrops は、PID ごとの統計 pids のドロップのうち、録画の状態と重複の回避の判定に使う、判定対象のドロップの合計を返す (設計書 5.3)。
// stats の PMT で映像か音声とされた PID のドロップだけを数える。字幕・データ、番組情報、PMT に載っていない PID のドロップは、
// 見たときの乱れにならないので数えない。BS4K の録画では、番組の境目で字幕の MMT パケットの通し番号が飛び、TS に変換したときに
// 字幕の PID の continuity counter も飛ぶ。受信で本当に欠けると、映像と音声の PID にもドロップが出る。
// PMT を読めていなければ、どれが映像と音声か分からないので、すべての PID のドロップを数える。
func JudgedDrops(stats *Stats, pids []*PIDStats) int64 {
	media := map[uint16]bool{}
	for _, program := range stats.Programs {
		for _, stream := range program.Streams {
			if stream.Kind == StreamKindVideo || stream.Kind == StreamKindAudio {
				media[stream.PID] = true
			}
		}
	}
	var total int64
	for _, pid := range pids {
		if len(media) == 0 || media[pid.PID] {
			total += pid.Drops
		}
	}

	return total
}

// isSIPID は、pid が、ARIB で決まった PID で送る PSI と SI のテーブル (PAT、CAT、NIT、SDT/BAT、EIT、RST、TDT/TOT、SDTT、BIT、CDT) かどうかを返す。
func isSIPID(pid uint16) bool {
	return fixedPIDRole(pid) != ""
}

// fixedPIDRole は、ARIB で決まった PID で送るテーブルの役割を返す (ARIB STD-B10 第 2 部)。決まった PID でなければ空を返す。
// SDT の PID では BAT も、TOT の PID では TDT も送るが、それぞれ代表の名前にする。EIT は 0x0012 のほか、地上デジタルで 0x0026 と 0x0027 も使う。
func fixedPIDRole(pid uint16) string {
	switch pid {
	case 0x0000:
		return PIDRolePAT
	case 0x0001:
		return PIDRoleCAT
	case 0x0010:
		return PIDRoleNIT
	case 0x0011:
		return PIDRoleSDT
	case 0x0012, 0x0026, 0x0027:
		return PIDRoleEIT
	case 0x0013:
		return PIDRoleRST
	case 0x0014:
		return PIDRoleTOT
	case 0x0023, 0x0028:
		return PIDRoleSDTT
	case bitPID:
		return PIDRoleBIT
	case cdtPID:
		return PIDRoleCDT
	default:
		return ""
	}
}
