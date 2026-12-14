package ts_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// TestPIDQualities は、PID ごとの統計に、PMT と決まった PID から分かる種類を添えることを確認する (#473)。
func TestPIDQualities(t *testing.T) {
	t.Parallel()

	stats := &ts.Stats{
		Programs: []*ts.Program{{Number: 1024, PMTPID: 0x1F0, PCRPID: 0x1FF, Version: 0, Streams: []*ts.Stream{
			{PID: 0x100, StreamType: 0x02, Kind: ts.StreamKindVideo},
			{PID: 0x110, StreamType: 0x0F, Kind: ts.StreamKindAudio, ComponentTag: new(uint8(0x10))},
			{PID: 0x130, StreamType: 0x06, Kind: ts.StreamKindOther},
		}}},
	}
	pids := []*ts.PIDStats{
		{PID: 0x0000, Packets: 10, Drops: 0, Errors: 0, Scrambled: 0},
		{PID: 0x0012, Packets: 20, Drops: 1, Errors: 0, Scrambled: 0},
		{PID: 0x0100, Packets: 1000, Drops: 3, Errors: 2, Scrambled: 1, Payloads: 990, ScrambledPayloads: 1},
		{PID: 0x0110, Packets: 100, Drops: 0, Errors: 0, Scrambled: 0, Payloads: 100, ScrambledPayloads: 0},
		{PID: 0x0130, Packets: 5, Drops: 0, Errors: 0, Scrambled: 0},
		{PID: 0x01F0, Packets: 10, Drops: 0, Errors: 0, Scrambled: 0},
		{PID: 0x0901, Packets: 7, Drops: 2, Errors: 0, Scrambled: 0},
	}

	assert.Equal(t, []ts.PIDQuality{
		{PID: 0x0000, Kind: ts.PIDKindPSI, Packets: 10, Drops: 0, Errors: 0, Scrambled: 0, Payloads: new(int64(0)), ScrambledPayloads: new(int64(0)), Role: ts.PIDRolePAT},
		{PID: 0x0012, Kind: ts.PIDKindPSI, Packets: 20, Drops: 1, Errors: 0, Scrambled: 0, Payloads: new(int64(0)), ScrambledPayloads: new(int64(0)), Role: ts.PIDRoleEIT},
		{PID: 0x0100, Kind: ts.PIDKindVideo, Packets: 1000, Drops: 3, Errors: 2, Scrambled: 1, Payloads: new(int64(990)), ScrambledPayloads: new(int64(1)), StreamType: new(uint8(0x02))},
		{PID: 0x0110, Kind: ts.PIDKindAudio, Packets: 100, Drops: 0, Errors: 0, Scrambled: 0, Payloads: new(int64(100)), ScrambledPayloads: new(int64(0)), StreamType: new(uint8(0x0F)), ComponentTag: new(uint8(0x10))},
		{PID: 0x0130, Kind: ts.PIDKindOther, Packets: 5, Drops: 0, Errors: 0, Scrambled: 0, Payloads: new(int64(0)), ScrambledPayloads: new(int64(0)), StreamType: new(uint8(0x06))},
		{PID: 0x01F0, Kind: ts.PIDKindPSI, Packets: 10, Drops: 0, Errors: 0, Scrambled: 0, Payloads: new(int64(0)), ScrambledPayloads: new(int64(0)), Role: ts.PIDRolePMT},
		{PID: 0x0901, Kind: ts.PIDKindUnknown, Packets: 7, Drops: 2, Errors: 0, Scrambled: 0, Payloads: new(int64(0)), ScrambledPayloads: new(int64(0))},
	}, ts.PIDQualities(stats, pids))
}

// TestPIDQualitiesRole は、PMT と決まった PID から PID の役割を決めることを確認する (#2789)。
func TestPIDQualitiesRole(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		programs []*ts.Program
		pids     []uint16
		want     map[uint16]string
	}{
		{
			name: "決まった PID のテーブル",
			pids: []uint16{0x0000, 0x0001, 0x0010, 0x0011, 0x0012, 0x0013, 0x0014, 0x0023, 0x0024, 0x0026, 0x0027, 0x0028, 0x0029, 0x0901},
			want: map[uint16]string{
				0x0000: ts.PIDRolePAT, 0x0001: ts.PIDRoleCAT, 0x0010: ts.PIDRoleNIT, 0x0011: ts.PIDRoleSDT, 0x0012: ts.PIDRoleEIT,
				0x0013: ts.PIDRoleRST, 0x0014: ts.PIDRoleTOT, 0x0023: ts.PIDRoleSDTT, 0x0024: ts.PIDRoleBIT, 0x0026: ts.PIDRoleEIT,
				0x0027: ts.PIDRoleEIT, 0x0028: ts.PIDRoleSDTT, 0x0029: ts.PIDRoleCDT, 0x0901: "",
			},
		},
		{
			name: "PMT、ECM、別の PID の PCR と、字幕、文字スーパー、データ放送",
			programs: []*ts.Program{{Number: 1024, PMTPID: 0x1F0, PCRPID: 0x1FF, ECMPIDs: []uint16{0x901}, Streams: []*ts.Stream{
				{PID: 0x100, StreamType: 0x02, Kind: ts.StreamKindVideo},
				{PID: 0x110, StreamType: 0x0F, Kind: ts.StreamKindAudio},
				{PID: 0x130, StreamType: 0x06, Kind: ts.StreamKindOther, ComponentTag: new(uint8(0x30))},
				{PID: 0x138, StreamType: 0x06, Kind: ts.StreamKindOther, ComponentTag: new(uint8(0x38))},
				{PID: 0x140, StreamType: 0x0D, Kind: ts.StreamKindOther, ComponentTag: new(uint8(0x40))},
				{PID: 0x160, StreamType: 0x06, Kind: ts.StreamKindOther},
			}}},
			pids: []uint16{0x100, 0x110, 0x130, 0x138, 0x140, 0x160, 0x1F0, 0x1FF, 0x901},
			want: map[uint16]string{
				0x100: "", 0x110: "", 0x130: ts.PIDRoleCaption, 0x138: ts.PIDRoleSuperimpose, 0x140: ts.PIDRoleData, 0x160: "",
				0x1F0: ts.PIDRolePMT, 0x1FF: ts.PIDRolePCR, 0x901: ts.PIDRoleECM,
			},
		},
		{
			name: "映像の PID で送る PCR は、映像のまま役割を付けない",
			programs: []*ts.Program{{Number: 1024, PMTPID: 0x1F0, PCRPID: 0x100, Streams: []*ts.Stream{
				{PID: 0x100, StreamType: 0x02, Kind: ts.StreamKindVideo},
			}}},
			pids: []uint16{0x100},
			want: map[uint16]string{0x100: ""},
		},
		{
			name: "PMT は ECM より、ECM は PCR より優先する",
			programs: []*ts.Program{
				{Number: 1024, PMTPID: 0x1F0, PCRPID: 0x901, ECMPIDs: []uint16{0x1F0, 0x901}, Streams: []*ts.Stream{}},
			},
			pids: []uint16{0x1F0, 0x901},
			want: map[uint16]string{0x1F0: ts.PIDRolePMT, 0x901: ts.PIDRoleECM},
		},
		{
			name:     "壊れた PMT の PCR_PID が決まった PID でも、そのテーブルの役割のままにする",
			programs: []*ts.Program{{Number: 1024, PMTPID: 0x1F0, PCRPID: 0x0000, Streams: []*ts.Stream{}}},
			pids:     []uint16{0x0000},
			want:     map[uint16]string{0x0000: ts.PIDRolePAT},
		},
		{
			name: "データカルーセルの stream_type と、字幕と文字スーパーでない component_tag",
			programs: []*ts.Program{{Number: 1024, PMTPID: 0x1F0, PCRPID: 0x1FFF, Streams: []*ts.Stream{
				{PID: 0x140, StreamType: 0x0B, Kind: ts.StreamKindOther},
				{PID: 0x141, StreamType: 0x0C, Kind: ts.StreamKindOther},
				{PID: 0x142, StreamType: 0x06, Kind: ts.StreamKindOther, ComponentTag: new(uint8(0x2F))},
				{PID: 0x143, StreamType: 0x06, Kind: ts.StreamKindOther, ComponentTag: new(uint8(0x40))},
			}}},
			pids: []uint16{0x140, 0x141, 0x142, 0x143},
			want: map[uint16]string{0x140: ts.PIDRoleData, 0x141: ts.PIDRoleData, 0x142: "", 0x143: ""},
		},
		{
			name:     "PCR_PID が 0x1FFF なら PCR としない",
			programs: []*ts.Program{{Number: 1024, PMTPID: 0x1F0, PCRPID: 0x1FFF, Streams: []*ts.Stream{}}},
			pids:     []uint16{0x1FFF},
			want:     map[uint16]string{0x1FFF: ""},
		},
		{
			name: "複数の番組で同じ PID の ECM と、ほかの番組の PCR の PID を兼ねる PMT",
			programs: []*ts.Program{
				{Number: 1024, PMTPID: 0x1F0, PCRPID: 0x1F1, ECMPIDs: []uint16{0x901}, Streams: []*ts.Stream{}},
				{Number: 1025, PMTPID: 0x1F1, PCRPID: 0x1FF, ECMPIDs: []uint16{0x901}, Streams: []*ts.Stream{}},
			},
			pids: []uint16{0x1F0, 0x1F1, 0x901},
			want: map[uint16]string{0x1F0: ts.PIDRolePMT, 0x1F1: ts.PIDRolePMT, 0x901: ts.PIDRoleECM},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pids := make([]*ts.PIDStats, 0, len(tt.pids))
			for _, pid := range tt.pids {
				pids = append(pids, &ts.PIDStats{PID: pid})
			}
			got := map[uint16]string{}
			for _, q := range ts.PIDQualities(&ts.Stats{Programs: tt.programs}, pids) {
				got[q.PID] = q.Role
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestPIDRoleOf は、役割を記録する前に録ったセグメントでも、PID の番号と、stream_type と component_tag から役割を決めることを確認する (#2789)。
func TestPIDRoleOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		quality ts.PIDQuality
		want    string
	}{
		{name: "記録した役割を使う", quality: ts.PIDQuality{PID: 0x1F0, Kind: ts.PIDKindPSI, Role: ts.PIDRolePMT}, want: ts.PIDRolePMT},
		{name: "決まった PID", quality: ts.PIDQuality{PID: 0x0010, Kind: ts.PIDKindPSI}, want: ts.PIDRoleNIT},
		{name: "字幕", quality: ts.PIDQuality{PID: 0x130, Kind: ts.PIDKindOther, StreamType: new(uint8(0x06)), ComponentTag: new(uint8(0x37))}, want: ts.PIDRoleCaption},
		{name: "文字スーパー", quality: ts.PIDQuality{PID: 0x138, Kind: ts.PIDKindOther, StreamType: new(uint8(0x06)), ComponentTag: new(uint8(0x3F))}, want: ts.PIDRoleSuperimpose},
		{name: "データ放送", quality: ts.PIDQuality{PID: 0x140, Kind: ts.PIDKindOther, StreamType: new(uint8(0x0D))}, want: ts.PIDRoleData},
		{name: "映像", quality: ts.PIDQuality{PID: 0x100, Kind: ts.PIDKindVideo, StreamType: new(uint8(0x02))}, want: ""},
		{name: "PMT は記録がなければ分からない", quality: ts.PIDQuality{PID: 0x1F0, Kind: ts.PIDKindPSI}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, ts.PIDRoleOf(&tt.quality))
		})
	}
}

// TestJudgedDrops は、判定に数えるドロップを、映像と音声の PID のドロップだけにすることを確認する。
func TestJudgedDrops(t *testing.T) {
	t.Parallel()

	programs := []*ts.Program{{Number: 101, PMTPID: 0x1000, PCRPID: 0x1FF, Version: 0, Streams: []*ts.Stream{
		{PID: 0x100, StreamType: 0x24, Kind: ts.StreamKindVideo},
		{PID: 0x110, StreamType: 0x0F, Kind: ts.StreamKindAudio},
		{PID: 0x130, StreamType: 0x06, Kind: ts.StreamKindOther},
		{PID: 0x138, StreamType: 0x06, Kind: ts.StreamKindOther},
	}}}

	tests := []struct {
		name     string
		programs []*ts.Program
		pids     []*ts.PIDStats
		want     int64
	}{
		{
			name:     "字幕だけのドロップは数えない",
			programs: programs,
			pids:     []*ts.PIDStats{{PID: 0x100, Drops: 0}, {PID: 0x110, Drops: 0}, {PID: 0x130, Drops: 3}, {PID: 0x138, Drops: 1}},
			want:     0,
		},
		{
			name:     "映像と音声の PID のドロップだけを数える",
			programs: programs,
			pids:     []*ts.PIDStats{{PID: 0x0012, Drops: 1}, {PID: 0x100, Drops: 2}, {PID: 0x110, Drops: 4}, {PID: 0x130, Drops: 3}, {PID: 0x1FF, Drops: 8}},
			want:     6,
		},
		{
			// PMT に載っていない PID (CA 記述子が指す ECM の PID など) と番組情報の PID のドロップは数えない。
			name:     "番組情報と PMT に載っていない PID だけのドロップは数えない",
			programs: programs,
			pids:     []*ts.PIDStats{{PID: 0x0000, Drops: 1}, {PID: 0x100, Drops: 0}, {PID: 0x110, Drops: 0}, {PID: 0x121, Drops: 1}},
			want:     0,
		},
		{
			name:     "PMT を読めていなければ、すべて数える",
			programs: nil,
			pids:     []*ts.PIDStats{{PID: 0x100, Drops: 2}, {PID: 0x130, Drops: 3}},
			want:     5,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, ts.JudgedDrops(&ts.Stats{Programs: tt.programs}, tt.pids))
		})
	}
}

// TestPIDQualitiesECM は、PMT の CA 記述子が指す ECM の PID を、番組情報に分類することを確認する。
func TestPIDQualitiesECM(t *testing.T) {
	t.Parallel()

	stats := &ts.Stats{
		Programs: []*ts.Program{{Number: 1024, PMTPID: 0x1F0, PCRPID: 0x1FF, Version: 0, Streams: []*ts.Stream{
			{PID: 0x100, StreamType: 0x02, Kind: ts.StreamKindVideo},
		}, ECMPIDs: []uint16{0x121}}},
	}
	pids := []*ts.PIDStats{{PID: 0x0121, Packets: 4, Drops: 1, Errors: 0, Scrambled: 0}}

	assert.Equal(t, ts.PIDKindPSI, ts.PIDQualities(stats, pids)[0].Kind)
}
