package edcb_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/edcb"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
)

func TestParseLogoMap(t *testing.T) {
	t.Parallel()

	// 前後のセクションのキー、壊れた行、範囲外のロゴの ID は読み飛ばす。
	data := []byte("\xEF\xBB\xBF[Other]\r\n7FE00400=9\r\n[LogoIDMap]\r\n7FE00400=0\r\n7fe10408 = 8\r\nbroken=1\r\n7FE00401=x\r\n" +
		"7FE00402=-1\r\n7FE00403=65536\r\n[Next]\r\n7FE00404=1\r\n")
	assert.Equal(t, map[edcb.ServiceKey]int{
		{ONID: 0x7FE0, TSID: 0, SID: 0x0400}: 0,
		{ONID: 0x7FE1, TSID: 0, SID: 0x0408}: 8,
	}, edcb.ParseLogoMap(data))
}

// logoMapFile は、EDCB がサービスとロゴの ID の対応を書くファイル。
const logoMapFile = "LogoData.ini"

// logoMapData は、サービス 3273601024 のロゴの ID を 3 とする LogoData.ini。
const logoMapData = "[LogoIDMap]\r\n7FE00400=3\r\n"

// files は、FILE_COPY2 の応答 (バージョンと FILE_DATA の配列) を組む。
func files(items ...[2]string) reply {
	list := make([]payload, 0, len(items))
	for _, item := range items {
		list = append(list, sized(payload{}.str(item[0]).u32(dword(len(item[1]))).u32(0).append(payload(item[1]))))
	}

	return reply{status: 1, payload: payload{}.u16(5).append(vector(list...)), stream: nil, hold: false, drop: false}
}

func TestTunerServerServiceLogo(t *testing.T) {
	t.Parallel()

	logoMap := [2]string{logoMapFile, logoMapData}
	tests := []struct {
		name    string
		replies []reply
		id      int64
		want    []byte
		wantErr error
	}{
		{
			// 種類 2 と 0 しかなければ、望ましい順で先の 2 を返す。
			name: "preferred type",
			replies: []reply{files(logoMap), files(
				[2]string{`LogoData\7fe0_003_000_05.png`, ""}, [2]string{`LogoData\7fe0_003_000_02.png`, "png2"},
				[2]string{`LogoData\7fe0_003_000_04.png`, ""}, [2]string{`LogoData\7fe0_003_000_01.png`, ""},
				[2]string{`LogoData\7fe0_003_000_03.png`, ""}, [2]string{`LogoData\7fe0_003_000_00.png`, "png0"},
			)},
			id: 3273601024, want: []byte("png2"), wantErr: nil,
		},
		{name: "unknown service", replies: []reply{files(logoMap)}, id: 3273601025, want: nil, wantErr: tunerserver.ErrLogoUnavailable},
		// EDCB がロゴを集めていなければ、LogoData.ini は空になる。
		{name: "no logo map", replies: []reply{files([2]string{logoMapFile, ""})}, id: 3273601024, want: nil, wantErr: tunerserver.ErrLogoUnavailable},
		{name: "no image", replies: []reply{files(logoMap), files()}, id: 3273601024, want: nil, wantErr: tunerserver.ErrLogoUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newFakeServer(t, map[uint32]reply{})
			s.queued[2060] = tt.replies
			got, err := edcb.NewTunerServer(s.client(t), nil).ServiceLogo(t.Context(), tt.id)
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestTunerServerServiceLogoCachesMap(t *testing.T) {
	t.Parallel()

	// ロゴの ID の対応は、読み直す間隔の間、読み直さない。
	s := newFakeServer(t, map[uint32]reply{})
	s.queued[2060] = []reply{files([2]string{logoMapFile, ""})}
	server := edcb.NewTunerServer(s.client(t), nil)
	for range 3 {
		_, err := server.ServiceLogo(t.Context(), 3273601024)
		require.ErrorIs(t, err, tunerserver.ErrLogoUnavailable)
	}
	assert.Equal(t, []uint32{2060}, commands(s.received()))
}

// logoServices は、テストの ChSet5 にあり、同じ TS を分け合う 2 つのサービスのロゴの ID を返す。
func logoServices(t *testing.T, server *edcb.TunerServer) (*int, *int) {
	t.Helper()

	services, err := server.Services(t.Context())
	require.NoError(t, err)
	byID := map[int64]*tunerserver.Service{}
	for _, service := range services {
		byID[service.ID] = service
	}
	require.Contains(t, byID, int64(3273601024))
	require.Contains(t, byID, int64(3273601025))

	return byID[3273601024].LogoID, byID[3273601025].LogoID
}

// TestTunerServerServicesLogoID は、サービスのロゴの ID を LogoData.ini の対応から補い、対応を読めなくても、
// サービスの一覧は返すことを確認する (#1537)。ロゴの ID がなければ、画面はロゴを出さない。
func TestTunerServerServicesLogoID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// logoMap は、LogoData.ini を読む FILE_COPY2 の応答。
		logoMap reply
		want    *int
	}{
		{name: "mapped", logoMap: files([2]string{logoMapFile, logoMapData}), want: new(3)},
		// 0 もロゴの ID として扱う。
		{name: "mapped to zero", logoMap: files([2]string{logoMapFile, "[LogoIDMap]\r\n7FE00400=0\r\n"}), want: new(0)},
		// EDCB がロゴを集めていなければ、LogoData.ini は空になる。
		{name: "no logo map", logoMap: files([2]string{logoMapFile, ""}), want: nil},
		{name: "unreadable logo map", logoMap: reply{status: 0, payload: nil, stream: nil, hold: false, drop: true}, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := edcbServer(t)
			s.queued[2060] = []reply{tt.logoMap}
			got, other := logoServices(t, edcb.NewTunerServer(s.client(t), nil))
			assert.Equal(t, tt.want, got)
			// 対応のないサービスは、ロゴの ID を持たない。
			assert.Nil(t, other)
		})
	}
}

// TestTunerServerServicesKeepLogoID は、読み直す間隔が過ぎて LogoData.ini を読み直せなくても、前に読んだロゴの ID を
// 使い続けることを確認する。消すと、EDCB に一時的に届かないだけで、ロゴが出なくなる。
func TestTunerServerServicesKeepLogoID(t *testing.T) {
	t.Parallel()

	s := edcbServer(t)
	s.queued[2060] = []reply{
		files([2]string{logoMapFile, logoMapData}),
		{status: 0, payload: nil, stream: nil, hold: false, drop: true},
	}
	clk := clocktest.NewFake(jstNovember(16, 13, 0, 0))
	server := edcb.NewTunerServer(s.client(t), &edcb.TunerServerOptions{Clock: clk})
	for range 2 {
		got, _ := logoServices(t, server)
		assert.Equal(t, new(3), got)
		clk.Advance(time.Hour)
	}
	assert.Equal(t, 2, countCommand(s, 2060), "reads LogoData.ini again after the interval")
}
