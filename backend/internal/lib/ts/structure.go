package ts

import (
	"encoding/hex"
	"maps"
	"slices"
)

// StreamStructure は、録画した TS のストリームの構成 (#2790)。録画中にセグメントを閉じるときと、録画の解析のときに、録画ごとに JSON で記録する。
// 構成は、最後のセグメントの終わりに、テーブルごとに最後に読んだもの。
type StreamStructure struct {
	// TransportStreamID は、PAT の transport_stream_id。読めなければ nil。
	TransportStreamID *uint16 `json:"transportStreamId,omitempty"`
	// Programs は、PMT が表す番組 (サービス)。program_number の昇順。
	Programs []*StructureProgram `json:"programs"`
	// Network は、NIT[actual] のネットワーク。読めなければ nil。
	Network *StructureNetwork `json:"network,omitempty"`
	// Services は、SDT[actual] のサービス。セクションの順、ループの順。
	Services []*StructureService `json:"services"`
	// Broadcaster は、BIT のブロードキャスタの情報。読めなければ nil。
	Broadcaster *StructureBIT `json:"broadcaster,omitempty"`
}

// StructureProgram は、PMT の番組の構成。
type StructureProgram struct {
	Number  uint16             `json:"number"`
	PMTPID  uint16             `json:"pmtPid"`
	PCRPID  uint16             `json:"pcrPid"`
	CAs     []StructureCA      `json:"cas"`
	Streams []*StructureStream `json:"streams"`
}

// StructureCA は、CA 記述子の CA_system_id と CA_PID。
type StructureCA struct {
	SystemID uint16 `json:"systemId"`
	PID      uint16 `json:"pid"`
}

// StructureStream は、PMT のエレメンタリーストリーム。
type StructureStream struct {
	PID          uint16 `json:"pid"`
	StreamType   uint8  `json:"streamType"`
	ComponentTag *uint8 `json:"componentTag,omitempty"`
}

// StructureNetwork は、NIT[actual] のネットワークの構成。
type StructureNetwork struct {
	NetworkID        uint16                      `json:"networkId"`
	Name             string                      `json:"name"`
	TransportStreams []*StructureTransportStream `json:"transportStreams"`
}

// StructureTransportStream は、NIT のトランスポートストリーム。
type StructureTransportStream struct {
	TransportStreamID uint16 `json:"transportStreamId"`
	OriginalNetworkID uint16 `json:"originalNetworkId"`
	// SatelliteFrequencyKHz は、衛星分配システム記述子の周波数 (kHz)。記述子がなければ nil。
	SatelliteFrequencyKHz *int `json:"satelliteFrequencyKHz,omitempty"`
	// Terrestrial は、地上分配システム記述子の内容。記述子がなければ nil。
	Terrestrial *StructureTerrestrial `json:"terrestrial,omitempty"`
	Services    []StructureNITService `json:"services"`
}

// StructureTerrestrial は、地上分配システム記述子の内容。値の意味は TerrestrialDelivery と同じ。
type StructureTerrestrial struct {
	AreaCode         uint16 `json:"areaCode"`
	GuardInterval    uint8  `json:"guardInterval"`
	TransmissionMode uint8  `json:"transmissionMode"`
	// Frequencies は、周波数。単位は 1/7 MHz。
	Frequencies []uint16 `json:"frequencies"`
}

// StructureNITService は、NIT のサービスリスト記述子のサービス。
type StructureNITService struct {
	ServiceID   uint16 `json:"serviceId"`
	ServiceType uint8  `json:"serviceType"`
}

// StructureService は、SDT のサービス。
type StructureService struct {
	ServiceID uint16 `json:"serviceId"`
	// ServiceType、ProviderName、Name は、サービス記述子の値。記述子がなければ nil と空。
	ServiceType  *uint8 `json:"serviceType,omitempty"`
	ProviderName string `json:"providerName"`
	Name         string `json:"name"`
	FreeCAMode   bool   `json:"freeCaMode"`
}

// StructureBIT は、BIT のブロードキャスタの情報。
type StructureBIT struct {
	OriginalNetworkID      uint16                  `json:"originalNetworkId"`
	BroadcastViewPropriety bool                    `json:"broadcastViewPropriety"`
	SIParameters           []*StructureSIParameter `json:"siParameters"`
	Broadcasters           []*StructureBroadcaster `json:"broadcasters"`
}

// StructureBroadcaster は、BIT のブロードキャスタ。
type StructureBroadcaster struct {
	ID           uint8                   `json:"id"`
	Name         string                  `json:"name"`
	SIParameters []*StructureSIParameter `json:"siParameters"`
}

// StructureSIParameter は、SI 伝送パラメータ記述子。
type StructureSIParameter struct {
	ParameterVersion uint8 `json:"parameterVersion"`
	// UpdateTime は、update_time の日付 (2006-01-02 の形)。
	UpdateTime string                       `json:"updateTime"`
	Tables     []*StructureSITableParameter `json:"tables"`
}

// StructureSITableParameter は、SI 伝送パラメータ記述子の、テーブルごとの記述。
type StructureSITableParameter struct {
	TableID uint8 `json:"tableId"`
	// Description は、table_description_byte の並びを 16 進で書いたもの。
	Description string `json:"description"`
}

// StructureCollector は、Analyzer の OnNIT、OnSDT、OnBIT で受け取ったテーブルを、セクションごとに最後に読んだものだけ残す (#2790)。
// テーブルのバージョンが変わったら、前のバージョンのセクションを破棄する。
type StructureCollector struct {
	nit sections[*NIT]
	sdt sections[*SDT]
	// bit は、original_network_id ごとの BIT。BIT は table_id が 1 つで、ネットワークを table_id_extension で分けるので、
	// 1 つの TS で複数のネットワークの BIT が届くことがある (110 度 CS など)。
	bit map[uint16]*sections[*BIT]
	// sdtNetworkID は、最後に読んだ SDT[actual] の original_network_id。読んでいなければ nil。自ネットワークの BIT を選ぶのに使う。
	sdtNetworkID *uint16
}

// NewStructureCollector は StructureCollector を作る。
func NewStructureCollector() *StructureCollector {
	return &StructureCollector{nit: newSections[*NIT](), sdt: newSections[*SDT](), bit: map[uint16]*sections[*BIT]{}, sdtNetworkID: nil}
}

// OnNIT は、NIT[actual] のセクションを残す。NIT[other] は破棄する。
func (c *StructureCollector) OnNIT(nit *NIT) {
	if nit.Actual {
		c.nit.put(nit.Version, nit.SectionNumber, nit)
	}
}

// OnSDT は、SDT[actual] のセクションを残す。SDT[other] は破棄する。
func (c *StructureCollector) OnSDT(sdt *SDT) {
	if sdt.Actual {
		c.sdt.put(sdt.Version, sdt.SectionNumber, sdt)
		c.sdtNetworkID = new(sdt.OriginalNetworkID)
	}
}

// maxBITNetworks は、BIT を残すネットワークの数の上限。上限に達した後は、新しいネットワークの BIT を残さない。
// 細工したファイルでネットワークを増やし、メモリを使わせないためである (maxPrograms と同じ)。
const maxBITNetworks = 16

// OnBIT は、BIT のセクションを、original_network_id ごとに残す。
func (c *StructureCollector) OnBIT(bit *BIT) {
	byNetwork, ok := c.bit[bit.OriginalNetworkID]
	if !ok {
		if len(c.bit) >= maxBITNetworks {
			return
		}
		byNetwork = new(newSections[*BIT]())
		c.bit[bit.OriginalNetworkID] = byNetwork
	}
	byNetwork.put(bit.Version, bit.SectionNumber, bit)
}

// Build は、stats の PAT と PMT と、残したテーブルから、ストリームの構成を作る。何も読めていなければ nil を返す。
func (c *StructureCollector) Build(stats *Stats) *StreamStructure {
	structure := &StreamStructure{
		TransportStreamID: stats.TransportStreamID, Programs: make([]*StructureProgram, 0, len(stats.Programs)),
		Network: c.network(), Services: c.services(), Broadcaster: c.broadcaster(),
	}
	for _, program := range stats.Programs {
		p := &StructureProgram{
			Number: program.Number, PMTPID: program.PMTPID, PCRPID: program.PCRPID,
			CAs: make([]StructureCA, 0, len(program.CAs)), Streams: make([]*StructureStream, 0, len(program.Streams)),
		}
		for _, ca := range program.CAs {
			p.CAs = append(p.CAs, StructureCA(ca))
		}
		for _, stream := range program.Streams {
			p.Streams = append(p.Streams, &StructureStream{PID: stream.PID, StreamType: stream.StreamType, ComponentTag: stream.ComponentTag})
		}
		structure.Programs = append(structure.Programs, p)
	}
	if structure.TransportStreamID == nil && len(structure.Programs) == 0 && structure.Network == nil && len(structure.Services) == 0 &&
		structure.Broadcaster == nil {
		return nil
	}

	return structure
}

func (c *StructureCollector) network() *StructureNetwork {
	nits := c.nit.ordered()
	if len(nits) == 0 {
		return nil
	}
	network := &StructureNetwork{NetworkID: nits[0].NetworkID, Name: "", TransportStreams: []*StructureTransportStream{}}
	for _, nit := range nits {
		// ネットワーク名記述子は、どのセクションにも同じものを載せる。
		if network.Name == "" {
			network.Name = nit.Name
		}
		for _, stream := range nit.TransportStreams {
			s := &StructureTransportStream{
				TransportStreamID: stream.TransportStreamID, OriginalNetworkID: stream.OriginalNetworkID,
				SatelliteFrequencyKHz: nil, Terrestrial: nil, Services: make([]StructureNITService, 0, len(stream.Services)),
			}
			if stream.FrequencyKHz != 0 {
				s.SatelliteFrequencyKHz = new(stream.FrequencyKHz)
			}
			if t := stream.Terrestrial; t != nil {
				s.Terrestrial = &StructureTerrestrial{
					AreaCode: t.AreaCode, GuardInterval: t.GuardInterval, TransmissionMode: t.TransmissionMode, Frequencies: t.Frequencies,
				}
			}
			for _, service := range stream.Services {
				s.Services = append(s.Services, StructureNITService(service))
			}
			network.TransportStreams = append(network.TransportStreams, s)
		}
	}

	return network
}

func (c *StructureCollector) services() []*StructureService {
	services := []*StructureService{}
	for _, sdt := range c.sdt.ordered() {
		for _, service := range sdt.Services {
			s := &StructureService{
				ServiceID: service.ServiceID, ServiceType: nil, ProviderName: service.ProviderName, Name: service.Name, FreeCAMode: service.FreeCAMode,
			}
			if service.HasServiceDescriptor {
				s.ServiceType = new(service.ServiceType)
			}
			services = append(services, s)
		}
	}

	return services
}

// broadcaster は、自ネットワークの BIT を返す。SDT[actual] の original_network_id の BIT を選び、なければ、いちばん小さい
// original_network_id の BIT を選ぶ。BIT を読めていなければ nil を返す。
func (c *StructureCollector) broadcaster() *StructureBIT {
	if len(c.bit) == 0 {
		return nil
	}
	networkID := slices.Min(slices.Collect(maps.Keys(c.bit)))
	if c.sdtNetworkID != nil {
		if _, ok := c.bit[*c.sdtNetworkID]; ok {
			networkID = *c.sdtNetworkID
		}
	}
	bits := c.bit[networkID].ordered()
	if len(bits) == 0 {
		return nil
	}
	result := &StructureBIT{
		OriginalNetworkID: bits[0].OriginalNetworkID, BroadcastViewPropriety: bits[0].BroadcastViewPropriety,
		SIParameters: []*StructureSIParameter{}, Broadcasters: []*StructureBroadcaster{},
	}
	for _, bit := range bits {
		result.SIParameters = append(result.SIParameters, siParameters(bit.SIParameters)...)
		for _, broadcaster := range bit.Broadcasters {
			result.Broadcasters = append(result.Broadcasters, &StructureBroadcaster{
				ID: broadcaster.ID, Name: broadcaster.Name, SIParameters: siParameters(broadcaster.SIParameters),
			})
		}
	}

	return result
}

func siParameters(parameters []*SIParameter) []*StructureSIParameter {
	result := make([]*StructureSIParameter, 0, len(parameters))
	for _, parameter := range parameters {
		p := &StructureSIParameter{
			ParameterVersion: parameter.ParameterVersion, UpdateTime: parameter.UpdateTime.Format("2006-01-02"),
			Tables: make([]*StructureSITableParameter, 0, len(parameter.Tables)),
		}
		for _, table := range parameter.Tables {
			p.Tables = append(p.Tables, &StructureSITableParameter{TableID: table.TableID, Description: hex.EncodeToString(table.Description)})
		}
		result = append(result, p)
	}

	return result
}

// sections は、1 つのテーブルの、section_number ごとに最後に読んだセクション。
type sections[T any] struct {
	// version は、残しているセクションのバージョン。まだなければ -1。
	version  int
	byNumber map[uint8]T
}

func newSections[T any]() sections[T] {
	return sections[T]{version: -1, byNumber: map[uint8]T{}}
}

// put は、セクションを残す。バージョンが変わったら、前のバージョンのセクションを破棄する。
func (s *sections[T]) put(version, number uint8, section T) {
	if s.version != int(version) {
		clear(s.byNumber)
		s.version = int(version)
	}
	s.byNumber[number] = section
}

// ordered は、残したセクションを section_number の昇順に返す。
func (s *sections[T]) ordered() []T {
	result := make([]T, 0, len(s.byNumber))
	for _, number := range slices.Sorted(maps.Keys(s.byNumber)) {
		result = append(result, s.byNumber[number])
	}

	return result
}
