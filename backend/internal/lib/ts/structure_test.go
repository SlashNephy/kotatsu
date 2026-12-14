package ts_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// TestParseBIT は、BIT のブロードキャスタと SI 伝送パラメータ記述子を読むことを確認する (#2790)。
func TestParseBIT(t *testing.T) {
	t.Parallel()

	// SI 伝送パラメータ記述子: parameter_version 1、update_time 2026-12-14 (MJD 61388)、NIT (0x40) の記述 2 バイトと、SDT (0x42) の記述 1 バイト。
	siParameter := descriptor(0xD7, 0x01, 0xEF, 0xCC, 0x40, 0x02, 0x0A, 0x0B, 0x42, 0x01, 0x0C)
	body := withLength(siParameter)
	// broadcast_view_propriety を立てる。
	body[0] |= 0x10
	// ブロードキャスタ 1 は、ブロードキャスタ名記述子と SI 伝送パラメータ記述子を持つ。ブロードキャスタ 2 は記述子を持たない。
	broadcaster := append([]byte{0x01}, withLength(append(descriptor(0xD8, testNameBytes()...), siParameter...))...)
	body = append(body, broadcaster...)
	body = append(body, append([]byte{0x02}, withLength(nil)...)...)

	bit, ok := ts.ParseBITForTest(sectionOf(0xC4, 0x7FE0, 3, 0, 0, body))
	require.True(t, ok)
	jst := time.FixedZone("JST", 9*60*60)
	parameter := &ts.SIParameter{
		ParameterVersion: 1, UpdateTime: time.Date(2026, 12, 14, 0, 0, 0, 0, jst),
		Tables: []*ts.SITableParameter{{TableID: 0x40, Description: []byte{0x0A, 0x0B}}, {TableID: 0x42, Description: []byte{0x0C}}},
	}
	assert.Equal(t, uint16(0x7FE0), bit.OriginalNetworkID)
	assert.Equal(t, uint8(3), bit.Version)
	assert.True(t, bit.BroadcastViewPropriety)
	require.Len(t, bit.SIParameters, 1)
	assert.Equal(t, parameter.Tables, bit.SIParameters[0].Tables)
	assert.True(t, parameter.UpdateTime.Equal(bit.SIParameters[0].UpdateTime))
	require.Len(t, bit.Broadcasters, 2)
	assert.Equal(t, uint8(1), bit.Broadcasters[0].ID)
	assert.Equal(t, testName, bit.Broadcasters[0].Name)
	require.Len(t, bit.Broadcasters[0].SIParameters, 1)
	assert.Equal(t, &ts.Broadcaster{ID: 2, Name: "", SIParameters: []*ts.SIParameter{}}, bit.Broadcasters[1])

	// ほかのテーブルと、記述子が収まらない BIT は破棄する。
	_, ok = ts.ParseBITForTest(sectionOf(0x42, 0x7FE0, 0, 0, 0, body))
	assert.False(t, ok)
	_, ok = ts.ParseBITForTest(sectionOf(0xC4, 0x7FE0, 0, 0, 0, []byte{0xF0, 0x05, 0xD7}))
	assert.False(t, ok)
}

// TestStructureCollector は、テーブルごとに最後に読んだセクションから、ストリームの構成を作ることを確認する (#2790)。
func TestStructureCollector(t *testing.T) {
	t.Parallel()

	t.Run("何も読めていなければ nil", func(t *testing.T) {
		t.Parallel()

		assert.Nil(t, ts.NewStructureCollector().Build(&ts.Stats{}))
	})

	t.Run("構成", func(t *testing.T) {
		t.Parallel()

		c := ts.NewStructureCollector()
		// NIT[other] と SDT[other] は残さない。
		c.OnNIT(&ts.NIT{Actual: false, NetworkID: 9, TransportStreams: []*ts.NITTransportStream{{TransportStreamID: 9}}})
		c.OnSDT(&ts.SDT{Actual: false, Services: []*ts.SDTService{{ServiceID: 9}}})
		// バージョンが変わったら、前のバージョンのセクションは破棄する。
		c.OnNIT(&ts.NIT{Actual: true, NetworkID: 0x7FE0, Version: 0, SectionNumber: 1, TransportStreams: []*ts.NITTransportStream{{TransportStreamID: 1}}})
		c.OnNIT(&ts.NIT{Actual: true, NetworkID: 0x7FE0, Name: testName, Version: 1, SectionNumber: 0, TransportStreams: []*ts.NITTransportStream{{
			TransportStreamID: 0x7FE0, OriginalNetworkID: 0x7FE0,
			Terrestrial: &ts.TerrestrialDelivery{AreaCode: 0x5A5, GuardInterval: 2, TransmissionMode: 2, Frequencies: []uint16{3313}},
			Services:    []ts.NITService{{ServiceID: 0x400, ServiceType: 1}},
		}}})
		c.OnSDT(&ts.SDT{Actual: true, Version: 0, SectionNumber: 0, Services: []*ts.SDTService{
			{ServiceID: 0x400, HasServiceDescriptor: true, FreeCAMode: true, ServiceType: 1, ProviderName: testName, Name: testName},
			{ServiceID: 0x401, HasServiceDescriptor: false},
		}})
		c.OnBIT(&ts.BIT{OriginalNetworkID: 0x7FE0, Version: 0, SIParameters: []*ts.SIParameter{{
			ParameterVersion: 1, UpdateTime: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC),
			Tables: []*ts.SITableParameter{{TableID: 0x40, Description: []byte{0x0A, 0x0B}}},
		}}, Broadcasters: []*ts.Broadcaster{{ID: 1, Name: testName, SIParameters: []*ts.SIParameter{}}}})

		got := c.Build(&ts.Stats{TransportStreamID: new(uint16(0x7FE0)), Programs: []*ts.Program{{
			Number: 0x400, PMTPID: 0x1F0, PCRPID: 0x1FF, CAs: []ts.CA{{SystemID: 5, PID: 0x901}},
			Streams: []*ts.Stream{{PID: 0x100, StreamType: 0x02}, {PID: 0x130, StreamType: 0x06, ComponentTag: new(uint8(0x30))}},
		}}})
		assert.Equal(t, &ts.StreamStructure{
			TransportStreamID: new(uint16(0x7FE0)),
			Programs: []*ts.StructureProgram{{
				Number: 0x400, PMTPID: 0x1F0, PCRPID: 0x1FF, CAs: []ts.StructureCA{{SystemID: 5, PID: 0x901}},
				Streams: []*ts.StructureStream{{PID: 0x100, StreamType: 0x02}, {PID: 0x130, StreamType: 0x06, ComponentTag: new(uint8(0x30))}},
			}},
			Network: &ts.StructureNetwork{NetworkID: 0x7FE0, Name: testName, TransportStreams: []*ts.StructureTransportStream{{
				TransportStreamID: 0x7FE0, OriginalNetworkID: 0x7FE0,
				Terrestrial: &ts.StructureTerrestrial{AreaCode: 0x5A5, GuardInterval: 2, TransmissionMode: 2, Frequencies: []uint16{3313}},
				Services:    []ts.StructureNITService{{ServiceID: 0x400, ServiceType: 1}},
			}}},
			Services: []*ts.StructureService{
				{ServiceID: 0x400, ServiceType: new(uint8(1)), ProviderName: testName, Name: testName, FreeCAMode: true},
				{ServiceID: 0x401},
			},
			Broadcaster: &ts.StructureBIT{
				OriginalNetworkID: 0x7FE0,
				SIParameters: []*ts.StructureSIParameter{{
					ParameterVersion: 1, UpdateTime: "2026-12-14", Tables: []*ts.StructureSITableParameter{{TableID: 0x40, Description: "0a0b"}},
				}},
				Broadcasters: []*ts.StructureBroadcaster{{ID: 1, Name: testName, SIParameters: []*ts.StructureSIParameter{}}},
			},
		}, got)
	})
}

// TestStructureCollectorBITSections は、BIT の SI 伝送パラメータ記述子の記述を、セクションのバッファからコピーして残すことを確認する (#2790)。
// 同じ PID の次のセクションを組み立てると、前のセクションのバッファは上書きされる。
func TestStructureCollectorBITSections(t *testing.T) {
	t.Parallel()

	// bitSection は、section_number が number で、NIT (0x40) の記述が description の SI 伝送パラメータ記述子を持つ BIT を作る。
	bitSection := func(number byte, description byte) []byte {
		return sectionOf(0xC4, 0x0004, 1, number, 1, withLength(descriptor(0xD7, 0x01, 0xEF, 0xCC, 0x40, 0x01, description)))
	}
	var cc byte
	c := ts.NewStructureCollector()
	analyzer := ts.NewAnalyzer(&ts.AnalyzerOptions{OnBIT: c.OnBIT})
	for _, pkt := range psiPackets(0x0024, &cc, bitSection(0, 0x0A), bitSection(1, 0x0B)) {
		_, err := analyzer.Write(pkt)
		require.NoError(t, err)
	}

	got := c.Build(&ts.Stats{})
	require.NotNil(t, got)
	require.NotNil(t, got.Broadcaster)
	descriptions := []string{}
	for _, parameter := range got.Broadcaster.SIParameters {
		for _, table := range parameter.Tables {
			descriptions = append(descriptions, table.Description)
		}
	}
	assert.Equal(t, []string{"0a", "0b"}, descriptions)
}

// TestStructureCollectorBITNetworks は、複数のネットワークの BIT が届いても混ぜず、自ネットワークの BIT を選ぶことを確認する (#2790)。
func TestStructureCollectorBITNetworks(t *testing.T) {
	t.Parallel()

	bit := func(networkID uint16, version uint8, broadcasterID uint8) *ts.BIT {
		return &ts.BIT{
			OriginalNetworkID: networkID, Version: version, SIParameters: []*ts.SIParameter{},
			Broadcasters: []*ts.Broadcaster{{ID: broadcasterID, SIParameters: []*ts.SIParameter{}}},
		}
	}
	tests := []struct {
		name string
		// sdtNetworkID は、SDT[actual] の original_network_id。0 なら SDT を読ませない。
		sdtNetworkID uint16
		want         uint16
		// wantBroadcaster は、選んだ BIT のブロードキャスタ。テストの BIT は、original_network_id と同じ broadcaster_id にする。
		wantBroadcaster uint8
	}{
		{name: "SDT[actual] の original_network_id の BIT を選ぶ", sdtNetworkID: 7, want: 7, wantBroadcaster: 7},
		{name: "SDT を読めなければ、いちばん小さい original_network_id の BIT を選ぶ", sdtNetworkID: 0, want: 6, wantBroadcaster: 6},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c := ts.NewStructureCollector()
			// バージョンの違う 2 つのネットワークの BIT を交互に読んでも、互いのセクションを破棄しない。
			c.OnBIT(bit(6, 1, 6))
			c.OnBIT(bit(7, 3, 7))
			c.OnBIT(bit(6, 1, 6))
			if tt.sdtNetworkID != 0 {
				c.OnSDT(&ts.SDT{Actual: true, OriginalNetworkID: tt.sdtNetworkID, Services: []*ts.SDTService{}})
			}

			got := c.Build(&ts.Stats{})
			require.NotNil(t, got)
			require.NotNil(t, got.Broadcaster)
			assert.Equal(t, tt.want, got.Broadcaster.OriginalNetworkID)
			require.Len(t, got.Broadcaster.Broadcasters, 1)
			assert.Equal(t, tt.wantBroadcaster, got.Broadcaster.Broadcasters[0].ID)
		})
	}
}

// TestStructureCollectorBITNetworkLimit は、BIT を残すネットワークの数に上限を設けることを確認する (#2790)。
func TestStructureCollectorBITNetworkLimit(t *testing.T) {
	t.Parallel()

	c := ts.NewStructureCollector()
	// 上限 (16) を超える数のネットワークの BIT を読ませる。17 番目からは残さない。
	for networkID := range uint16(64) {
		c.OnBIT(&ts.BIT{OriginalNetworkID: networkID + 1, SIParameters: []*ts.SIParameter{}, Broadcasters: []*ts.Broadcaster{}})
	}
	c.OnSDT(&ts.SDT{Actual: true, OriginalNetworkID: 17, Services: []*ts.SDTService{}})

	got := c.Build(&ts.Stats{})
	require.NotNil(t, got)
	require.NotNil(t, got.Broadcaster)
	// 17 番目のネットワークの BIT は残していないので、いちばん小さい original_network_id の BIT を選ぶ。
	assert.Equal(t, uint16(1), got.Broadcaster.OriginalNetworkID)
}
