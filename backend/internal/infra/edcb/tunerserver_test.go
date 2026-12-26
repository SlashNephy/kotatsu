package edcb_test

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding/japanese"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/edcb"
)

func TestParseExtended(t *testing.T) {
	t.Parallel()

	// EDCB が書く形 (EpgDBUtil.cpp の AddExtEvent): 「- 項目名」の行、本文の行を CRLF で並べる。
	// 項目名と本文の行頭の「-…- 」には「-」を 1 つ足す。
	tests := []struct {
		name string
		in   string
		want map[string]string
	}{
		{name: "empty", in: "", want: map[string]string{}},
		{
			name: "items",
			in:   "- 番組内容\r\n今日の特集は鍋料理。\r\n- 出演者\r\n山田太郎\r\n鈴木花子\r\n",
			want: map[string]string{"番組内容": "今日の特集は鍋料理。", "出演者": "山田太郎\n鈴木花子"},
		},
		{
			// 本文の行頭の「- 」は「-- 」に、「-- 」は「--- 」にエスケープされている。
			name: "escaped hyphens",
			in:   "- 内容\r\n-- 一つ目\r\n--- 二つ目\r\n-まだ項目でない\r\n",
			want: map[string]string{"内容": "- 一つ目\n-- 二つ目\n-まだ項目でない"},
		},
		{
			name: "escaped item name",
			in:   "- -- 注意\r\n本文\r\n",
			want: map[string]string{"- 注意": "本文"},
		},
		{name: "text before the first item", in: "前書き\r\n- 項目\r\n本文\r\n", want: map[string]string{"項目": "本文"}},
		{name: "item without body", in: "- 項目\r\n", want: map[string]string{"項目": ""}},
		// 本文がもともと改行で終わるときは、区切りの改行が続き、空の行になる。その改行は残す。
		{name: "body ending with a newline", in: "- 一\r\n本文\r\n\r\n- 二\r\n本文\r\n\r\n", want: map[string]string{"一": "本文\n", "二": "本文\n"}},
		// 項目名が同じ項目は、Mirakurun と同じく、空の行を挟んでつなぐ。放送には、項目名が空白だけの項目がある。
		{
			name: "same item names",
			in:   "- 番組内容\r\n本文\r\n-  \r\n一つ目\r\n- 出演者\r\n山田太郎\r\n-  \r\n二つ目\r\n続き\r\n",
			want: map[string]string{"番組内容": "本文", "出演者": "山田太郎", " ": "一つ目\n\n二つ目\n続き"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, edcb.ParseExtended(tt.in))
		})
	}
}

func TestParseChannelSettings(t *testing.T) {
	t.Parallel()

	sjis, err := japanese.ShiftJIS.NewEncoder().Bytes([]byte("ＮＨＫ総合\t関東広域０\t32736\t32736\t1024\t1\t0\t1\t1\r\n"))
	require.NoError(t, err)
	nhk := &edcb.ChannelEntry{
		ONID: 32736, TSID: 32736, SID: 1024, Name: "ＮＨＫ総合", NetworkName: "関東広域０",
		Type: 1, PartialReception: false, CaptureEPG: true, Search: true,
	}
	tests := []struct {
		name    string
		in      []byte
		want    []*edcb.ChannelEntry
		wantErr bool
	}{
		{name: "utf-8 with bom", in: []byte("\xEF\xBB\xBFＮＨＫ総合\t関東広域０\t32736\t32736\t1024\t1\t0\t1\t1\r\n"), want: []*edcb.ChannelEntry{nhk}},
		// 古い Windows の EDCB は、Shift_JIS で書く。
		{name: "shift_jis", in: sjis, want: []*edcb.ChannelEntry{nhk}},
		{
			name: "later line wins and lines without tabs are skipped",
			in:   []byte("comment\nold\t\t32736\t32736\t1024\t1\t0\t0\t0\nＮＨＫ総合\t関東広域０\t32736\t32736\t1024\t1\t0\t1\t1\n\n"),
			want: []*edcb.ChannelEntry{nhk},
		},
		{name: "missing columns are zero", in: []byte("A\tB\t1\t2\t3\n"), want: []*edcb.ChannelEntry{{
			ONID: 1, TSID: 2, SID: 3, Name: "A", NetworkName: "B", Type: 0, PartialReception: false, CaptureEPG: false, Search: false,
		}}},
		{name: "id out of range", in: []byte("A\tB\t70000\t2\t3\t1\t0\t1\t1\n"), wantErr: true},
		{name: "not a number", in: []byte("A\tB\tx\t2\t3\t1\t0\t1\t1\n"), wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := edcb.ParseChannelSettings(tt.in)
			if tt.wantErr {
				require.ErrorIs(t, err, edcb.ErrMalformed)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestChannelType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		onid uint16
		want string
	}{
		{onid: 0x7FE0, want: "GR"},
		{onid: 0x7880, want: "GR"},
		{onid: 0x7FE8, want: "GR"},
		{onid: 0x0004, want: "BS"},
		{onid: 0x0006, want: "CS"},
		{onid: 0x0007, want: "CS"},
		{onid: 0x000B, want: "BS4K"},
		{onid: 0x0001, want: "SKY"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, edcb.ChannelType(tt.onid), "%#x", tt.onid)
	}
}

// edcbServer は、実際の EDCB から取った ChSet5、サービス、番組の応答を返すモックの EpgTimerSrv。
func edcbServer(t *testing.T) *fakeServer {
	t.Helper()

	return newFakeServer(t, map[uint32]reply{
		1060: {status: 1, payload: fixture(t, "file_copy_chset5.bin"), stream: nil, hold: false, drop: false},
		1021: {status: 1, payload: fixture(t, "enum_service.bin"), stream: nil, hold: false, drop: false},
		1029: {status: 1, payload: fixture(t, "enum_pg_info_ex.bin"), stream: nil, hold: false, drop: false},
	})
}

func TestTunerServerServices(t *testing.T) {
	t.Parallel()

	services, err := edcb.NewTunerServer(edcbServer(t).client(t), nil).Services(t.Context())
	require.NoError(t, err)

	// ENUM_SERVICE は EPG を読み込んだ 31 サービスだけを返すが、一覧はチャンネルスキャンで拾った 39 サービスにする。
	require.Len(t, services, 39)
	byID := map[int64]*tunerserver.Service{}
	for _, s := range services {
		byID[s.ID] = s
	}
	assert.Equal(t, &tunerserver.Service{
		ID: 3273601024, ServiceID: 1024, NetworkID: 32736, Name: "ＮＨＫ総合１・東京", Type: 1, LogoID: nil,
		// リモコンキー ID は、ENUM_SERVICE から補う。
		RemoteControlKeyID: new(1),
		Channel:            &tunerserver.ChannelRef{Type: "GR", Channel: "32736"},
	}, byID[3273601024])
}

// movedRows は、ChSet5.txt の、TSID が tsids の行を並べる。どれも同じサービス (ID は 400101) の行になる。
func movedRows(tsids ...int) reply {
	var rows strings.Builder
	for _, tsid := range tsids {
		fmt.Fprintf(&rows, "こたつBS%d\tBS Digital\t4\t%d\t101\t1\t0\t1\t1\r\n", tsid, tsid)
	}

	return reply{status: 1, payload: []byte(rows.String()), stream: nil, hold: false, drop: false}
}

// lastStarts は、GET_PG_INFO_MINMAX の応答を組む。lasts は、サービスごとの、最も遅い番組の開始時刻。0 なら番組がないとする。
func lastStarts(lasts ...uint64) reply {
	items := make([]payload, 0, 2*len(lasts))
	for _, last := range lasts {
		if last == 0 {
			items = append(items, payload{}.u64(math.MaxInt64), payload{}.u64(1<<63))
		} else {
			items = append(items, payload{}.u64(1), payload{}.u64(last))
		}
	}

	return reply{status: 1, payload: vector(items...), stream: nil, hold: false, drop: false}
}

// movedServer は、放送波の再編で TSID が変わり、チャンネルの設定に前の TSID の行も残っている TunerServer を返す。
func movedServer(t *testing.T, settings, lasts reply) (*edcb.TunerServer, *fakeServer, *fakeIDs) {
	t.Helper()

	s := streamServer(t, make([]byte, 188), 0)
	s.replies[1060] = settings
	s.replies[1028] = lasts
	ids := &fakeIDs{mu: sync.Mutex{}, used: false, acquired: []edcb.ServiceKey{}, released: []int32{}}

	return edcb.NewTunerServer(s.client(t), &edcb.TunerServerOptions{BonDrivers: nil, NetworkTVIDs: ids, PreemptionCheckInterval: 0}), s, ids
}

const oldTSID, newTSID = 16400, 16528

// TestTunerServerMovedService は、同じサービスの行が 2 つあるとき、EPG が先まである TSID を開くことを確認する。
// 前の TSID では、EDCB がチューナーを開けない。前の TSID の EPG は、更新されないまま 1 週間ほど残る。
func TestTunerServerMovedService(t *testing.T) {
	t.Parallel()

	busy := reply{status: 208, payload: nil, stream: nil, hold: false, drop: false}
	tests := []struct {
		name     string
		settings reply
		lasts    reply
		wantTSID uint16
		// wantAsked は、開く前に、番組の範囲を問い合わせる回数。
		wantAsked int
	}{
		{name: "not moved", settings: movedRows(newTSID), lasts: busy, wantTSID: newTSID, wantAsked: 0},
		{name: "the old row comes first", settings: movedRows(oldTSID, newTSID), lasts: lastStarts(0, 200), wantTSID: newTSID, wantAsked: 1},
		{name: "the old row comes last", settings: movedRows(newTSID, oldTSID), lasts: lastStarts(200, 0), wantTSID: newTSID, wantAsked: 1},
		{name: "the EPG of the old one remains", settings: movedRows(oldTSID, newTSID), lasts: lastStarts(100, 200), wantTSID: newTSID, wantAsked: 1},
		{name: "the EPG of the old one remains and it comes last", settings: movedRows(newTSID, oldTSID), lasts: lastStarts(200, 100), wantTSID: newTSID, wantAsked: 1},
		{name: "moved twice", settings: movedRows(oldTSID, newTSID, 16625), lasts: lastStarts(100, 300, 200), wantTSID: newTSID, wantAsked: 1},
		// 決められなければ、これまでどおり、先にある行を使う。
		{name: "no EPG", settings: movedRows(oldTSID, newTSID), lasts: lastStarts(0, 0), wantTSID: oldTSID, wantAsked: 1},
		{name: "EDCB is busy", settings: movedRows(oldTSID, newTSID), lasts: busy, wantTSID: oldTSID, wantAsked: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server, s, ids := movedServer(t, tt.settings, tt.lasts)
			stream, err := server.OpenServiceStream(t.Context(), 400101, nil)
			require.NoError(t, err)
			require.NoError(t, stream.Close())

			acquired, _ := ids.state()
			assert.Equal(t, []edcb.ServiceKey{{ONID: 4, TSID: tt.wantTSID, SID: 101}}, acquired)
			assert.Equal(t, tt.wantAsked, countCommand(s, 1028))
		})
	}
}

// TestTunerServerMovedServiceBrokenReply は、番組の範囲を読めなければ、前の TSID かもしれない行を開かず、エラーを返すことを確認する。
func TestTunerServerMovedServiceBrokenReply(t *testing.T) {
	t.Parallel()

	server, _, ids := movedServer(t, movedRows(oldTSID, newTSID), lastStarts(200))
	_, err := server.OpenServiceStream(t.Context(), 400101, nil)
	require.Error(t, err)
	acquired, _ := ids.state()
	assert.Empty(t, acquired)
}

// TestTunerServerMovedServiceChannelStream は、TSID を指定して開くときは、同じサービスの行が 2 つあっても、その TSID を開くことを確認する。
func TestTunerServerMovedServiceChannelStream(t *testing.T) {
	t.Parallel()

	for _, tsid := range []uint16{oldTSID, newTSID} {
		server, _, ids := movedServer(t, movedRows(oldTSID, newTSID), lastStarts(100, 200))
		stream, err := server.OpenChannelStream(t.Context(), "BS", strconv.Itoa(int(tsid)), nil)
		require.NoError(t, err)
		require.NoError(t, stream.Close())
		acquired, _ := ids.state()
		assert.Equal(t, []edcb.ServiceKey{{ONID: 4, TSID: tsid, SID: 101}}, acquired)
	}
}

// TestTunerServerServicesListsMovedServiceOnce は、TSID の違う行が残っていても、サービスを 1 つだけ返すことを確認する。
// 同じ ID のサービスを 2 つ返すと、同期のたびにチャンネルが入れ替わる。
func TestTunerServerServicesListsMovedServiceOnce(t *testing.T) {
	t.Parallel()

	loaded := func(tsid uint16, remoteKey uint8) payload {
		return sized(payload{}.u16(4).u16(tsid).u16(101).u8(1).u8(0).str("").str("こたつBS").str("").str("").u8(remoteKey))
	}
	server, s, _ := movedServer(t, movedRows(oldTSID, newTSID), lastStarts(100, 200))
	s.replies[1021] = reply{status: 1, payload: vector(loaded(oldTSID, 1), loaded(newTSID, 2)), stream: nil, hold: false, drop: false}
	services, err := server.Services(t.Context())
	require.NoError(t, err)

	require.Len(t, services, 1)
	assert.Equal(t, int64(400101), services[0].ID)
	assert.Equal(t, "こたつBS16528", services[0].Name)
	assert.Equal(t, strconv.Itoa(newTSID), services[0].Channel.Channel)
	assert.Equal(t, new(2), services[0].RemoteControlKeyID)
}

// TestTunerServerServicesWhenBusyAfterLoaded は、サービスの一覧を読んだ後に EPG の読み込みが始まり、どちらの TSID か決められなければ、
// 前の TSID かもしれないサービスを返さず、ErrBusy を返すことを確認する。
func TestTunerServerServicesWhenBusyAfterLoaded(t *testing.T) {
	t.Parallel()

	busy := reply{status: 208, payload: nil, stream: nil, hold: false, drop: false}
	server, s, _ := movedServer(t, movedRows(oldTSID, newTSID), busy)
	s.replies[1021] = reply{status: 1, payload: vector(), stream: nil, hold: false, drop: false}
	_, err := server.Services(t.Context())
	require.ErrorIs(t, err, edcb.ErrBusy)
}

// TestTunerServerChannelStreamSkipsMovedService は、TSID を指定して開くとき、別の TSID へ移ったサービスの行が先にあっても、
// その TSID に残っているサービスを開くことを確認する。
func TestTunerServerChannelStreamSkipsMovedService(t *testing.T) {
	t.Parallel()

	settings := movedRows(oldTSID, newTSID)
	settings.payload = append(settings.payload, fmt.Sprintf("こたつBS2\tBS Digital\t4\t%d\t102\t1\t0\t1\t1\r\n", oldTSID)...)
	server, _, ids := movedServer(t, settings, lastStarts(100, 200))
	stream, err := server.OpenChannelStream(t.Context(), "BS", strconv.Itoa(oldTSID), nil)
	require.NoError(t, err)
	require.NoError(t, stream.Close())
	acquired, _ := ids.state()
	assert.Equal(t, []edcb.ServiceKey{{ONID: 4, TSID: oldTSID, SID: 102}}, acquired)
}

func TestTunerServerServicesWhenBusy(t *testing.T) {
	t.Parallel()

	// EPG のデータを読み込み終えていなければ、空の一覧にせず、ErrBusy を返す。空の一覧として扱うと、DB のサービスを消してしまう。
	s := newFakeServer(t, map[uint32]reply{
		1060: {status: 1, payload: fixture(t, "file_copy_chset5.bin"), stream: nil, hold: false, drop: false},
		1021: {status: 208, payload: nil, stream: nil, hold: false, drop: false},
	})
	_, err := edcb.NewTunerServer(s.client(t), nil).Services(t.Context())
	require.ErrorIs(t, err, edcb.ErrBusy)
}

func TestTunerServerPrograms(t *testing.T) {
	t.Parallel()

	s := edcbServer(t)
	programs, err := edcb.NewTunerServer(s.client(t), nil).Programs(t.Context(), nil)
	require.NoError(t, err)

	require.Len(t, programs, 5)
	p := programs[0]
	// 番組名と概要は、テストの材料ではマスク文字になっている。
	assert.Equal(t, int64(327360102413578), p.ID)
	assert.Equal(t, 13578, p.EventID)
	assert.Equal(t, 1024, p.ServiceID)
	assert.Equal(t, 32736, p.NetworkID)
	assert.Equal(t, time.Date(2026, 11, 13, 14, 0, 0, 0, time.UTC).UnixMilli(), p.StartAt)
	assert.Equal(t, (30 * time.Minute).Milliseconds(), p.Duration)
	assert.True(t, p.IsFree)
	assert.NotEmpty(t, p.Name)
	assert.Equal(t, []*domain.Genre{{Lv1: 5, Lv2: 15, Un1: 15, Un2: 15}, {Lv1: 8, Lv2: 2, Un1: 15, Un2: 15}, {Lv1: 8, Lv2: 4, Un1: 15, Un2: 15}}, p.Genres)
	assert.Equal(t, []*domain.Audio{{ComponentType: 3, ComponentTag: new(0x10), IsMain: true, SamplingRate: 48000, Langs: []string{}}}, p.Audios)
	assert.Equal(t, &tunerserver.Video{Resolution: "1080i"}, p.Video)
	// 共有のイベントグループは、Mirakurun と同じく、ネットワーク ID を持たない。
	assert.Equal(t, []*domain.RelatedItem{
		{Type: "shared", NetworkID: 0, ServiceID: 1024, EventID: 13578},
		{Type: "shared", NetworkID: 0, ServiceID: 1025, EventID: 13578},
	}, p.RelatedItems)
	assert.Nil(t, p.Series)
	// 全件を取得するときは、すべてのサービスを取得する要求を送る。
	assert.Equal(t, []uint32{1029}, commands(s.received()))
}

func TestTunerServerProgramsOfService(t *testing.T) {
	t.Parallel()

	s := edcbServer(t)
	programs, err := edcb.NewTunerServer(s.client(t), nil).Programs(t.Context(), &tunerserver.ProgramsQuery{NetworkID: 32736, ServiceID: 1024, EventID: 13583})
	require.NoError(t, err)

	// 番組 ID は、要求ではなく、受け取った後で絞る。
	require.Len(t, programs, 1)
	assert.Equal(t, 13583, programs[0].EventID)
	// サービスを絞るときは、チャンネルの設定から TSID を取得して、そのサービスだけを取得する。
	received := s.received()
	assert.Equal(t, []uint32{1060, 1029}, commands(received))
	assert.Equal(t, fromHex(t, "28000000040000000000000000000000"+"0004e07fe07f0000"+"0000000000000000"+"ffffffffffffff7f"), received[1].body)
}

func TestTunerServerProgramsOfUnknownService(t *testing.T) {
	t.Parallel()

	s := edcbServer(t)
	programs, err := edcb.NewTunerServer(s.client(t), nil).Programs(t.Context(), &tunerserver.ProgramsQuery{NetworkID: 1, ServiceID: 2, EventID: 0})
	require.NoError(t, err)
	assert.Empty(t, programs)
	assert.Equal(t, []uint32{1060}, commands(s.received()))
}

func commands(requests []request) []uint32 {
	out := make([]uint32, 0, len(requests))
	for _, r := range requests {
		out = append(out, r.command)
	}

	return out
}

// event は、EPGDB_EVENT_INFO を組む。name が空なら、番組名などを持たない (サブチャンネルの番組)。
// shared は、共有のイベントグループで指す番組の SID と番組 ID の組を並べたもの。
func event(sid, eid uint16, name string, shared ...uint16) payload {
	body := payload{}.u16(32736).u16(32736).u16(sid).u16(eid).u8(1)
	for _, v := range []uint16{2026, 11, 5, 13, 21, 0, 0, 0} {
		body = body.u16(v)
	}
	body = body.u8(1).u32(1800)
	short, genres := sized(nil), sized(nil)
	if name != "" {
		short = sized(payload{}.str(name).str("概要"))
		genres = sized(vector(sized(payload{}.u8(7).u8(0).u8(0xF).u8(0xF))))
	}
	body = body.append(short).append(sized(nil)).append(genres).append(sized(nil)).append(sized(nil))
	group := sized(nil)
	if len(shared) > 0 {
		refs := []payload{}
		for i := 0; i+1 < len(shared); i += 2 {
			refs = append(refs, sized(payload{}.u16(32736).u16(32736).u16(shared[i]).u16(shared[i+1])))
		}
		group = sized(payload{}.u8(1).append(vector(refs...)))
	}

	return sized(body.append(group).append(sized(nil)).u8(0))
}

// serviceEvents は、EPGDB_SERVICE_EVENT_INFO を組む。
func serviceEvents(sid uint16, events ...payload) payload {
	info := sized(payload{}.u16(32736).u16(32736).u16(sid).u8(1).u8(0).str("").str("").str("").str("").u8(1))

	return sized(info.append(vector(events...)))
}

func TestTunerServerProgramsShareDetails(t *testing.T) {
	t.Parallel()

	// サブチャンネル (1025) の番組 100 は、メインのチャンネル (1024) の番組 100 を指す共有のイベントグループだけを持つ。
	// 番組 200 は、何も指さない。
	main := serviceEvents(1024, event(1024, 100, "ニュース", 1024, 100, 1025, 100))
	sub := serviceEvents(1025, event(1025, 100, "", 1024, 100, 1025, 100), event(1025, 200, ""))
	chSet := []byte("総合\t関東\t32736\t32736\t1024\t1\t0\t1\t1\n総合２\t関東\t32736\t32736\t1025\t1\t0\t1\t1\n")
	tests := []struct {
		name   string
		query  *tunerserver.ProgramsQuery
		events []reply
		want   []uint32
	}{
		{
			name:   "all services",
			query:  nil,
			events: []reply{{status: 1, payload: vector(main, sub), stream: nil, hold: false, drop: false}},
			want:   []uint32{1029},
		},
		{
			// サブチャンネルだけを引いたときは、指す先のメインのチャンネルの番組も引く。
			name:  "sub-channel only",
			query: &tunerserver.ProgramsQuery{NetworkID: 32736, ServiceID: 1025, EventID: 0},
			events: []reply{
				{status: 1, payload: vector(sub), stream: nil, hold: false, drop: false},
				{status: 1, payload: vector(main), stream: nil, hold: false, drop: false},
			},
			want: []uint32{1060, 1029, 1029},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer(t, map[uint32]reply{1060: {status: 1, payload: chSet, stream: nil, hold: false, drop: false}})
			s.queued[1029] = tt.events
			programs, err := edcb.NewTunerServer(s.client(t), nil).Programs(t.Context(), tt.query)
			require.NoError(t, err)

			byID := map[int64]*tunerserver.Program{}
			for _, p := range programs {
				byID[p.ID] = p
			}
			shared := byID[(32736*100000+1025)*100000+100]
			require.NotNil(t, shared)
			assert.Equal(t, "ニュース", shared.Name)
			assert.Equal(t, "概要", shared.Description)
			assert.Equal(t, []*domain.Genre{{Lv1: 7, Lv2: 0, Un1: 15, Un2: 15}}, shared.Genres)
			// 指す先のない番組は、文を持たないまま返す。
			alone := byID[(32736*100000+1025)*100000+200]
			require.NotNil(t, alone)
			assert.Empty(t, alone.Name)
			assert.Nil(t, alone.Genres)
			assert.Equal(t, tt.want, commands(s.received()))
		})
	}
}

// bsEvent は BS のサービスの番組。
type bsEvent struct {
	eid  uint16
	name string
	// day は、開始時刻の日 (2026 年 11 月)。
	day uint16
	// source は共有のイベントグループで指す番組。nil なら、何も指さない。
	source *edcb.EventRef
}

// bsEvents は、TSID が tsid の BS のサービス sid の、EPGDB_SERVICE_EVENT_INFO を組む。
func bsEvents(tsid, sid uint16, events ...bsEvent) payload {
	items := make([]payload, 0, len(events))
	for _, e := range events {
		body := payload{}.u16(4).u16(tsid).u16(sid).u16(e.eid).u8(1)
		for _, v := range []uint16{2026, 11, 0, e.day, 21, 0, 0, 0} {
			body = body.u16(v)
		}
		body = body.u8(1).u32(1800)
		short, group := sized(nil), sized(nil)
		if e.name != "" {
			short = sized(payload{}.str(e.name).str("概要"))
		}
		if e.source != nil {
			ref := sized(payload{}.u16(e.source.ONID).u16(e.source.TSID).u16(e.source.SID).u16(e.source.EventID))
			group = sized(payload{}.u8(1).append(vector(ref)))
		}
		body = body.append(short).append(sized(nil)).append(sized(nil)).append(sized(nil)).append(sized(nil))
		items = append(items, sized(body.append(group).append(sized(nil)).u8(0)))
	}
	info := sized(payload{}.u16(4).u16(tsid).u16(sid).u8(1).u8(0).str("").str("").str("").str("").u8(1))

	return sized(info.append(vector(items...)))
}

// newName は、番組が変わった後の、新しい TSID の EPG にある番組名。
const newName = "変更後"

// TestTunerServerProgramsOfMovedService は、放送波の再編で TSID が変わり、前の TSID の EPG が残っていても、
// 番組を、EPG が先まである TSID からだけ返すことを確認する。
// 番組の ID は TSID を含まないので、両方を返すと、同期のたびに、同じ番組の時刻と番組名が新旧で入れ替わる。
func TestTunerServerProgramsOfMovedService(t *testing.T) {
	t.Parallel()

	const newOnlyName = "新しい番組表だけ"
	oldEvents := bsEvents(oldTSID, 101, bsEvent{eid: 500, name: "変更前", day: 13}, bsEvent{eid: 501, name: "前の番組表だけ", day: 14})
	newEvents := bsEvents(newTSID, 101, bsEvent{eid: 500, name: newName, day: 14}, bsEvent{eid: 502, name: newOnlyName, day: 20})
	tests := []struct {
		name  string
		list  []payload
		query *tunerserver.ProgramsQuery
		want  map[int64]string
	}{
		{
			name: "the old TSID comes first", list: []payload{oldEvents, newEvents}, query: nil,
			want: map[int64]string{40010100500: newName, 40010100502: newOnlyName},
		},
		{
			name: "the old TSID comes last", list: []payload{newEvents, oldEvents}, query: nil,
			want: map[int64]string{40010100500: newName, 40010100502: newOnlyName},
		},
		{
			name: "narrowed by event ID", list: []payload{oldEvents, newEvents}, query: &tunerserver.ProgramsQuery{NetworkID: 0, ServiceID: 0, EventID: 500},
			want: map[int64]string{40010100500: newName},
		},
		{
			// 移っていないサービスの番組は、ほかのサービスが移っていても、すべて返す。
			name: "another service stays", list: []payload{oldEvents, bsEvents(oldTSID, 102, bsEvent{eid: 500, name: "別のサービス", day: 13}), newEvents}, query: nil,
			want: map[int64]string{40010100500: newName, 40010100502: newOnlyName, 40010200500: "別のサービス"},
		},
		{
			// 前の TSID の番組は返さないが、ほかのサービスの番組が共有で指していれば、文をコピーする元にする。
			name: "another service shares the old event",
			list: []payload{
				oldEvents, newEvents,
				bsEvents(oldTSID, 102, bsEvent{eid: 501, name: "", day: 14, source: &edcb.EventRef{ONID: 4, TSID: oldTSID, SID: 101, EventID: 501}}),
			},
			query: nil,
			want:  map[int64]string{40010100500: newName, 40010100502: newOnlyName, 40010200501: "前の番組表だけ"},
		},
		{
			// スキャンし直すまでは、新しい TSID がチャンネルの設定にない。その TSID の番組しかなければ、その番組を返す。
			name: "only the new TSID", list: []payload{newEvents}, query: nil,
			want: map[int64]string{40010100500: newName, 40010100502: newOnlyName},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer(t, map[uint32]reply{1029: {status: 1, payload: vector(tt.list...), stream: nil, hold: false, drop: false}})
			programs, err := edcb.NewTunerServer(s.client(t), nil).Programs(t.Context(), tt.query)
			require.NoError(t, err)

			got := make(map[int64]string, len(programs))
			for _, p := range programs {
				got[p.ID] = p.Name
			}
			assert.Equal(t, tt.want, got)
			assert.Len(t, programs, len(tt.want), "each program is returned once")
		})
	}
}

// TestTunerServerProgramsOfMovedServiceByService は、サービスを絞ったときも、サービスの一覧と同じく、EPG が先まである TSID だけを取得することを確認する。
// どちらの TSID か決められなければ、前の TSID かもしれない番組を返さず、ErrBusy を返す。
func TestTunerServerProgramsOfMovedServiceByService(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		lasts   reply
		wantErr error
		want    []uint32
	}{
		{name: "loaded", lasts: lastStarts(100, 200), wantErr: nil, want: []uint32{1060, 1028, 1029}},
		{name: "not loaded", lasts: reply{status: 208, payload: nil, stream: nil, hold: false, drop: false}, wantErr: edcb.ErrBusy, want: []uint32{1060, 1028}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server, s, _ := movedServer(t, movedRows(oldTSID, newTSID), tt.lasts)
			s.replies[1029] = reply{status: 1, payload: vector(bsEvents(newTSID, 101, bsEvent{eid: 500, name: newName, day: 14})), stream: nil, hold: false, drop: false}
			programs, err := server.Programs(t.Context(), &tunerserver.ProgramsQuery{NetworkID: 4, ServiceID: 101, EventID: 0})
			require.ErrorIs(t, err, tt.wantErr)
			received := s.received()
			require.Equal(t, tt.want, commands(received))
			if tt.wantErr != nil {
				return
			}
			require.Len(t, programs, 1)
			// 要求には新しい TSID のサービスだけを並べる。
			assert.Equal(t, fromHex(t, "28000000040000000000000000000000"+"6500904004000000"+"0000000000000000"+"ffffffffffffff7f"), received[2].body)
		})
	}
}

func TestTunerServerProgramsRestoresText(t *testing.T) {
	t.Parallel()

	// EDCB は、追加記号を角括弧の形に、〜と—を CP932 の文字に置き換え、改行を CRLF で返す。
	// 同じ形が複数の記号に当たる「[三]」は、戻さない。
	list := vector(serviceEvents(1024, event(1024, 100, "ニュース[字][三]～―\r\n続き")))
	s := newFakeServer(t, map[uint32]reply{1029: {status: 1, payload: list, stream: nil, hold: false, drop: false}})
	programs, err := edcb.NewTunerServer(s.client(t), nil).Programs(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, programs, 1)
	assert.Equal(t, "ニュース🈑[三]〜—\n続き", programs[0].Name)
}

func TestTunerServerOnAirPrograms(t *testing.T) {
	t.Parallel()

	s := newFakeServer(t, map[uint32]reply{})
	programs, err := edcb.NewTunerServer(s.client(t), nil).OnAirPrograms(t.Context())
	require.NoError(t, err)
	assert.Empty(t, programs)
	assert.Empty(t, s.received())
}
