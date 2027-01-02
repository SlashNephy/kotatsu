package epg_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
)

const (
	// mainSID と subSID は、同じ TS のメインチャンネルとサブチャンネルのサービスの ID。
	mainSID = 1024
	subSID  = 1025
	// relaySID は、同じネットワークの別のチャンネル (中継局など) のサービスの ID。
	relaySID = 1026
	// radioSID は、同じ TS の音声のサービスの ID。
	radioSID = 1027
	// bsNetwork は、BS のネットワーク ID。
	bsNetwork = 4
	// digitalTV は、テレビのサービスの種別。
	digitalTV = 0x01
	// digitalRadio は、音声のサービスの種別。
	digitalRadio = 0x02
)

// newService は、チャンネル channel のテレビのサービスを返す。
func newService(networkID, sid int, channel string) *tunerserver.Service {
	channelType := "GR"
	if networkID == bsNetwork {
		channelType = "BS"
	}

	return &tunerserver.Service{
		ID: int64(networkID)*epg.ServiceIDBase + int64(sid), ServiceID: sid, NetworkID: networkID, Name: "こたつテスト", Type: digitalTV,
		LogoID: nil, RemoteControlKeyID: nil, Channel: &tunerserver.ChannelRef{Type: channelType, Channel: channel},
	}
}

// TestInferSharedEvents は、イベント共有の記述子がない番組を、同じ番組とみなす条件を確認する (設計書 3.3、#1024)。
func TestInferSharedEvents(t *testing.T) {
	t.Parallel()

	program := func(networkID, sid, eventID int, modify ...func(p *tunerserver.Program)) *tunerserver.Program {
		p := &tunerserver.Program{
			NetworkID: networkID, ServiceID: sid, EventID: eventID, StartAt: 1_000_000, Duration: 180_000, Name: "同じ番組名",
			RelatedItems: []*domain.RelatedItem{},
		}
		for _, m := range modify {
			m(p)
		}

		return p
	}
	shared := func(sid, eventID int) *domain.RelatedItem {
		return &domain.RelatedItem{Type: relatedShared, NetworkID: 0, ServiceID: sid, EventID: eventID}
	}
	relay := &domain.RelatedItem{Type: "relay", NetworkID: 0, ServiceID: relaySID, EventID: 9}
	// radio は、メインチャンネルと同じ TS の、種別の違うサービス。
	radio := newService(grNetworkID, radioSID, "27")
	radio.Type = digitalRadio
	services := []*tunerserver.Service{
		radio, newService(grNetworkID+1, mainSID, "27"),
		newService(grNetworkID, mainSID, "27"), newService(grNetworkID, subSID, "27"), newService(grNetworkID, relaySID, "28"),
		newService(bsNetwork, 101, "BS15_0"), newService(bsNetwork, 102, "BS15_0"),
	}

	tests := []struct {
		name     string
		programs []*tunerserver.Program
		// want は、番組ごとの related_items。
		want [][]*domain.RelatedItem
	}{
		{
			name:     "同じ TS で、開始、長さ、番組名が同じなら、互いを足す",
			programs: []*tunerserver.Program{program(grNetworkID, mainSID, 1), program(grNetworkID, subSID, 2)},
			want:     [][]*domain.RelatedItem{{shared(subSID, 2)}, {shared(mainSID, 1)}},
		},
		{
			name: "イベントリレーの関連は残して足す",
			programs: []*tunerserver.Program{
				program(grNetworkID, mainSID, 1, func(p *tunerserver.Program) { p.RelatedItems = []*domain.RelatedItem{relay} }), program(grNetworkID, subSID, 2),
			},
			want: [][]*domain.RelatedItem{{relay, shared(subSID, 2)}, {shared(mainSID, 1)}},
		},
		{
			name:     "番組名が違う",
			programs: []*tunerserver.Program{program(grNetworkID, mainSID, 1), program(grNetworkID, subSID, 2, func(p *tunerserver.Program) { p.Name = "別の番組名" })},
			want:     [][]*domain.RelatedItem{{}, {}},
		},
		{
			name: "番組名が空",
			programs: []*tunerserver.Program{
				program(grNetworkID, mainSID, 1, func(p *tunerserver.Program) { p.Name = "" }), program(grNetworkID, subSID, 2, func(p *tunerserver.Program) { p.Name = "" }),
			},
			want: [][]*domain.RelatedItem{{}, {}},
		},
		{
			name:     "開始が違う",
			programs: []*tunerserver.Program{program(grNetworkID, mainSID, 1), program(grNetworkID, subSID, 2, func(p *tunerserver.Program) { p.StartAt++ })},
			want:     [][]*domain.RelatedItem{{}, {}},
		},
		{
			name:     "長さが違う",
			programs: []*tunerserver.Program{program(grNetworkID, mainSID, 1), program(grNetworkID, subSID, 2, func(p *tunerserver.Program) { p.Duration++ })},
			want:     [][]*domain.RelatedItem{{}, {}},
		},
		{
			name: "記述子のある番組は、上流のとおりにする",
			programs: []*tunerserver.Program{
				program(grNetworkID, mainSID, 1), program(grNetworkID, subSID, 2, func(p *tunerserver.Program) { p.RelatedItems = []*domain.RelatedItem{shared(mainSID, 1)} }),
			},
			want: [][]*domain.RelatedItem{{}, {shared(mainSID, 1)}},
		},
		{
			name:     "同じネットワークの別のチャンネル",
			programs: []*tunerserver.Program{program(grNetworkID, mainSID, 1), program(grNetworkID, relaySID, 2)},
			want:     [][]*domain.RelatedItem{{}, {}},
		},
		{
			name:     "同じ番号のチャンネルでも、ネットワークが違う",
			programs: []*tunerserver.Program{program(grNetworkID, mainSID, 1), program(grNetworkID+1, mainSID, 2)},
			want:     [][]*domain.RelatedItem{{}, {}},
		},
		{
			name:     "同じ TS でも、サービスの種別が違う",
			programs: []*tunerserver.Program{program(grNetworkID, mainSID, 1), program(grNetworkID, radioSID, 2)},
			want:     [][]*domain.RelatedItem{{}, {}},
		},
		{
			name:     "BS は、同じ TS に別の放送局のサービスが入るので、足さない",
			programs: []*tunerserver.Program{program(bsNetwork, 101, 1), program(bsNetwork, 102, 2)},
			want:     [][]*domain.RelatedItem{{}, {}},
		},
		{
			name:     "同じサービスに 2 つあれば、どれと同じか決められないので、足さない",
			programs: []*tunerserver.Program{program(grNetworkID, mainSID, 1), program(grNetworkID, mainSID, 3), program(grNetworkID, subSID, 2)},
			want:     [][]*domain.RelatedItem{{}, {}, {}},
		},
		{
			name:     "上流にも DB にもないサービス",
			programs: []*tunerserver.Program{program(grNetworkID, mainSID, 1), program(grNetworkID, 1099, 2)},
			want:     [][]*domain.RelatedItem{{}, {}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			before := make([][]*domain.RelatedItem, 0, len(tt.programs))
			for _, p := range tt.programs {
				before = append(before, p.RelatedItems)
			}
			assert.Equal(t, tt.want, relatedItems(epg.InferSharedEvents(tt.programs, services, nil)))
			assert.Equal(t, before, relatedItems(tt.programs), "the programs passed in are not modified")
		})
	}
}

// TestInferSharedEventsWithStoredServices は、上流の一覧にないサービスは DB の行で補い、両方にあれば上流のチャンネルで比較することを確認する。
func TestInferSharedEventsWithStoredServices(t *testing.T) {
	t.Parallel()

	program := func(sid, eventID int) *tunerserver.Program {
		return &tunerserver.Program{NetworkID: grNetworkID, ServiceID: sid, EventID: eventID, StartAt: 1, Duration: 1, Name: "同じ番組名"}
	}
	row := func(sid int, channel string) sqlc.ListServicesRow {
		return epg.ServiceRow(newService(grNetworkID, sid, channel))
	}
	tests := []struct {
		name     string
		upstream []*tunerserver.Service
		stored   []sqlc.ListServicesRow
		want     bool
	}{
		{name: "DB の行で補う", upstream: []*tunerserver.Service{newService(grNetworkID, mainSID, "27")}, stored: []sqlc.ListServicesRow{row(subSID, "27")}, want: true},
		{
			name:     "DB の行が古ければ、上流のチャンネルを使う",
			upstream: []*tunerserver.Service{newService(grNetworkID, mainSID, "27"), newService(grNetworkID, subSID, "28")},
			stored:   []sqlc.ListServicesRow{row(mainSID, "27"), row(subSID, "27")}, want: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			for _, items := range relatedItems(epg.InferSharedEvents([]*tunerserver.Program{program(mainSID, 1), program(subSID, 2)}, tt.upstream, tt.stored)) {
				assert.Equal(t, tt.want, len(items) == 1)
			}
		})
	}
}

// relatedItems は、番組ごとの related_items を返す。
func relatedItems(programs []*tunerserver.Program) [][]*domain.RelatedItem {
	items := make([][]*domain.RelatedItem, 0, len(programs))
	for _, p := range programs {
		items = append(items, p.RelatedItems)
	}

	return items
}

// TestDiffServices は、変わったサービスだけを書き、上流が 1 つも返さなければ消えたかどうかを決めないことを確認する。
func TestDiffServices(t *testing.T) {
	t.Parallel()

	first, second := newService(grNetworkID, mainSID, "27"), newService(grNetworkID, subSID, "27")
	moved := newService(grNetworkID, mainSID, "28")
	withLogo := newService(grNetworkID, mainSID, "27")
	withLogo.LogoID = new(1)
	withoutChannel := newService(grNetworkID, mainSID, "27")
	withoutChannel.Channel = nil
	data := newService(grNetworkID, subSID, "27")
	data.Type = 0xC0

	tests := []struct {
		name        string
		upstream    []*tunerserver.Service
		current     []*tunerserver.Service
		wantUpserts []*tunerserver.Service
		wantPresent []int64
	}{
		{name: "新しいサービスだけを書く", upstream: []*tunerserver.Service{first, second}, current: []*tunerserver.Service{first}, wantUpserts: []*tunerserver.Service{second}, wantPresent: []int64{first.ID, second.ID}},
		{name: "同じなら書かない", upstream: []*tunerserver.Service{first}, current: []*tunerserver.Service{first}, wantUpserts: []*tunerserver.Service{}, wantPresent: []int64{first.ID}},
		// 行はポインタのカラムを持つので、別に読んだ同じ値を、変わったとみなさないことを確認する。
		{name: "ロゴの ID が同じなら書かない", upstream: []*tunerserver.Service{withLogo}, current: []*tunerserver.Service{withLogo}, wantUpserts: []*tunerserver.Service{}, wantPresent: []int64{first.ID}},
		{name: "チャンネルが変わった", upstream: []*tunerserver.Service{moved}, current: []*tunerserver.Service{first}, wantUpserts: []*tunerserver.Service{moved}, wantPresent: []int64{first.ID}},
		{name: "ロゴの ID が決まった", upstream: []*tunerserver.Service{withLogo}, current: []*tunerserver.Service{first}, wantUpserts: []*tunerserver.Service{withLogo}, wantPresent: []int64{first.ID}},
		{name: "上流から消えたサービスは、上流にあるサービスに入れない", upstream: []*tunerserver.Service{second}, current: []*tunerserver.Service{first, second}, wantUpserts: []*tunerserver.Service{}, wantPresent: []int64{second.ID}},
		{name: "上流が 1 つも返さなければ、消えたかどうかを決めない", upstream: []*tunerserver.Service{}, current: []*tunerserver.Service{first}, wantUpserts: []*tunerserver.Service{}, wantPresent: nil},
		{name: "チャンネルのないサービスと、映像も音声もないサービスは取り込まない", upstream: []*tunerserver.Service{withoutChannel, data}, wantUpserts: []*tunerserver.Service{}, wantPresent: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			current := make([]sqlc.ListServicesRow, 0, len(tt.current))
			for _, service := range tt.current {
				current = append(current, epg.ServiceRow(service))
			}
			upserts, present := epg.DiffServices(tt.upstream, current)
			assert.Equal(t, tt.wantUpserts, upserts)
			assert.Equal(t, tt.wantPresent, present)
		})
	}
}
