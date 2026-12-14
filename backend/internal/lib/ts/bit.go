package ts

import (
	"bytes"
	"time"
)

// BIT (Broadcaster Information Table、ARIB STD-B10 第 2 部 5.2.13) (#2790)。
// ネットワークのブロードキャスタと、SI 伝送パラメータ記述子 (SI のテーブルごとの送出の周期など) を読む。
const (
	tableIDBIT = 0xC4

	// 記述子のタグ (ARIB STD-B10 6.1)。
	descriptorSIParameter     = 0xD7
	descriptorBroadcasterName = 0xD8
)

// BIT は、BIT の 1 つのセクションで読んだ、ブロードキャスタの情報。
type BIT struct {
	OriginalNetworkID uint16
	Version           uint8
	SectionNumber     uint8
	LastSectionNumber uint8
	// BroadcastViewPropriety は、broadcast_view_propriety。1 なら、ブロードキャスタの単位で番組を見ることがユーザーに有用である。
	BroadcastViewPropriety bool
	// SIParameters は、第 1 ループ (ネットワーク全体) の SI 伝送パラメータ記述子。
	SIParameters []*SIParameter
	Broadcasters []*Broadcaster
}

// Broadcaster は、BIT のブロードキャスタのループの 1 つ。
type Broadcaster struct {
	ID uint8
	// Name は、ブロードキャスタ名記述子の名前。記述子がなければ空。
	Name string
	// SIParameters は、このブロードキャスタの SI 伝送パラメータ記述子。
	SIParameters []*SIParameter
}

// SIParameter は、SI 伝送パラメータ記述子 (ARIB STD-B10 6.2.35) の内容。
type SIParameter struct {
	ParameterVersion uint8
	// UpdateTime は、update_time (MJD の日付)。日本標準時の 0 時にする。
	UpdateTime time.Time
	Tables     []*SITableParameter
}

// SITableParameter は、SI 伝送パラメータ記述子の、テーブルごとの記述。
type SITableParameter struct {
	TableID uint8
	// Description は、table_description_byte の並び。内容 (送出の周期など) の形はテーブルによって違うので、読まずにそのまま持つ。
	Description []byte
}

// parseBIT は、BIT のセクションを読む。BIT でないか、壊れていれば false を返す。
func parseBIT(section []byte) (*BIT, bool) {
	header := parseSectionHeader(section)
	if header == nil || !header.currentNext || header.tableID != tableIDBIT {
		return nil, false
	}
	// reserved_future_use (3 ビット)、broadcast_view_propriety (1 ビット)、first_descriptors_length (12 ビット)。
	first, ok := lengthPrefixed(header.body)
	if !ok {
		return nil, false
	}
	bit := &BIT{
		OriginalNetworkID: header.tableIDExtension, Version: header.version, SectionNumber: section[6], LastSectionNumber: section[7],
		BroadcastViewPropriety: header.body[0]&0x10 != 0, SIParameters: []*SIParameter{}, Broadcasters: []*Broadcaster{},
	}
	if !eachDescriptor(first, func(tag byte, data []byte) bool {
		return appendSIParameter(&bit.SIParameters, tag, data)
	}) {
		return nil, false
	}
	for loop := header.body[2+len(first):]; len(loop) > 0; {
		// broadcaster_id (8 ビット)、reserved_future_use (4 ビット)、broadcaster_descriptors_length (12 ビット)。
		if len(loop) < 3 {
			return nil, false
		}
		descriptors, ok := lengthPrefixed(loop[1:])
		if !ok {
			return nil, false
		}
		broadcaster := &Broadcaster{ID: loop[0], Name: "", SIParameters: []*SIParameter{}}
		if !eachDescriptor(descriptors, func(tag byte, data []byte) bool {
			if tag == descriptorBroadcasterName {
				broadcaster.Name = DecodeARIBString(data)

				return true
			}

			return appendSIParameter(&broadcaster.SIParameters, tag, data)
		}) {
			return nil, false
		}
		bit.Broadcasters = append(bit.Broadcasters, broadcaster)
		loop = loop[3+len(descriptors):]
	}

	return bit, true
}

// appendSIParameter は、tag が SI 伝送パラメータ記述子なら、内容を読んで parameters に足す。ほかの記述子は読み飛ばす。
// 記述子が壊れていれば false を返す。
func appendSIParameter(parameters *[]*SIParameter, tag byte, data []byte) bool {
	if tag != descriptorSIParameter {
		return true
	}
	parameter, ok := parseSIParameter(data)
	if !ok {
		return false
	}
	*parameters = append(*parameters, parameter)

	return true
}

// parseSIParameter は、SI 伝送パラメータ記述子の内容を読む。
// parameter_version (8 ビット)、update_time (16 ビット) の後に、table_id、table_description_length と、その長さの記述が並ぶ。
func parseSIParameter(data []byte) (*SIParameter, bool) {
	if len(data) < 3 {
		return nil, false
	}
	mjd := int(data[1])<<8 | int(data[2])
	parameter := &SIParameter{
		ParameterVersion: data[0],
		UpdateTime:       time.Date(1858, 11, 17, 0, 0, 0, 0, time.FixedZone("JST", jstOffset)).AddDate(0, 0, mjd),
		Tables:           []*SITableParameter{},
	}
	for rest := data[3:]; len(rest) > 0; {
		if len(rest) < 2 || len(rest) < 2+int(rest[1]) {
			return nil, false
		}
		// セクションのバッファは、次のセクションで上書きされるので、記述はコピーして持つ。
		parameter.Tables = append(parameter.Tables, &SITableParameter{TableID: rest[0], Description: bytes.Clone(rest[2 : 2+int(rest[1])])})
		rest = rest[2+int(rest[1]):]
	}

	return parameter, true
}
