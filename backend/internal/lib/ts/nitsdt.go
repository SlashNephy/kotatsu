package ts

// NIT と SDT (ARIB STD-B10 5.2.4、5.2.6)。放送が送る局のラインナップ (ネットワーク、トランスポートストリーム、サービス) を読む (#1519)。
const (
	tableIDNITActual = 0x40
	tableIDNITOther  = 0x41
	tableIDSDTActual = 0x42
	tableIDSDTOther  = 0x46

	// 記述子のタグ (ARIB STD-B10 6.1)。
	descriptorNetworkName         = 0x40
	descriptorServiceList         = 0x41
	descriptorSatelliteDelivery   = 0x43
	descriptorService             = 0x48
	descriptorTerrestrialDelivery = 0xFA
	serviceListEntrySize          = 3
	satelliteDeliveryFrequencyLen = 4
)

// NIT は、NIT の 1 つのセクションで読んだ、ネットワークの構成。
type NIT struct {
	// Actual は、自ネットワークの NIT (NIT[actual]) かどうか。
	Actual    bool
	NetworkID uint16
	// Name は、ネットワーク名記述子のネットワークの名前 (#2790)。記述子がなければ空。
	Name    string
	Version uint8
	// SectionNumber と LastSectionNumber は、このセクションの番号と、最後のセクションの番号。
	SectionNumber     uint8
	LastSectionNumber uint8
	TransportStreams  []*NITTransportStream
}

// NITTransportStream は、NIT のトランスポートストリームのループの 1 つ。
type NITTransportStream struct {
	TransportStreamID uint16
	OriginalNetworkID uint16
	// FrequencyKHz は、衛星分配システム記述子の周波数 (kHz)。記述子がなければ 0。
	FrequencyKHz int
	// Terrestrial は、地上分配システム記述子の内容 (#2790)。記述子がなければ nil。
	Terrestrial *TerrestrialDelivery
	// Services は、サービスリスト記述子に並ぶサービス。
	Services []NITService
}

// TerrestrialDelivery は、地上分配システム記述子 (ARIB STD-B10 6.2.31) の内容 (#2790)。
type TerrestrialDelivery struct {
	// AreaCode は、エリアコード (12 ビット)。
	AreaCode uint16
	// GuardInterval は、ガードインターバル。0 が 1/32、1 が 1/16、2 が 1/8、3 が 1/4。
	GuardInterval uint8
	// TransmissionMode は、伝送モード。0 がモード 1、1 がモード 2、2 がモード 3。3 は未定義。
	TransmissionMode uint8
	// Frequencies は、周波数。単位は 1/7 MHz。
	Frequencies []uint16
}

// NITService は、サービスリスト記述子の 1 つのサービス。
type NITService struct {
	ServiceID   uint16
	ServiceType uint8
}

// SDT は、SDT の 1 つのセクションで読んだ、トランスポートストリームのサービス。
type SDT struct {
	// Actual は、自ストリームの SDT (SDT[actual]) かどうか。
	Actual            bool
	TransportStreamID uint16
	OriginalNetworkID uint16
	Version           uint8
	SectionNumber     uint8
	LastSectionNumber uint8
	Services          []*SDTService
}

// SDTService は、SDT のサービスのループの 1 つ。
type SDTService struct {
	ServiceID uint16
	// HasServiceDescriptor は、サービス記述子があったかどうか。ロゴの対応だけを載せた SDT には、サービス記述子がない。
	HasServiceDescriptor bool
	// FreeCAMode は、free_CA_mode (#2790)。1 なら、サービスのどれかのストリームがスクランブルされている。
	FreeCAMode   bool
	ServiceType  uint8
	ProviderName string
	Name         string
}

// parseNIT は、NIT のセクションを読む。NIT でないか、壊れていれば false を返す。
func parseNIT(section []byte) (*NIT, bool) {
	header := parseSectionHeader(section)
	if header == nil || !header.currentNext || (header.tableID != tableIDNITActual && header.tableID != tableIDNITOther) {
		return nil, false
	}
	body := header.body
	networkDescriptors, ok := lengthPrefixed(body)
	if !ok {
		return nil, false
	}
	body = body[2+len(networkDescriptors):]
	loop, ok := lengthPrefixed(body)
	if !ok {
		return nil, false
	}
	nit := &NIT{
		Actual: header.tableID == tableIDNITActual, NetworkID: header.tableIDExtension, Name: "", Version: header.version,
		SectionNumber: section[6], LastSectionNumber: section[7], TransportStreams: []*NITTransportStream{},
	}
	if !eachDescriptor(networkDescriptors, func(tag byte, data []byte) bool {
		if tag == descriptorNetworkName {
			nit.Name = DecodeARIBString(data)
		}

		return true
	}) {
		return nil, false
	}
	for len(loop) > 0 {
		if len(loop) < 6 {
			return nil, false
		}
		descriptors, ok := lengthPrefixed(loop[4:])
		if !ok {
			return nil, false
		}
		stream := &NITTransportStream{
			TransportStreamID: uint16(loop[0])<<8 | uint16(loop[1]),
			OriginalNetworkID: uint16(loop[2])<<8 | uint16(loop[3]),
			FrequencyKHz:      0,
			Terrestrial:       nil,
			Services:          []NITService{},
		}
		if !eachDescriptor(descriptors, stream.readDescriptor) {
			return nil, false
		}
		nit.TransportStreams = append(nit.TransportStreams, stream)
		loop = loop[6+len(descriptors):]
	}

	return nit, true
}

// parseSDT は、SDT のセクションを読む。SDT でないか、壊れていれば false を返す。
func parseSDT(section []byte) (*SDT, bool) {
	header := parseSectionHeader(section)
	if header == nil || !header.currentNext || (header.tableID != tableIDSDTActual && header.tableID != tableIDSDTOther) {
		return nil, false
	}
	body := header.body
	// original_network_id の 2 バイトと、reserved_future_use の 1 バイト。
	if len(body) < 3 {
		return nil, false
	}
	sdt := &SDT{
		Actual: header.tableID == tableIDSDTActual, TransportStreamID: header.tableIDExtension,
		OriginalNetworkID: uint16(body[0])<<8 | uint16(body[1]), Version: header.version,
		SectionNumber: section[6], LastSectionNumber: section[7], Services: []*SDTService{},
	}
	loop := body[3:]
	for len(loop) > 0 {
		// service_id の 2 バイト、EIT のフラグの 1 バイト、running_status から descriptors_loop_length までの 2 バイト。
		if len(loop) < 5 {
			return nil, false
		}
		descriptors, ok := lengthPrefixed(loop[3:])
		if !ok {
			return nil, false
		}
		// free_CA_mode は、running_status (3 ビット) の次の 1 ビット。
		service := &SDTService{
			ServiceID: uint16(loop[0])<<8 | uint16(loop[1]), HasServiceDescriptor: false, FreeCAMode: loop[3]&0x10 != 0,
			ServiceType: 0, ProviderName: "", Name: "",
		}
		if !eachDescriptor(descriptors, func(tag byte, data []byte) bool {
			if tag != descriptorService {
				return true
			}
			provider, name, ok := parseServiceDescriptor(data)
			if !ok {
				return false
			}
			service.HasServiceDescriptor = true
			service.ServiceType = data[0]
			service.ProviderName, service.Name = provider, name

			return true
		}) {
			return nil, false
		}
		sdt.Services = append(sdt.Services, service)
		loop = loop[5+len(descriptors):]
	}

	return sdt, true
}

// readDescriptor は、NIT のトランスポートストリームのループの記述子を読む。記述子が壊れていれば false を返す。
func (stream *NITTransportStream) readDescriptor(tag byte, data []byte) bool {
	switch tag {
	case descriptorServiceList:
		for ; len(data) >= serviceListEntrySize; data = data[serviceListEntrySize:] {
			stream.Services = append(stream.Services, NITService{ServiceID: uint16(data[0])<<8 | uint16(data[1]), ServiceType: data[2]})
		}
	case descriptorSatelliteDelivery:
		if len(data) < satelliteDeliveryFrequencyLen {
			return false
		}
		frequency, ok := bcdDigits(data[:satelliteDeliveryFrequencyLen])
		if !ok {
			return false
		}
		// 周波数は、10 kHz 単位の BCD 8 桁。
		stream.FrequencyKHz = frequency * 10
	case descriptorTerrestrialDelivery:
		delivery, ok := parseTerrestrialDelivery(data)
		if !ok {
			return false
		}
		stream.Terrestrial = delivery
	}

	return true
}

// parseTerrestrialDelivery は、地上分配システム記述子の内容を読む。壊れていれば false を返す。
// area_code (12 ビット)、guard_interval (2 ビット)、transmission_mode (2 ビット) の後に、16 ビットの周波数が並ぶ。
func parseTerrestrialDelivery(data []byte) (*TerrestrialDelivery, bool) {
	if len(data) < 2 || len(data)%2 != 0 {
		return nil, false
	}
	delivery := &TerrestrialDelivery{
		AreaCode: uint16(data[0])<<4 | uint16(data[1]>>4), GuardInterval: data[1] >> 2 & 0x03, TransmissionMode: data[1] & 0x03,
		Frequencies: make([]uint16, 0, len(data)/2-1),
	}
	for rest := data[2:]; len(rest) >= 2; rest = rest[2:] {
		delivery.Frequencies = append(delivery.Frequencies, uint16(rest[0])<<8|uint16(rest[1]))
	}

	return delivery, true
}

// parseServiceDescriptor は、サービス記述子の内容 (service_type の後) から、事業者名とサービス名を読む。
func parseServiceDescriptor(data []byte) (string, string, bool) {
	if len(data) < 2 {
		return "", "", false
	}
	providerLength := int(data[1])
	if len(data) < 2+providerLength+1 {
		return "", "", false
	}
	provider := data[2 : 2+providerLength]
	rest := data[2+providerLength:]
	nameLength := int(rest[0])
	if len(rest) < 1+nameLength {
		return "", "", false
	}

	return DecodeARIBString(provider), DecodeARIBString(rest[1 : 1+nameLength]), true
}

// lengthPrefixed は、4 ビットの予約と 12 ビットの長さの後に続く、その長さの部分を返す。収まらなければ false を返す。
func lengthPrefixed(b []byte) ([]byte, bool) {
	if len(b) < 2 {
		return nil, false
	}
	length := int(b[0]&0x0F)<<8 | int(b[1])
	if len(b) < 2+length {
		return nil, false
	}

	return b[2 : 2+length], true
}

// eachDescriptor は、記述子の並びを 1 つずつ fn に渡す。並びが壊れているか、fn が false を返したら false を返す。
func eachDescriptor(b []byte, fn func(tag byte, data []byte) bool) bool {
	for len(b) > 0 {
		if len(b) < 2 || len(b) < 2+int(b[1]) {
			return false
		}
		if !fn(b[0], b[2:2+int(b[1])]) {
			return false
		}
		b = b[2+int(b[1]):]
	}

	return true
}

// bcdDigits は、BCD の並びを 10 進の数にする。BCD でなければ false を返す。
func bcdDigits(b []byte) (int, bool) {
	n := 0
	for _, c := range b {
		v, ok := bcd(c)
		if !ok {
			return 0, false
		}
		n = n*100 + v
	}

	return n, true
}
