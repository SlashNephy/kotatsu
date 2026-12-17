package ts

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"time"
)

const (
	// maxEITEvents は、EIT[p/f] から集める番組 (サービスと eventId の組) の数の上限 (#2373)。
	// 超えたら、最も前に読んだ番組から破棄する。細工したファイルで、別の番組のセクションを並べてメモリを使わせないためである。
	maxEITEvents = 4096
	// maxAudioComponents は、1 つの番組から読む音声コンポーネント記述子の数の上限 (#2373)。超えた分は読まない。
	// 記述子を詰めたセクションで、番組ごとのメモリを増やさせないためである。
	maxAudioComponents = 16
	// tableIDEITPresentFollowingActual は、自 TS の EIT[p/f] の table_id。
	tableIDEITPresentFollowingActual = 0x4E
	// descriptorTagAudioComponent は、音声コンポーネント記述子 (ARIB STD-B10) のタグ。
	descriptorTagAudioComponent = 0xC4
	// eitEventsOffset は、EIT の本体 (ヘッダーの後) のうち、イベントの並びより前の部分の長さ。
	// transport_stream_id、original_network_id、segment_last_section_number、last_table_id。
	eitEventsOffset = 6
	// eitEventHeaderLength は、イベントの、記述子より前の部分の長さ。
	eitEventHeaderLength = 12
	// audioComponentMinLength は、音声コンポーネント記述子の、ISO_639_language_code までの長さ。
	audioComponentMinLength = 9
	// audioComponentMultiLingualLength は、2 つ目の ISO_639_language_code までの長さ。
	audioComponentMultiLingualLength = 12
)

// AudioComponent は、音声コンポーネント記述子が表す、番組の音声 (ARIB STD-B10)。
type AudioComponent struct {
	// ComponentType は component_type。1 はシングルモノ、2 はデュアルモノ、3 はステレオ、9 は 5.1ch など。
	ComponentType uint8
	ComponentTag  uint8
	IsMain        bool
	// SamplingRate は、標本化周波数 (Hz)。分からなければ 0。
	SamplingRate int
	// Languages は、言語のコード (ISO 639-2)。デュアルモノなどの多言語では 2 つになる。
	Languages []string
}

// EventAudio は、TS の EIT[p/f] で放送中とされた番組と、その音声の構成。
type EventAudio struct {
	// ServiceID は、番組のサービス ID (program_number)。
	ServiceID uint16
	EventID   uint16
	Audios    []*AudioComponent
	// Seen は、放送中として読んだ回数。EIT[p/f] は一定の間隔で送られるので、長く放送された番組ほど多い。
	Seen int
}

// PresentFollowing は、EIT[p/f] (自 TS) が示す、サービスの放送中の番組と次の番組 (設計書 5.1)。
// 番組表 (EIT[schedule]) に重なった番組があっても、EIT[p/f] の放送中の番組は 1 つだけなので、実際に放送している番組が分かる。
type PresentFollowing struct {
	// Present と Following は、放送中と次の番組の eventId。セクションに番組がなければ nil。
	Present   *uint16
	Following *uint16
	// PresentSeen と FollowingSeen は、それぞれのセクションを一度でも読んだかどうか。
	PresentSeen   bool
	FollowingSeen bool
	// Sections は、放送中と次の番組のセクションを読んだ数。同じ内容のセクションも数える。
	// 前に読んだときから増えたかで、EIT[p/f] が届き続けているかが分かる。
	Sections int
}

// eitTable は、EIT[p/f] の放送中の番組から、音声の構成を集め、サービスごとの放送中と次の番組と、その番組の情報を追う。
// events と details のキーはサービス ID と eventId で、どちらも maxEITEvents までに抑える。
type eitTable struct {
	events *fifoMap[[2]uint16, *EventAudio]
	pf     map[uint16]*PresentFollowing
	// details は、EIT[p/f] の放送中か次の番組として最後に読んだ、番組の記述子の並びと時刻。
	details *fifoMap[[2]uint16, *eventDetail]
}

// eventDetail は、EIT[p/f] の放送中か次の番組として最後に読んだ、番組の記述子の並びと時刻。
type eventDetail struct {
	// descriptors は、番組の記述子の並び (#1500)。文字列を読むのは重いので、EventInfo で引かれたときに読む。
	descriptors []byte
	// time は、番組の開始と長さ (#1734)。
	time *EventTime
}

// EventTime は、EIT のイベントの start_time と duration (#1734)。
type EventTime struct {
	// Start は、番組の開始。未定 (すべてのビットが 1) か読めなければ nil。
	Start *time.Time
	// Duration は、番組の長さ。未定 (すべてのビットが 1) か読めなければ nil。
	Duration *time.Duration
}

func newEITTable() *eitTable {
	return &eitTable{
		events:  newFIFOMap[[2]uint16, *EventAudio](maxEITEvents),
		pf:      map[uint16]*PresentFollowing{},
		details: newFIFOMap[[2]uint16, *eventDetail](maxEITEvents),
	}
}

// parseEventTime は、EIT のイベントの start_time (MJD と BCD の 40 ビット) と duration (BCD の 24 ビット) を読む。
func parseEventTime(b []byte) *EventTime {
	et := &EventTime{Start: nil, Duration: nil}
	if start, ok := parseJSTTime(b[0:5]); ok {
		et.Start = &start
	}
	hour, okH := bcd(b[5])
	minute, okM := bcd(b[6])
	second, okS := bcd(b[7])
	if okH && okM && okS && minute < 60 && second < 60 {
		et.Duration = new(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute + time.Duration(second)*time.Second)
	}

	return et
}

// PresentFollowingSection は、EIT[p/f] (自 TS) の 1 つのセクションが示す、サービスの放送中か次の番組の有無 (#2034)。
type PresentFollowingSection struct {
	OriginalNetworkID uint16
	TransportStreamID uint16
	ServiceID         uint16
	// Following は、次の番組のセクション (section_number 1) かどうか。false なら放送中の番組のセクション。
	Following bool
	// HasEvent は、セクションに番組が載っているかどうか。
	HasEvent bool
}

// parsePresentFollowingSection は、EIT[p/f] (自 TS) のセクションから、サービスと番組の有無を読む。
// EIT[p/f] でないか、壊れていれば false を返す。
func parsePresentFollowingSection(section []byte) (*PresentFollowingSection, bool) {
	header := parseSectionHeader(section)
	if header == nil || header.tableID != tableIDEITPresentFollowingActual || !header.currentNext || section[6] > 1 ||
		len(header.body) < eitEventsOffset {
		return nil, false
	}
	body := header.body

	return &PresentFollowingSection{
		TransportStreamID: uint16(body[0])<<8 | uint16(body[1]),
		OriginalNetworkID: uint16(body[2])<<8 | uint16(body[3]),
		ServiceID:         header.tableIDExtension,
		Following:         section[6] == 1,
		HasEvent:          len(body) >= eitEventsOffset+eitEventHeaderLength,
	}, true
}

// handle は、EIT[p/f] (自 TS) のセクションを読む。放送中 (section_number 0) と次 (1) の番組を追い、放送中の番組の音声の構成を集める。
func (t *eitTable) handle(section []byte) {
	header := parseSectionHeader(section)
	// section_number はヘッダーの 7 バイト目にある。
	if header == nil || header.tableID != tableIDEITPresentFollowingActual || !header.currentNext || section[6] > 1 {
		return
	}
	body := header.body
	sectionNumber := section[6]
	pf := t.pf[header.tableIDExtension]
	if pf == nil {
		pf = &PresentFollowing{Present: nil, Following: nil, PresentSeen: false, FollowingSeen: false, Sections: 0}
		t.pf[header.tableIDExtension] = pf
	}
	pf.Sections++
	if len(body) < eitEventsOffset+eitEventHeaderLength {
		// 番組のないセクション (次の番組が決まっていないなど)。
		if len(body) >= eitEventsOffset {
			pf.set(sectionNumber, nil)
		}

		return
	}
	event := body[eitEventsOffset:]
	eventID := uint16(event[0])<<8 | uint16(event[1])
	pf.set(sectionNumber, new(eventID))
	loopLength := int(event[10]&0x0F)<<8 | int(event[11])
	if eitEventHeaderLength+loopLength > len(event) {
		return
	}
	descriptors := event[eitEventHeaderLength : eitEventHeaderLength+loopLength]
	key := [2]uint16{header.tableIDExtension, eventID}
	// 番組名や概要は、放送の直前の EIT[p/f] にだけ載ることがあるので、放送中と次の番組の両方で読む (#1500)。
	var stored []byte
	if current, ok := t.details.get(key); ok && bytes.Equal(current.descriptors, descriptors) {
		stored = current.descriptors
	} else {
		stored = bytes.Clone(descriptors)
	}
	t.details.set(key, &eventDetail{descriptors: stored, time: parseEventTime(event[2:10])})
	if sectionNumber == 1 {
		return
	}
	audios := audioComponents(descriptors)
	if current, ok := t.events.get(key); ok {
		current.Seen++
		// 構成は、番組の途中で変わることがあるので、最後に読んだものにする。音声コンポーネント記述子のないセクションでは、前のものを残す。
		if len(audios) > 0 {
			current.Audios = audios
		}

		return
	}
	t.events.set(key, &EventAudio{ServiceID: header.tableIDExtension, EventID: eventID, Audios: audios, Seen: 1})
}

// set は、section_number の番組を eventID にする。
func (pf *PresentFollowing) set(sectionNumber uint8, eventID *uint16) {
	if sectionNumber == 0 {
		pf.Present, pf.PresentSeen = eventID, true
	} else {
		pf.Following, pf.FollowingSeen = eventID, true
	}
}

// presentFollowing は、サービス serviceID の放送中と次の番組を返す。まだ EIT[p/f] を読んでいなければ nil を返す。
func (t *eitTable) presentFollowing(serviceID uint16) *PresentFollowing {
	pf := t.pf[serviceID]
	if pf == nil {
		return nil
	}
	copied := *pf

	return &copied
}

// snapshot は、集めた番組を、サービス ID、eventId の順に返す。
func (t *eitTable) snapshot() []*EventAudio {
	return sortedEvents(t.events.items)
}

// detail は、サービス serviceID の番組 eventID の記述子の並びと時刻を返す。まだ読んでいなければ nil を返す。
func (t *eitTable) detail(serviceID, eventID uint16) *eventDetail {
	detail, ok := t.details.get([2]uint16{serviceID, eventID})
	if !ok {
		return nil
	}

	return detail
}

// sortedEvents は、番組を複製して、サービス ID、eventId の順に並べる。
func sortedEvents(table map[[2]uint16]*EventAudio) []*EventAudio {
	events := make([]*EventAudio, 0, len(table))
	for event := range maps.Values(table) {
		copied := *event
		copied.Audios = slices.Clone(event.Audios)
		events = append(events, &copied)
	}
	slices.SortFunc(events, func(a, b *EventAudio) int {
		if a.ServiceID != b.ServiceID {
			return int(a.ServiceID) - int(b.ServiceID)
		}

		return int(a.EventID) - int(b.EventID)
	})

	return events
}

// audioComponents は、記述子の並びから、音声コンポーネント記述子を読む。
func audioComponents(descriptors []byte) []*AudioComponent {
	audios := []*AudioComponent{}
	for len(descriptors) >= 2 && len(audios) < maxAudioComponents {
		tag, length := descriptors[0], int(descriptors[1])
		if 2+length > len(descriptors) {
			break
		}
		if body := descriptors[2 : 2+length]; tag == descriptorTagAudioComponent && len(body) >= audioComponentMinLength {
			multiLingual := body[5]&0x80 != 0
			audio := &AudioComponent{
				ComponentType: body[1],
				ComponentTag:  body[2],
				IsMain:        body[5]&0x40 != 0,
				SamplingRate:  SamplingRate(body[5] >> 1 & 0x07),
				Languages:     []string{string(body[6:9])},
			}
			if multiLingual && len(body) >= audioComponentMultiLingualLength {
				audio.Languages = append(audio.Languages, string(body[9:12]))
			}
			audios = append(audios, audio)
		}
		descriptors = descriptors[2+length:]
	}

	return audios
}

// SamplingRate は、音声コンポーネント記述子の sampling_rate を Hz にする。分からなければ 0 を返す。
func SamplingRate(code uint8) int {
	switch code {
	case 1:
		return 16000
	case 2:
		return 22050
	case 3:
		return 24000
	case 5:
		return 32000
	case 6:
		return 44100
	case 7:
		return 48000
	default:
		return 0
	}
}

// MergeEvents は、複数のセグメントで集めた番組をまとめる。放送中として読んだ回数は足し、音声の構成は後のセグメントのものにする。
// 後のセグメントで構成が読めなかった番組は、前のセグメントの構成を残す。
// セグメントごとの番組は既に maxEITEvents までなので、まとめるときは破棄しない。
func MergeEvents(lists ...[]*EventAudio) []*EventAudio {
	table := map[[2]uint16]*EventAudio{}
	for _, events := range lists {
		for _, event := range events {
			key := [2]uint16{event.ServiceID, event.EventID}
			current := table[key]
			if current == nil {
				copied := *event
				table[key] = &copied

				continue
			}
			current.Seen += event.Seen
			if len(event.Audios) > 0 {
				current.Audios = event.Audios
			}
		}
	}

	return sortedEvents(table)
}

// PresentAudios は、録画したサービス serviceID の、放送中だった番組の音声の構成を返す。
// eventID があれば、その番組のものを返す。なければ (時刻予約など)、最も長く放送中だった番組のものを返す。見つからなければ nil。
func PresentAudios(events []*EventAudio, serviceID uint16, eventID *uint16) []*AudioComponent {
	var best *EventAudio
	for _, event := range events {
		if event.ServiceID != serviceID || len(event.Audios) == 0 {
			continue
		}
		if eventID != nil {
			if event.EventID == *eventID {
				return event.Audios
			}

			continue
		}
		if best == nil || event.Seen > best.Seen {
			best = event
		}
	}
	if best == nil {
		return nil
	}

	return best.Audios
}

// audioJSON は、Mirakurun の番組の audios の要素と同じ形。録画の音声の構成は、EPG からコピーしたものと同じ形で保存する。
type audioJSON struct {
	ComponentType int      `json:"componentType"`
	ComponentTag  int      `json:"componentTag"`
	IsMain        bool     `json:"isMain"`
	SamplingRate  int      `json:"samplingRate"`
	Langs         []string `json:"langs"`
}

// EncodeAudios は、音声の構成を、Mirakurun の番組の audios と同じ形の JSON にする。
func EncodeAudios(audios []*AudioComponent) ([]byte, error) {
	encoded := make([]audioJSON, 0, len(audios))
	for _, a := range audios {
		encoded = append(encoded, audioJSON{
			ComponentType: int(a.ComponentType), ComponentTag: int(a.ComponentTag), IsMain: a.IsMain, SamplingRate: a.SamplingRate, Langs: a.Languages,
		})
	}

	return json.Marshal(encoded)
}

// serviceIDBase は、Mirakurun のサービス ID (networkId * 100000 + serviceId) から、放送のサービス ID を取り出す基数。
const serviceIDBase = 100000

// BroadcastServiceID は、Mirakurun のサービス ID serviceKey から、放送のサービス ID (EIT の service_id) を取り出す。範囲の外なら false を返す。
func BroadcastServiceID(serviceKey int64) (uint16, bool) {
	sid := serviceKey % serviceIDBase
	if sid < 0 || sid > 0xFFFF {
		return 0, false
	}

	return uint16(sid), true
}

// RecordingAudios は、Mirakurun のサービス ID serviceKey の録画の、放送中だった番組の音声の構成を、EPG と同じ形の JSON で返す。
// eventID は、番組予約なら番組の eventId で、時刻予約なら nil。見つからなければ、false を返す。
func RecordingAudios(events []*EventAudio, serviceKey int64, eventID *int64) ([]byte, bool, error) {
	var event *uint16
	if eventID != nil {
		// 番組予約で eventId が範囲の外なら、別の番組の構成を当てないよう、見つからないとする。
		if *eventID < 0 || *eventID > 0xFFFF {
			return nil, false, nil
		}
		event = new(uint16(*eventID))
	}
	sid := serviceKey % serviceIDBase
	if sid < 0 || sid > 0xFFFF {
		return nil, false, nil
	}
	audios := PresentAudios(events, uint16(sid), event)
	if audios == nil {
		return nil, false, nil
	}
	encoded, err := EncodeAudios(audios)
	if err != nil {
		return nil, false, err
	}

	return encoded, true, nil
}
