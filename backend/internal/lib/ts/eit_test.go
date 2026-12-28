package ts_test

import (
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

const (
	testServiceID = 1024
	langJapanese  = "jpn"
	langEnglish   = "eng"
)

// audioDescriptor は、音声コンポーネント記述子を作る。languages が 2 つなら、多言語 (ES_multi_lingual_flag) にする。
func audioDescriptor(componentType, tag byte, main bool, languages ...string) []byte {
	flags := byte(7 << 1) // sampling_rate は 48kHz。
	if len(languages) > 1 {
		flags |= 0x80
	}
	if main {
		flags |= 0x40
	}
	body := []byte{0xF2, componentType, tag, 0x0F, 0x00, flags}
	for _, language := range languages {
		body = append(body, language...)
	}

	length := len(body)
	if length > 0xFF {
		panic("the descriptor is too long")
	}

	return append([]byte{0xC4, byte(length)}, body...)
}

// eitSection は、サービス testServiceID の EIT[p/f] (自 TS) のセクションを作る。sectionNumber 0 が放送中の番組。
// start_time は 2021-07-28 23:00:00 (日本標準時)、duration は 30 分にする。
func eitSection(sectionNumber byte, eventID uint16, descriptors ...[]byte) []byte {
	return eitSectionAt(sectionNumber, eventID, [8]byte{0xE8, 0x1F, 0x23, 0x00, 0x00, 0x00, 0x30, 0x00}, descriptors...)
}

// eitSectionAt は、start_time と duration の 8 バイトを times にした eitSection を作る。
func eitSectionAt(sectionNumber byte, eventID uint16, times [8]byte, descriptors ...[]byte) []byte {
	loop := []byte{}
	for _, d := range descriptors {
		loop = append(loop, d...)
	}
	// transport_stream_id、original_network_id、segment_last_section_number、last_table_id
	body := []byte{0x7F, 0xE0, 0x7F, 0xE0, 0x01, 0x4E}
	body = binary.BigEndian.AppendUint16(body, eventID)
	body = append(body, times[:]...)
	length := len(loop)
	if length > 0x0FFF {
		panic("the descriptors are too long")
	}
	body = binary.BigEndian.AppendUint16(body, 0x8000|uint16(length))
	body = append(body, loop...)
	s := section(0x4E, testServiceID, 1, body)
	// section() は section_number を 0 にするので、ここで変えて CRC を付け直す。
	s = s[:len(s)-4]
	s[6] = sectionNumber
	s[7] = 1

	return binary.BigEndian.AppendUint32(s, crcMPEG(s))
}

// TestAnalyzerEventAudios は、EIT[p/f] の放送中の番組の音声コンポーネント記述子から、音声の構成を読むことを確認する (#311)。
func TestAnalyzerEventAudios(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		sections [][]byte
		want     []*ts.EventAudio
	}{
		{
			name: "二か国語放送 (音声が 2 つ)",
			sections: [][]byte{
				eitSection(0, 100, audioDescriptor(3, 0x10, true, langJapanese), audioDescriptor(3, 0x11, false, langEnglish)),
			},
			want: []*ts.EventAudio{{ServiceID: testServiceID, EventID: 100, Seen: 1, Audios: []*ts.AudioComponent{
				{ComponentType: 3, ComponentTag: 0x10, IsMain: true, SamplingRate: 48000, Languages: []string{langJapanese}},
				{ComponentType: 3, ComponentTag: 0x11, IsMain: false, SamplingRate: 48000, Languages: []string{langEnglish}},
			}}},
		},
		{
			name:     "デュアルモノ",
			sections: [][]byte{eitSection(0, 100, audioDescriptor(2, 0x10, true, langJapanese, langEnglish))},
			want: []*ts.EventAudio{{ServiceID: testServiceID, EventID: 100, Seen: 1, Audios: []*ts.AudioComponent{
				{ComponentType: 2, ComponentTag: 0x10, IsMain: true, SamplingRate: 48000, Languages: []string{langJapanese, langEnglish}},
			}}},
		},
		{
			name: "放送中の番組を数え、次の番組は読まない",
			sections: [][]byte{
				eitSection(0, 100, audioDescriptor(3, 0x10, true, langJapanese)),
				eitSection(1, 101, audioDescriptor(2, 0x10, true, langJapanese, langEnglish)),
				eitSection(0, 100, audioDescriptor(3, 0x10, true, langJapanese)),
			},
			want: []*ts.EventAudio{{ServiceID: testServiceID, EventID: 100, Seen: 2, Audios: []*ts.AudioComponent{
				{ComponentType: 3, ComponentTag: 0x10, IsMain: true, SamplingRate: 48000, Languages: []string{langJapanese}},
			}}},
		},
		{
			name: "後のセクションに音声コンポーネント記述子がなければ、前の構成を残す",
			sections: [][]byte{
				eitSection(0, 100, audioDescriptor(3, 0x10, true, langJapanese)),
				eitSection(0, 100, []byte{0x4D, 0x02, 0x00, 0x00}),
			},
			want: []*ts.EventAudio{{ServiceID: testServiceID, EventID: 100, Seen: 2, Audios: []*ts.AudioComponent{
				{ComponentType: 3, ComponentTag: 0x10, IsMain: true, SamplingRate: 48000, Languages: []string{langJapanese}},
			}}},
		},
		{
			name:     "音声コンポーネント記述子がない",
			sections: [][]byte{eitSection(0, 100, []byte{0x4D, 0x02, 0x00, 0x00})},
			want:     []*ts.EventAudio{{ServiceID: testServiceID, EventID: 100, Seen: 1, Audios: []*ts.AudioComponent{}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			analyzer := ts.NewAnalyzer(nil)
			cc := byte(0)
			for _, p := range psiPackets(0x12, &cc, tt.sections...) {
				_, err := analyzer.Write(p)
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, analyzer.Stats().Events)
		})
	}
}

// TestRecordingAudios は、録画した番組の音声の構成を選ぶことを確認する。番組予約は eventId で、時刻予約は最も長く放送中だった番組で選ぶ。
func TestRecordingAudios(t *testing.T) {
	t.Parallel()

	stereo := []*ts.AudioComponent{{ComponentType: 3, ComponentTag: 0x10, IsMain: true, SamplingRate: 48000, Languages: []string{langJapanese}}}
	dualMono := []*ts.AudioComponent{{ComponentType: 2, ComponentTag: 0x10, IsMain: true, SamplingRate: 48000, Languages: []string{langJapanese, langEnglish}}}
	events := []*ts.EventAudio{
		{ServiceID: testServiceID, EventID: 100, Audios: stereo, Seen: 3},
		{ServiceID: testServiceID, EventID: 101, Audios: dualMono, Seen: 10},
		{ServiceID: 1025, EventID: 200, Audios: stereo, Seen: 50},
	}
	const serviceKey = 32736*100000 + testServiceID
	tests := []struct {
		name    string
		service int64
		eventID *int64
		want    string
	}{
		{
			name: "番組予約は eventId で選ぶ", service: serviceKey, eventID: new(int64(100)),
			want: `[{"componentType":3,"componentTag":16,"isMain":true,"samplingRate":48000,"langs":["jpn"]}]`,
		},
		{
			name: "時刻予約は最も長く放送中だった番組で選ぶ", service: serviceKey, eventID: nil,
			want: `[{"componentType":2,"componentTag":16,"isMain":true,"samplingRate":48000,"langs":["jpn","eng"]}]`,
		},
		{name: "番組が見つからない", service: serviceKey, eventID: new(int64(999)), want: ""},
		{name: "サービスが違う", service: 32736*100000 + 1032, eventID: nil, want: ""},
		{name: "範囲の外の eventId は、時刻予約として扱わない", service: serviceKey, eventID: new(int64(0x10000)), want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok, err := ts.RecordingAudios(events, tt.service, tt.eventID)
			require.NoError(t, err)
			if tt.want == "" {
				assert.False(t, ok)

				return
			}
			require.True(t, ok)
			assert.JSONEq(t, tt.want, string(got))
		})
	}
}

// TestMergeEvents は、セグメントごとに集めた番組をまとめ、放送中として読んだ回数を足すことを確認する。
func TestMergeEvents(t *testing.T) {
	t.Parallel()

	stereo := []*ts.AudioComponent{{ComponentType: 3, ComponentTag: 0x10, IsMain: true, SamplingRate: 48000, Languages: []string{langJapanese}}}
	dualMono := []*ts.AudioComponent{{ComponentType: 2, ComponentTag: 0x10, IsMain: true, SamplingRate: 48000, Languages: []string{langJapanese, langEnglish}}}
	got := ts.MergeEvents(
		[]*ts.EventAudio{{ServiceID: testServiceID, EventID: 100, Audios: stereo, Seen: 6}, {ServiceID: testServiceID, EventID: 101, Audios: dualMono, Seen: 4}},
		[]*ts.EventAudio{{ServiceID: testServiceID, EventID: 101, Audios: []*ts.AudioComponent{}, Seen: 5}},
	)
	assert.Equal(t, []*ts.EventAudio{
		{ServiceID: testServiceID, EventID: 100, Audios: stereo, Seen: 6},
		{ServiceID: testServiceID, EventID: 101, Audios: dualMono, Seen: 9},
	}, got)
	// 合わせると、101 のほうが長く放送中だった。
	audios, ok, err := ts.RecordingAudios(got, 32736*100000+testServiceID, nil)
	require.NoError(t, err)
	require.True(t, ok)
	assert.JSONEq(t, `[{"componentType":2,"componentTag":16,"isMain":true,"samplingRate":48000,"langs":["jpn","eng"]}]`, string(audios))
}

// eitEmptySection は、番組のない EIT[p/f] (自 TS) のセクションを作る。次の番組が決まっていないときなどに送られる。
func eitEmptySection(sectionNumber byte) []byte {
	s := section(0x4E, testServiceID, 1, []byte{0x7F, 0xE0, 0x7F, 0xE0, 0x01, 0x4E})
	s = s[:len(s)-4]
	s[6] = sectionNumber
	s[7] = 1

	return binary.BigEndian.AppendUint32(s, crcMPEG(s))
}

// TestAnalyzerPresentFollowing は、EIT[p/f] から、サービスの放送中と次の番組を、最後に読んだもので追うことを確認する (#389)。
func TestAnalyzerPresentFollowing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		sections [][]byte
		want     *ts.PresentFollowing
	}{
		{name: "まだ読んでいない", sections: nil, want: nil},
		{
			name:     "放送中と次の番組",
			sections: [][]byte{eitSection(0, 100), eitSection(1, 101)},
			want:     &ts.PresentFollowing{Present: new(uint16(100)), Following: new(uint16(101)), PresentSeen: true, FollowingSeen: true, Sections: 2},
		},
		{
			name:     "番組が切り替わったら、新しいものにする",
			sections: [][]byte{eitSection(0, 100), eitSection(1, 101), eitSection(0, 101), eitSection(1, 102)},
			want:     &ts.PresentFollowing{Present: new(uint16(101)), Following: new(uint16(102)), PresentSeen: true, FollowingSeen: true, Sections: 4},
		},
		{
			name:     "次の番組がなければ nil",
			sections: [][]byte{eitSection(0, 100), eitEmptySection(1)},
			want:     &ts.PresentFollowing{Present: new(uint16(100)), Following: nil, PresentSeen: true, FollowingSeen: true, Sections: 2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			analyzer := ts.NewAnalyzer(nil)
			cc := byte(0)
			for _, p := range psiPackets(0x12, &cc, tt.sections...) {
				_, err := analyzer.Write(p)
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, analyzer.PresentFollowing(testServiceID))
		})
	}
}

// TestAnalyzerOnPresentFollowing は、EIT[p/f] (自 TS) のセクションごとに、サービスと番組の有無を渡すことを確認する (#2034)。
// 番組のないセクションも渡す。サービスが放送されていないかを見分けるのに使うからである。
func TestAnalyzerOnPresentFollowing(t *testing.T) {
	t.Parallel()

	got := []ts.PresentFollowingSection{}
	analyzer := ts.NewAnalyzer(&ts.AnalyzerOptions{
		Index: nil, CutoffPTS: nil, OnTOT: nil, OnLogo: nil, OnNIT: nil, OnSDT: nil,
		OnPresentFollowing: func(s *ts.PresentFollowingSection) { got = append(got, *s) },
	})
	cc := byte(0)
	for _, p := range psiPackets(0x12, &cc, eitSection(0, 100), eitEmptySection(1)) {
		_, err := analyzer.Write(p)
		require.NoError(t, err)
	}

	assert.Equal(t, []ts.PresentFollowingSection{
		{OriginalNetworkID: 0x7FE0, TransportStreamID: 0x7FE0, ServiceID: testServiceID, Following: false, HasEvent: true},
		{OriginalNetworkID: 0x7FE0, TransportStreamID: 0x7FE0, ServiceID: testServiceID, Following: true, HasEvent: false},
	}, got)
}

// TestAnalyzerEventLimit は、EIT[p/f] から集める番組の数を上限までに抑え、超えたら最も前に読んだ番組から破棄することを確認する (#2373)。
// 細工したファイルで、別の番組のセクションを並べてメモリを使わせないためである。
func TestAnalyzerEventLimit(t *testing.T) {
	t.Parallel()

	const limit = ts.MaxEITEventsForTest
	// sequence は、eventId が from から to の手前までの、放送中の番組のセクションを作る。
	sequence := func(from, to uint16) [][]byte {
		sections := make([][]byte, 0, to-from)
		for id := from; id < to; id++ {
			sections = append(sections, eitSection(0, id))
		}

		return sections
	}
	tests := []struct {
		name     string
		sections [][]byte
		// kept と dropped は、残る番組と破棄する番組の eventId。
		kept     []uint16
		dropped  []uint16
		wantSeen map[uint16]int
	}{
		{
			name:     "上限までは破棄しない",
			sections: sequence(0, limit),
			kept:     []uint16{0, limit - 1},
			dropped:  []uint16{},
			wantSeen: map[uint16]int{0: 1},
		},
		{
			name:     "上限を超えたら、最も前に読んだ番組から破棄する",
			sections: sequence(0, limit+2),
			kept:     []uint16{2, limit + 1},
			dropped:  []uint16{0, 1},
			wantSeen: map[uint16]int{2: 1},
		},
		{
			name:     "上限に達した後も、既にある番組は破棄せずに数える",
			sections: append(sequence(0, limit), eitSection(0, 0)),
			kept:     []uint16{0, limit - 1},
			dropped:  []uint16{},
			wantSeen: map[uint16]int{0: 2},
		},
		{
			name:     "既にある番組を数えても、読んだ順は変えない",
			sections: append(append(sequence(0, limit), eitSection(0, 0)), eitSection(0, limit)),
			kept:     []uint16{1, limit},
			dropped:  []uint16{0},
			wantSeen: map[uint16]int{1: 1, limit: 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			analyzer := ts.NewAnalyzer(nil)
			cc := byte(0)
			for _, p := range psiPackets(0x12, &cc, tt.sections...) {
				_, err := analyzer.Write(p)
				require.NoError(t, err)
			}
			events := analyzer.Stats().Events
			assert.Len(t, events, limit)
			seen := map[uint16]int{}
			for _, event := range events {
				seen[event.EventID] = event.Seen
			}
			for _, id := range tt.kept {
				assert.Contains(t, seen, id)
				assert.NotNil(t, analyzer.EventInfo(testServiceID, id))
				assert.NotNil(t, analyzer.EventTime(testServiceID, id))
			}
			for _, id := range tt.dropped {
				assert.NotContains(t, seen, id)
				assert.Nil(t, analyzer.EventInfo(testServiceID, id))
				assert.Nil(t, analyzer.EventTime(testServiceID, id))
			}
			for id, want := range tt.wantSeen {
				assert.Equal(t, want, seen[id])
			}
		})
	}
}

// TestAnalyzerAudioComponentLimit は、1 つの番組から読む音声の数を上限までに抑えることを確認する (#2373)。
// 音声コンポーネント記述子を詰めたセクションで、番組ごとのメモリを増やさせないためである。
func TestAnalyzerAudioComponentLimit(t *testing.T) {
	t.Parallel()

	limit := ts.MaxAudioComponentsForTest
	tests := []struct {
		name  string
		count int
		want  int
	}{
		{name: "上限までは読む", count: limit, want: limit},
		{name: "上限を超えた分は読まない", count: limit + 1, want: limit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			descriptors := [][]byte{}
			for i := range tt.count {
				descriptors = append(descriptors, audioDescriptor(3, byte(0x10+i), i == 0, langJapanese))
			}
			analyzer := ts.NewAnalyzer(nil)
			cc := byte(0)
			for _, p := range psiPackets(0x12, &cc, eitSection(0, 100, descriptors...)) {
				_, err := analyzer.Write(p)
				require.NoError(t, err)
			}
			events := analyzer.Stats().Events
			require.Len(t, events, 1)
			assert.Len(t, events[0].Audios, tt.want)
			assert.Equal(t, uint8(0x10), events[0].Audios[0].ComponentTag)
		})
	}
}
