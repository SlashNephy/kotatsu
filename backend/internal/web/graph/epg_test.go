package graph_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

// syncEPG は、偽チューナーサーバーの EPG (12:10 の時点、11:00 から 30 分ごとの番組) を DB に取り込む。
func (f *fixture) syncEPG(tb testing.TB) {
	tb.Helper()

	server := httptest.NewServer(faketuner.New(faketuner.DefaultOptions(testNow(), nil)))
	tb.Cleanup(server.Close)
	client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
	require.NoError(tb, err)
	_, err = epg.NewReconciler(f.pool, client, clocktest.NewFake(testNow()), func(context.Context, pgx.Tx) error { return nil }).SyncAll(tb.Context())
	require.NoError(tb, err)
}

const (
	noon             = "2026-10-10T12:00:00Z"
	onePM            = "2026-10-10T13:00:00Z"
	codeBadUserInput = "BAD_USER_INPUT"
	codeNotFound     = "NOT_FOUND"
	codeForbidden    = "FORBIDDEN"
	// fieldName は、番組名を照合するキーワードの項目。
	fieldName = "NAME"
	// keywordMatchAny は、いずれかのキーワードに一致すればよい照合のしかた。
	keywordMatchAny = "ANY"
	// testUsername は、newFixture がログインさせるユーザーの名前。
	testUsername = "kotatsu"
	// GraphQL の変数の名前。
	varInput      = "input"
	varFirst      = "first"
	varConditions = "conditions"
	varEnabled    = "enabled"
	varServices   = "services"
	// subServiceName は、偽チューナーサーバーの、こたつテスト1のサブチャンネルの名前。
	subServiceName = "こたつテスト1 サブ"
	// testUserAgent は、テストのリクエストの User-Agent。監査ログに残ることを確認するのに使う。
	testUserAgent = "kotatsu-test/1.0"
)

type gqlResponse struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message    string `json:"message"`
		Extensions struct {
			Code string `json:"code"`
			// Reason は、パスワードの規定に当たった理由。
			Reason string `json:"reason"`
			// InvalidKeywords は、条件のキーワードの行の誤り (#2545)。
			InvalidKeywords []struct {
				List   string `json:"list"`
				Index  int    `json:"index"`
				Reason string `json:"reason"`
			} `json:"invalidKeywords"`
		} `json:"extensions"`
	} `json:"errors"`
}

// query は、ログイン済みのユーザーとして GraphQL を叩き、data を v に読む。エラーがあれば、そのエラーコードを返す。
// extensions.reason があれば、エラーコードに「:理由」を付ける。extensions.invalidKeywords があれば、行ごとに「:一覧[位置]」を付ける
// (行の理由は空でないことだけを確認し、コードには含めない)。
func (f *fixture) query(tb testing.TB, query string, variables any, v any) []string {
	tb.Helper()

	body, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	require.NoError(tb, err)
	req, err := http.NewRequestWithContext(tb.Context(), http.MethodPost, f.server.URL+"/graphql", bytes.NewReader(body))
	require.NoError(tb, err)
	req.Header.Set("Content-Type", contentTypeJSON)
	req.Header.Set("Cookie", auth.CookieName+"="+f.token)
	req.Header.Set("User-Agent", testUserAgent)
	resp, err := httpclienttest.New(tb).Do(req)
	require.NoError(tb, err)
	defer func() {
		_ = resp.Body.Close()
	}()

	var decoded gqlResponse
	require.NoError(tb, json.NewDecoder(resp.Body).Decode(&decoded))
	codes := make([]string, 0, len(decoded.Errors))
	for _, e := range decoded.Errors {
		var code strings.Builder
		code.WriteString(e.Extensions.Code)
		if e.Extensions.Reason != "" {
			code.WriteString(":" + e.Extensions.Reason)
		}
		for _, keyword := range e.Extensions.InvalidKeywords {
			// 理由は画面がその行の下に出すので、どの行にも入っていることを確認する。
			require.NotEmpty(tb, keyword.Reason, "invalidKeywords %s[%d] has no reason", keyword.List, keyword.Index)
			fmt.Fprintf(&code, ":%s[%d]", keyword.List, keyword.Index)
		}
		codes = append(codes, code.String())
	}
	if len(codes) == 0 && v != nil {
		require.NoError(tb, json.Unmarshal(decoded.Data, v))
	}

	return codes
}

func TestChannelTypesAndServices(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	_, err := f.pool.Exec(t.Context(), "UPDATE services SET hidden = true WHERE name = 'こたつテスト1 サブ'")
	require.NoError(t, err)

	var got struct {
		ChannelTypes []struct {
			Type        string `json:"type"`
			DisplayName string `json:"displayName"`
		} `json:"channelTypes"`
		Visible []struct {
			Name        string `json:"name"`
			ChannelType struct {
				Type string `json:"type"`
			} `json:"channelType"`
		} `json:"visible"`
		All []struct {
			Name string `json:"name"`
		} `json:"all"`
	}
	codes := f.query(t, `{
		channelTypes { type displayName }
		visible: services { name channelType { type } }
		all: services(includeHidden: true) { name }
	}`, nil, &got)
	require.Empty(t, codes)

	assert.Equal(t, []string{"GR", "BS"}, []string{got.ChannelTypes[0].Type, got.ChannelTypes[1].Type})
	assert.Equal(t, "地上波", got.ChannelTypes[0].DisplayName)
	// 地上波を先に、サービス ID の順に並べる。非表示のサービスは、includeHidden を指定したときだけ返す。
	names := make([]string, 0, len(got.Visible))
	for _, s := range got.Visible {
		names = append(names, s.Name+"/"+s.ChannelType.Type)
	}
	assert.Equal(t, []string{"こたつテスト1/GR", "こたつテスト2/GR", "こたつテスト3/GR", "こたつ BS/BS"}, names)
	assert.Len(t, got.All, 5)
}

func TestServiceLogoURL(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)

	var got struct {
		Services []struct {
			NetworkID int64   `json:"networkId"`
			ServiceID int64   `json:"serviceId"`
			LogoURL   *string `json:"logoUrl"`
		} `json:"services"`
	}
	require.Empty(t, f.query(t, `{ services(includeHidden: true) { networkId serviceId logoUrl } }`, nil, &got))
	logos := map[int64]*string{}
	for _, service := range got.Services {
		logos[service.NetworkID*100000+service.ServiceID] = service.LogoURL
	}
	// 偽チューナーサーバーは、こたつテスト1 と BS にロゴの番号 0 を、こたつテスト2 に番号 1 を付ける。
	// 番号が 0 でもロゴはある。こたつテスト2 は、画像をまだ受信していないが、番号はあるので URL を返す。
	// 番号がなければ、URL も返さない。
	assert.Equal(t, map[int64]*string{
		3273601024: new("/internal/media/services/3273601024/logo"),
		3273601025: nil,
		3273701032: new("/internal/media/services/3273701032/logo"),
		3273801040: nil,
		400101:     new("/internal/media/services/400101/logo"),
	}, logos)
}

type guideInput struct {
	From     string   `json:"from"`
	To       string   `json:"to"`
	Services []string `json:"services"`
}

// guideVariables は、guide の query の変数を作る。
func guideVariables(from, to string, services []string) any {
	return guideInput{From: from, To: to, Services: services}
}

func TestGuide(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)

	type program struct {
		Name    string    `json:"name"`
		StartAt time.Time `json:"startAt"`
		Service struct {
			Name string `json:"name"`
		} `json:"service"`
	}
	var services struct {
		Services []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			NetworkID int64  `json:"networkId"`
			ServiceID int64  `json:"serviceId"`
			StreamURL string `json:"streamUrl"`
		} `json:"services"`
	}
	require.Empty(t, f.query(t, `{ services { id name networkId serviceId streamUrl } }`, nil, &services))
	// ライブ視聴の URL は、Mirakurun のサービス ID (network_id * 100000 + service_id) で表す。
	for _, service := range services.Services {
		assert.Equal(t, fmt.Sprintf("/internal/streams/services/%d", service.NetworkID*100000+service.ServiceID), service.StreamURL)
	}

	tests := []struct {
		name      string
		variables any
		wantRows  []string
		// wantPrograms は、最初のカラムの番組名。
		wantPrograms []string
		wantCodes    []string
	}{
		{
			name:         "all services between 12:00 and 13:00",
			variables:    guideVariables(noon, onePM, nil),
			wantRows:     []string{"こたつテスト1", subServiceName, "こたつテスト2", "こたつテスト3", bsServiceName},
			wantPrograms: []string{programName(3), programName(4)},
		},
		{
			name:         "a program overlapping the start is included",
			variables:    guideVariables("2026-10-10T12:15:00Z", "2026-10-10T12:20:00Z", []string{services.Services[4].ID}),
			wantRows:     []string{bsServiceName},
			wantPrograms: []string{"こたつ BS テスト番組 3"},
		},
		{
			name:      "empty services",
			variables: guideVariables(noon, onePM, []string{}),
			wantRows:  []string{},
		},
		{
			// 1 つのチャンネルの番組表で、EPG が届く 8 日分を一度に引く (#482)。
			name:         "8 days of one service",
			variables:    guideVariables("2026-10-10T00:00:00Z", "2026-10-18T00:00:00Z", []string{services.Services[4].ID}),
			wantRows:     []string{bsServiceName},
			wantPrograms: bsProgramNames(14),
		},
		{
			name:      "range longer than 8 days and 1 hour",
			variables: guideVariables("2026-10-10T00:00:00Z", "2026-10-18T01:00:01Z", nil),
			wantCodes: []string{codeBadUserInput},
		},
		{
			name:      "from after to",
			variables: guideVariables(onePM, noon, nil),
			wantCodes: []string{codeBadUserInput},
		},
		{
			name:      "invalid service ID",
			variables: guideVariables(noon, onePM, []string{"bogus"}),
			wantCodes: []string{codeBadUserInput},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got struct {
				Guide []struct {
					Service struct {
						Name string `json:"name"`
					} `json:"service"`
					Programs []program `json:"programs"`
				} `json:"guide"`
			}
			codes := f.query(t, `query($from: Time!, $to: Time!, $services: [ID!]) {
				guide(from: $from, to: $to, services: $services) { service { name } programs { name startAt service { name } } }
			}`, tt.variables, &got)
			if tt.wantCodes != nil {
				assert.Equal(t, tt.wantCodes, codes)

				return
			}
			require.Empty(t, codes)
			rows := []string{}
			for _, row := range got.Guide {
				rows = append(rows, row.Service.Name)
			}
			assert.Equal(t, tt.wantRows, rows)
			if len(got.Guide) == 0 {
				return
			}
			programs := []string{}
			for _, p := range got.Guide[0].Programs {
				programs = append(programs, p.Name)
				assert.Equal(t, got.Guide[0].Service.Name, p.Service.Name)
			}
			assert.Equal(t, tt.wantPrograms, programs)
		})
	}
}

// TestGuideRangeMessage は、番組表の時間帯が長すぎるときのエラーの文面が、判定の上限 (domain.MaxGuideRange) と同じ長さを示すことを確認する。
func TestGuideRangeMessage(t *testing.T) {
	t.Parallel()

	require.Equal(t, 8*24*time.Hour+time.Hour, domain.MaxGuideRange)
	from := time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC)
	_, err := new(graph.Resolver).Query().Guide(t.Context(), from, from.Add(domain.MaxGuideRange+time.Second), nil, nil)
	var got *graph.Error
	require.ErrorAs(t, err, &got)
	assert.Contains(t, got.Message, "at most 8 days and 1 hour")
}

func TestNode(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	var guide struct {
		Guide []struct {
			Service struct {
				ID string `json:"id"`
			} `json:"service"`
			Programs []struct {
				ID string `json:"id"`
			} `json:"programs"`
		} `json:"guide"`
	}
	require.Empty(t, f.query(t, `{ guide(from: "2026-10-10T12:00:00Z", to: "2026-10-10T12:30:00Z") { service { id } programs { id } } }`, nil, &guide))

	var got struct {
		Program struct {
			Typename string `json:"__typename"`
			Name     string `json:"name"`
			EventID  int    `json:"eventId"`
		} `json:"program"`
		Service struct {
			Typename string `json:"__typename"`
			Name     string `json:"name"`
		} `json:"service"`
	}
	codes := f.query(t, `query($program: ID!, $service: ID!) {
		program: node(id: $program) { __typename ... on Program { name eventId } }
		service: node(id: $service) { __typename ... on Service { name } }
	}`, map[string]any{"program": guide.Guide[0].Programs[0].ID, "service": guide.Guide[0].Service.ID}, &got)
	require.Empty(t, codes)
	assert.Equal(t, "Program", got.Program.Typename)
	assert.Equal(t, programName(3), got.Program.Name)
	assert.Equal(t, 3, got.Program.EventID)
	assert.Equal(t, "Service", got.Service.Typename)
	assert.Equal(t, "こたつテスト1", got.Service.Name)

	assert.Equal(t, []string{codeNotFound}, f.query(t, `query($id: ID!) { node(id: $id) { id } }`,
		map[string]any{"id": "UHJvZ3JhbTozMjc2MzAxMDI0Ljk5OTk"}, nil))
}

// TestProgramAudios は、番組の音声の構成を、主音声を先にして返すことを確認する (#284)。
func TestProgramAudios(t *testing.T) {
	t.Parallel()

	type audio struct {
		ComponentType int      `json:"componentType"`
		IsMain        bool     `json:"isMain"`
		Languages     []string `json:"languages"`
		SamplingRate  int      `json:"samplingRate"`
	}
	tests := []struct {
		name   string
		stored string
		want   []audio
	}{
		{name: "unknown", stored: `[]`, want: []audio{}},
		{
			// mirakc は、主音声でない音声を先に返すことがあり、componentTag も返さない。
			name: "main audio comes first",
			stored: `[{"componentType":3,"isMain":false,"samplingRate":48000,"langs":["eng"]},` +
				`{"componentType":3,"isMain":true,"samplingRate":48000,"langs":["jpn"]}]`,
			want: []audio{
				{ComponentType: 3, IsMain: true, Languages: []string{"jpn"}, SamplingRate: 48000},
				{ComponentType: 3, IsMain: false, Languages: []string{"eng"}, SamplingRate: 48000},
			},
		},
		{
			name:   "dual mono",
			stored: `[{"componentType":2,"componentTag":16,"isMain":true,"samplingRate":48000,"langs":["jpn","eng"]}]`,
			want:   []audio{{ComponentType: 2, IsMain: true, Languages: []string{"jpn", "eng"}, SamplingRate: 48000}},
		},
		{
			name:   "no languages",
			stored: `[{"componentType":3,"isMain":true,"samplingRate":48000}]`,
			want:   []audio{{ComponentType: 3, IsMain: true, Languages: []string{}, SamplingRate: 48000}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			f.syncEPG(t)
			_, err := f.pool.Exec(t.Context(), `UPDATE programs SET audios = $1 WHERE event_id = 3`, tt.stored)
			require.NoError(t, err)
			var got struct {
				Guide []struct {
					Programs []struct {
						Audios []audio `json:"audios"`
					} `json:"programs"`
				} `json:"guide"`
			}
			require.Empty(t, f.query(t, `{ guide(from: "2026-10-10T12:00:00Z", to: "2026-10-10T12:30:00Z") { programs { audios {
				componentType isMain languages samplingRate } } } }`, nil, &got))
			require.NotEmpty(t, got.Guide)
			require.NotEmpty(t, got.Guide[0].Programs)
			assert.Equal(t, tt.want, got.Guide[0].Programs[0].Audios)
		})
	}
}

func TestProgramSharedFrom(t *testing.T) {
	t.Parallel()

	// こたつテスト1 (0x0400) とそのサブチャンネル (0x0401) の、Mirakurun のサービス ID。
	const (
		mainKey = 0x7FE0*100000 + 0x0400
		subKey  = 0x7FE0*100000 + 0x0401
	)
	tests := []struct {
		name string
		// mainItems と subItems は、メインとサブの番組に入れる関連する番組。
		mainItems string
		subItems  string
		// want は、メインとサブの番組の sharedFrom のサービス名。null なら空。
		want []string
	}{
		{name: "not shared", mainItems: `[]`, subItems: `[]`, want: []string{"", ""}},
		{
			// メインは共有する全てのサービスを挙げ、サブはメインだけを挙げる。
			name:      "sub channel shares the event of the main channel",
			mainItems: `[{"type":"shared","serviceId":1024,"eventId":3},{"type":"shared","serviceId":1025,"eventId":3}]`,
			subItems:  `[{"type":"shared","serviceId":1024,"eventId":3}]`,
			want:      []string{"", "こたつテスト1"},
		},
		{
			name:      "shared with another network",
			mainItems: `[]`,
			subItems:  `[{"type":"shared","networkId":4,"serviceId":101,"eventId":3}]`,
			want:      []string{"", ""},
		},
		{
			name:      "relay is not sharing",
			mainItems: `[]`,
			subItems:  `[{"type":"relay","serviceId":1024,"eventId":3}]`,
			want:      []string{"", ""},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			f.syncEPG(t)
			for key, items := range map[int64]string{mainKey: tt.mainItems, subKey: tt.subItems} {
				_, err := f.pool.Exec(t.Context(), `UPDATE programs SET related_items = $1 WHERE service_id = $2`, items, key)
				require.NoError(t, err)
			}
			var got struct {
				Guide []struct {
					Programs []struct {
						SharedFrom *struct {
							Name string `json:"name"`
						} `json:"sharedFrom"`
					} `json:"programs"`
				} `json:"guide"`
			}
			require.Empty(t, f.query(t, `query($services: [ID!]) {
				guide(from: "2026-10-10T12:00:00Z", to: "2026-10-10T12:30:00Z", services: $services) { programs { sharedFrom { name } } }
			}`, map[string]any{varServices: []string{
				graph.GlobalID("Service", strconv.FormatInt(mainKey, 10)), graph.GlobalID("Service", strconv.FormatInt(subKey, 10)),
			}}, &got))
			names := make([]string, 0, len(got.Guide))
			for _, row := range got.Guide {
				require.NotEmpty(t, row.Programs)
				name := ""
				if from := row.Programs[0].SharedFrom; from != nil {
					name = from.Name
				}
				names = append(names, name)
			}
			assert.Equal(t, tt.want, names)
		})
	}
}

func TestProgramRelayedTo(t *testing.T) {
	t.Parallel()

	// こたつテスト1 (0x0400) とそのサブチャンネル (0x0401) の、Mirakurun のサービス ID。
	const (
		mainKey = 0x7FE0*100000 + 0x0400
		subKey  = 0x7FE0*100000 + 0x0401
		// missingEventID は、EPG にない番組の EID。
		missingEventID = 60000
	)
	type relay struct {
		Service string
		EventID int
		// Program は、続きの番組の名前。EPG になければ空。
		Program string
	}
	tests := []struct {
		name string
		// items は、メインの 12:00 の番組に入れる関連する番組。{sub} をサブの 12:00 の番組の EID に置き換える。
		items string
		// archived は、サブの過去の番組 (EID は missingEventID、12:30 から) の名前。空なら過去の番組を入れない。
		archived string
		want     []relay
	}{
		{name: "not relayed", items: `[]`, want: []relay{}},
		{
			name:  "relayed to a program in the guide",
			items: `[{"type":"relay","serviceId":1025,"eventId":{sub}}]`,
			want:  []relay{{Service: subServiceName, EventID: -1, Program: "{sub}"}},
		},
		{
			// リレー先の番組は移った時点で初めて EPG に出ることがある。
			name:  "relayed to a program not in the guide yet",
			items: fmt.Sprintf(`[{"type":"relay","networkId":%d,"serviceId":1025,"eventId":%d}]`, 0x7FE0, missingEventID),
			want:  []relay{{Service: subServiceName, EventID: missingEventID, Program: ""}},
		},
		{
			// 放送が終わってから猶予を過ぎたリレー先は、過去の番組から探す。
			name:     "relayed to an archived program",
			items:    fmt.Sprintf(`[{"type":"relay","serviceId":1025,"eventId":%d}]`, missingEventID),
			archived: "過去の続きの番組",
			want:     []relay{{Service: subServiceName, EventID: missingEventID, Program: "過去の続きの番組"}},
		},
		{
			name:  "relayed to a service not synced",
			items: fmt.Sprintf(`[{"type":"relay","serviceId":9999,"eventId":%d}]`, missingEventID),
			want:  []relay{},
		},
		{
			name:  "sharing is not relay",
			items: `[{"type":"shared","serviceId":1025,"eventId":{sub}}]`,
			want:  []relay{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			f.syncEPG(t)
			var subEventID int
			var subName string
			require.NoError(t, f.pool.QueryRow(t.Context(),
				`SELECT event_id, name FROM programs WHERE service_id = $1 AND start_at = $2`, subKey, noon).Scan(&subEventID, &subName))
			items := strings.ReplaceAll(tt.items, "{sub}", strconv.Itoa(subEventID))
			_, err := f.pool.Exec(t.Context(), `UPDATE programs SET related_items = $1 WHERE service_id = $2 AND start_at = $3`, items, mainKey, noon)
			require.NoError(t, err)
			if tt.archived != "" {
				_, err := f.pool.Exec(t.Context(), `INSERT INTO program_archives (
					service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
					name_normalized, description_normalized, extended, genres, related_items, created_at, updated_at, archived_at
				) VALUES ($1, $2, 0, $3, $4, false, true, $5, '', $5, '', '{}', '[]', '[]', $3, $3, $4)`,
					subKey, missingEventID, "2026-10-10T12:30:00Z", onePM, tt.archived)
				require.NoError(t, err)
			}

			var got struct {
				Guide []struct {
					Programs []struct {
						RelayedTo []struct {
							Service struct {
								Name string `json:"name"`
							} `json:"service"`
							EventID int `json:"eventId"`
							Program *struct {
								Name string `json:"name"`
							} `json:"program"`
						} `json:"relayedTo"`
					} `json:"programs"`
				} `json:"guide"`
			}
			require.Empty(t, f.query(t, `query($services: [ID!]) {
				guide(from: "2026-10-10T12:00:00Z", to: "2026-10-10T12:30:00Z", services: $services) {
					programs { relayedTo { service { name } eventId program { name } } }
				}
			}`, map[string]any{varServices: []string{graph.GlobalID("Service", strconv.FormatInt(mainKey, 10))}}, &got))
			require.Len(t, got.Guide, 1)
			require.NotEmpty(t, got.Guide[0].Programs)
			relays := make([]relay, 0, len(got.Guide[0].Programs[0].RelayedTo))
			for _, r := range got.Guide[0].Programs[0].RelayedTo {
				name := ""
				if r.Program != nil {
					name = r.Program.Name
				}
				relays = append(relays, relay{Service: r.Service.Name, EventID: r.EventID, Program: name})
			}
			want := make([]relay, 0, len(tt.want))
			for _, r := range tt.want {
				if r.EventID == -1 {
					r.EventID = subEventID
				}
				if r.Program == "{sub}" {
					r.Program = subName
				}
				want = append(want, r)
			}
			assert.Equal(t, want, relays)
		})
	}
}

func TestServicesExcludeNonMediaServices(t *testing.T) {
	t.Parallel()

	// こたつテスト1 サブ (0x0401) を、ワンセグのようなデータ放送のサービス (0xC0) にする。
	const subKey = 0x7FE0*100000 + 0x0401
	subID := graph.GlobalID("Service", strconv.FormatInt(subKey, 10))
	tests := []struct {
		name      string
		query     string
		variables any
		want      bool
	}{
		{name: "services", query: `{ services { id } }`, want: false},
		{name: "services including hidden ones", query: `{ services(includeHidden: true) { id } }`, want: true},
		{
			name:      "guide",
			query:     `query { services: guide(from: "2026-10-10T12:00:00Z", to: "2026-10-10T12:30:00Z") { service { id } } }`,
			variables: nil,
			want:      false,
		},
		{
			name:      "guide of the specified service",
			query:     `query($ids: [ID!]) { services: guide(from: "2026-10-10T12:00:00Z", to: "2026-10-10T12:30:00Z", services: $ids) { service { id } } }`,
			variables: map[string]any{"ids": []string{subID}},
			want:      true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			f.syncEPG(t)
			_, err := f.pool.Exec(t.Context(), `UPDATE services SET service_type = 192 WHERE id = $1`, subKey)
			require.NoError(t, err)
			var got struct {
				Services []struct {
					ID      string `json:"id"`
					Service struct {
						ID string `json:"id"`
					} `json:"service"`
				} `json:"services"`
			}
			require.Empty(t, f.query(t, tt.query, tt.variables, &got))
			require.NotEmpty(t, got.Services)
			found := false
			for _, s := range got.Services {
				if s.ID == subID || s.Service.ID == subID {
					found = true
				}
			}
			assert.Equal(t, tt.want, found)
		})
	}
}

// TestServicesExcludeGoneServices は、上流から消えて 24 時間たったサービスを、一覧と番組表から外し、ID からは引けることを確認する (#1973)。
// 消えた BS のサービスしか持たない BS の種別は、サービスを持たない種別にする。
func TestServicesExcludeGoneServices(t *testing.T) {
	t.Parallel()

	const bsKey = 4*100000 + 101
	bsID := graph.GlobalID("Service", strconv.FormatInt(bsKey, 10))
	tests := []struct {
		name string
		// goneFor は、上流から消えたと気づいてからの時間。
		goneFor   time.Duration
		query     string
		variables any
		// want は、BS のサービスが返るかどうか。
		want     bool
		wantGone bool
	}{
		{name: "services without gone ones", goneFor: 25 * time.Hour, query: `{ services { id gone } }`, want: false},
		{name: "services including hidden ones", goneFor: 25 * time.Hour, query: `{ services(includeHidden: true) { id gone } }`, want: false},
		{name: "services including gone ones", goneFor: 25 * time.Hour, query: `{ services(includeHidden: true, includeGone: true) { id gone } }`, want: true, wantGone: true},
		{name: "services within the grace", goneFor: 23 * time.Hour, query: `{ services { id gone } }`, want: true, wantGone: false},
		{
			name:    "guide",
			goneFor: 25 * time.Hour,
			query:   `query { services: guide(from: "2026-10-10T12:00:00Z", to: "2026-10-10T12:30:00Z") { service { id gone } } }`,
			want:    false,
		},
		{
			name:      "guide of the specified service",
			goneFor:   25 * time.Hour,
			query:     `query($ids: [ID!]) { services: guide(from: "2026-10-10T12:00:00Z", to: "2026-10-10T12:30:00Z", services: $ids) { service { id gone } } }`,
			variables: map[string]any{"ids": []string{bsID}},
			want:      false,
		},
		{
			name:      "node",
			goneFor:   25 * time.Hour,
			query:     `query($id: ID!) { node(id: $id) { ... on Service { id gone } } }`,
			variables: map[string]any{"id": bsID},
			want:      true,
			wantGone:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			f.syncEPG(t)
			_, err := f.pool.Exec(t.Context(), `UPDATE services SET gone_at = $2 WHERE id = $1`, bsKey, testNow().Add(-tt.goneFor))
			require.NoError(t, err)
			var got struct {
				Services []struct {
					ID      string `json:"id"`
					Gone    bool   `json:"gone"`
					Service struct {
						ID   string `json:"id"`
						Gone bool   `json:"gone"`
					} `json:"service"`
				} `json:"services"`
				Node *struct {
					ID   string `json:"id"`
					Gone bool   `json:"gone"`
				} `json:"node"`
			}
			require.Empty(t, f.query(t, tt.query, tt.variables, &got))
			found, gone := false, false
			if got.Node != nil && got.Node.ID == bsID {
				found, gone = true, got.Node.Gone
			}
			for _, s := range got.Services {
				if s.ID == bsID {
					found, gone = true, s.Gone
				}
				if s.Service.ID == bsID {
					found, gone = true, s.Service.Gone
				}
			}
			assert.Equal(t, tt.want, found)
			assert.Equal(t, tt.wantGone, gone)
		})
	}
}

// TestChannelTypesHasServices は、上流から消えていないサービスを持たない種別を、サービスを持たないとすることを確認する (#1973)。
func TestChannelTypesHasServices(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		goneFor time.Duration
		wantBS  bool
	}{
		{name: "BS のサービスが消えて 24 時間たった", goneFor: 25 * time.Hour, wantBS: false},
		{name: "BS のサービスが消えて 24 時間たっていない", goneFor: 23 * time.Hour, wantBS: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			f.syncEPG(t)
			_, err := f.pool.Exec(t.Context(), `UPDATE services SET gone_at = $1 WHERE channel_type = 'BS'`, testNow().Add(-tt.goneFor))
			require.NoError(t, err)
			var got struct {
				ChannelTypes []struct {
					Type        string `json:"type"`
					HasServices bool   `json:"hasServices"`
				} `json:"channelTypes"`
			}
			require.Empty(t, f.query(t, `{ channelTypes { type hasServices } }`, nil, &got))
			has := map[string]bool{}
			for _, ct := range got.ChannelTypes {
				has[ct.Type] = ct.HasServices
			}
			assert.True(t, has["GR"])
			assert.Equal(t, tt.wantBS, has["BS"])
		})
	}
}

// bsServiceName は、偽チューナーの BS のサービスの名前。
const bsServiceName = "こたつ BS"

// bsProgramNames は、偽チューナーの こたつ BS の、eventId 1 から n までの番組名を返す。
func bsProgramNames(n int) []string {
	names := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		names = append(names, fmt.Sprintf("%s テスト番組 %d", bsServiceName, i))
	}

	return names
}

const (
	serviceName1 = "こたつテスト1"
	serviceName2 = "こたつテスト2"
	varPinned    = "pinned"
)

// TestPinnedServices は、サービスのピン留めを、ユーザーごとに、ピン留めした順に保存することを確認する (#485)。
func TestPinnedServices(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	services := f.serviceIDs(t)
	first, second := services[serviceName2], services[serviceName1]
	const (
		setPinned  = `mutation($id: ID!, $pinned: Boolean!) { setServicePinned(id: $id, pinned: $pinned) { name } }`
		listPinned = `{ pinnedServices { name } }`
	)
	type service struct {
		Name string `json:"name"`
	}
	names := func(services []service) []string {
		out := make([]string, 0, len(services))
		for _, s := range services {
			out = append(out, s.Name)
		}

		return out
	}
	var set struct {
		SetServicePinned []service `json:"setServicePinned"`
	}
	for _, id := range []string{first, second, first} {
		require.Empty(t, f.query(t, setPinned, map[string]any{varID: id, varPinned: true}, &set))
		f.clock.Advance(time.Second)
	}
	assert.Equal(t, []string{serviceName2, serviceName1}, names(set.SetServicePinned), "pinning twice keeps the first position")

	// ほかのユーザーのピン留めは、別に持つ。
	var other struct {
		PinnedServices []service `json:"pinnedServices"`
	}
	require.Empty(t, f.as(t, "other", domain.RoleViewer).query(t, listPinned, nil, &other))
	assert.Empty(t, other.PinnedServices)

	require.Empty(t, f.query(t, setPinned, map[string]any{varID: first, varPinned: false}, &set))
	var got struct {
		PinnedServices []service `json:"pinnedServices"`
	}
	require.Empty(t, f.query(t, listPinned, nil, &got))
	assert.Equal(t, []string{serviceName1}, names(got.PinnedServices))

	assert.Equal(t, []string{codeNotFound}, f.query(t, setPinned, map[string]any{varID: graph.GlobalID("Service", "999"), varPinned: true}, nil))
}

// TestGuideArchivedPrograms は、過去の時間帯の番組表に、放送が終わった番組 (過去の番組) も出し、
// programs に残っている番組を二重に出さないことを確認する (#1121、設計書 3.4)。
func TestGuideArchivedPrograms(t *testing.T) {
	t.Parallel()

	const archiveTypeName = "ProgramArchive"
	f := newFixture(t, nil)
	f.syncEPG(t)
	archive := func(eventID int, name string, start time.Time) {
		t.Helper()

		_, err := f.pool.Exec(t.Context(), `INSERT INTO program_archives (
			service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
			name_normalized, description_normalized, extended, genres, related_items, created_at, updated_at, archived_at
		) SELECT id, $1, 0, $2, $3, false, true, $4, '', $4, '', '{}', '[]', '[]', $2, $2, $3
		FROM services WHERE name = 'こたつテスト1'`, eventID, start, start.Add(30*time.Minute), name)
		require.NoError(t, err)
	}
	pastStart := testNow().Add(-5 * 24 * time.Hour).Truncate(time.Hour)
	archive(9000, "過去の番組", pastStart)
	// 過去の番組へ移した後に、上流が同じ番組を返して programs に戻ることがある。
	var current time.Time
	require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT start_at FROM programs WHERE event_id = 3
		AND service_id = (SELECT id FROM services WHERE name = 'こたつテスト1')`).Scan(&current))
	archive(3, programName(3), current)
	serviceID := f.serviceIDs(t)["こたつテスト1"]

	type program struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Archived   bool   `json:"archived"`
		Recordings []struct {
			ID string `json:"id"`
		} `json:"recordings"`
	}
	guide := func(from, to time.Time) []program {
		t.Helper()

		var got struct {
			Guide []struct {
				Programs []program `json:"programs"`
			} `json:"guide"`
		}
		require.Empty(t, f.query(t, `query($from: Time!, $to: Time!, $services: [ID!]) {
			guide(from: $from, to: $to, services: $services) { programs { id name archived recordings { id } } } }`,
			guideVariables(from.Format(time.RFC3339), to.Format(time.RFC3339), []string{serviceID}), &got))
		require.Len(t, got.Guide, 1)

		return got.Guide[0].Programs
	}

	past := guide(pastStart.Add(-time.Hour), pastStart.Add(time.Hour))
	require.Len(t, past, 1)
	assert.Equal(t, "過去の番組", past[0].Name)
	assert.True(t, past[0].Archived)
	// 過去の番組は、番組表にない番組と同じく、開始時刻を含む過去の番組の ID で返す。
	typeName, _, err := graph.ParseGlobalID(past[0].ID)
	require.NoError(t, err)
	assert.Equal(t, archiveTypeName, typeName)

	// programs に残っている番組は、アーカイブにもあっても 1 つだけ出す。
	programs := guide(current, current.Add(time.Minute))
	names := make([]string, 0, len(programs))
	for _, p := range programs {
		names = append(names, p.Name)
	}
	assert.Equal(t, []string{programName(3)}, names)

	// 番組の録画を返す。eventId は使い回されるので、放送時間の重ならない録画は返さない。
	for _, start := range []time.Time{pastStart, pastStart.Add(-48 * time.Hour)} {
		_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, event_id, name, description, start_at, end_at,
			state, recorded_from, created_at, updated_at)
			SELECT $1, id, 9000, '過去の番組', '', $2, $3, 'completed', $2, $2, $2 FROM services WHERE name = 'こたつテスト1'`,
			id.New(), start, start.Add(30*time.Minute))
		require.NoError(t, err)
	}
	past = guide(pastStart.Add(-time.Hour), pastStart.Add(time.Hour))
	require.Len(t, past, 1)
	assert.Len(t, past[0].Recordings, 1)

	var oldest struct {
		OldestArchivedProgramAt time.Time `json:"oldestArchivedProgramAt"`
	}
	require.Empty(t, f.query(t, `{ oldestArchivedProgramAt }`, nil, &oldest))
	assert.True(t, oldest.OldestArchivedProgramAt.Equal(pastStart), oldest.OldestArchivedProgramAt)
}

// TestGuideUndecidedPrograms は、終わりが未定の番組を、次の番組が始まるまで放送中として返すことを確認する (設計書 9.1)。
// 終わりが未定の番組は、終わりを始まりと同じ時刻で保存するので、時間帯との重なりだけで選ぶと、放送中でも返らない。
func TestGuideUndecidedPrograms(t *testing.T) {
	t.Parallel()

	const undecided, following = "終わりが未定の番組", "次の番組"
	started, now := testNow().Add(-2*time.Hour), testNow()
	next := now.Add(30 * time.Minute)
	for _, tt := range []struct {
		name string
		// start は、終わりが未定の番組の始まり。next は、その次の番組の始まりで、ゼロ値なら次の番組が分からない。
		start, next time.Time
		from, to    time.Time
		want        []string
	}{
		{name: "放送中", start: started, next: next, from: now, to: now.Add(time.Minute), want: []string{undecided}},
		{name: "放送中で、次の番組が分からない", start: started, from: now, to: now.Add(time.Minute), want: []string{undecided}},
		{name: "放送中で、画面の時計が 1 分進んでいる", start: started, from: now.Add(time.Minute), to: now.Add(2 * time.Minute), want: []string{undecided}},
		{name: "始まりを含む時間帯", start: started, next: next, from: started.Add(-time.Hour), to: next.Add(time.Hour), want: []string{undecided, following}},
		{name: "次の番組の始まりから", start: started, next: next, from: next, to: next.Add(time.Minute), want: []string{following}},
		{name: "次の番組が始まった後", start: started, next: now.Add(-time.Minute), from: now, to: now.Add(time.Minute), want: []string{following}},
		{name: "画面の時計のずれとみなす 5 分より先", start: started, from: now.Add(6 * time.Minute), to: now.Add(7 * time.Minute), want: []string{}},
		{name: "翌日", start: started, from: now.Add(24 * time.Hour), to: now.Add(25 * time.Hour), want: []string{}},
		{name: "始まる前の番組より後の時間帯", start: now.Add(2 * time.Hour), from: now.Add(3 * time.Hour), to: now.Add(4 * time.Hour), want: []string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			f.syncEPG(t)
			const service = "こたつテスト1"
			_, err := f.pool.Exec(t.Context(), `DELETE FROM programs WHERE service_id = (SELECT id FROM services WHERE name = $1)`, service)
			require.NoError(t, err)
			insert := func(eventID int, name string, start, end time.Time, endUndecided bool) {
				_, err := f.pool.Exec(t.Context(), `INSERT INTO programs (
					service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
					name_normalized, description_normalized, extended, genres, related_items, created_at, updated_at
				) SELECT id, $1, 0, $2, $3, $4, true, $5, '', $5, '', '{}', '[]', '[]', $2, $2
				FROM services WHERE name = $6`, eventID, start, end, endUndecided, name, service)
				require.NoError(t, err)
			}
			insert(9001, undecided, tt.start, tt.start, true)
			if !tt.next.IsZero() {
				insert(9002, following, tt.next, tt.next.Add(time.Hour), false)
			}

			var got struct {
				Guide []struct {
					Programs []struct {
						Name string `json:"name"`
					} `json:"programs"`
				} `json:"guide"`
			}
			require.Empty(t, f.query(t, `query($from: Time!, $to: Time!, $services: [ID!]) {
				guide(from: $from, to: $to, services: $services) { programs { name } } }`,
				guideVariables(tt.from.Format(time.RFC3339), tt.to.Format(time.RFC3339), []string{f.serviceIDs(t)[service]}), &got))
			require.Len(t, got.Guide, 1)
			names := make([]string, 0, len(got.Guide[0].Programs))
			for _, program := range got.Guide[0].Programs {
				names = append(names, program.Name)
			}
			assert.Equal(t, tt.want, names)
		})
	}
}

// inProgressState は、録画中の録画の状態。
const inProgressState = "recording"

// TestProgramRecordings は、番組表の番組ごとに、放送時間に重なる録画を、開始の順に返すことを確認する (#1121)。
// 番組表の番組の録画は、まとめて引く (#2368)。まとめても、ほかの番組の録画や、eventId が同じで放送時間の重ならない録画を混ぜない。
func TestProgramRecordings(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	serviceID := f.serviceIDs(t)["こたつテスト1"]
	span := func(eventID int) (time.Time, time.Time) {
		t.Helper()

		var start, end time.Time
		require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT start_at, end_at FROM programs WHERE event_id = $1
			AND service_id = (SELECT id FROM services WHERE name = 'こたつテスト1')`, eventID).Scan(&start, &end))

		return start, end
	}
	record := func(eventID int, name string, start, end time.Time) {
		t.Helper()

		_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, event_id, name, description, start_at, end_at,
			state, recorded_from, created_at, updated_at)
			SELECT $1, id, $2, $3, '', $4, $5, 'completed', $4, $4, $4 FROM services WHERE name = 'こたつテスト1'`,
			id.New(), eventID, name, start, end)
		require.NoError(t, err)
	}

	tests := []struct {
		name    string
		eventID int
		setup   func(start, end time.Time)
		want    []string
	}{
		{
			name: "two recordings in start order", eventID: 2,
			setup: func(start, end time.Time) {
				// 後から始めた録画を先に入れても、開始の順に返す。
				record(2, "後半", start.Add(10*time.Minute), end)
				record(2, "前半", start, start.Add(10*time.Minute))
			},
			want: []string{"前半", "後半"},
		},
		{name: "one recording", eventID: 3, setup: func(start, end time.Time) { record(3, "1 つ", start, end) }, want: []string{"1 つ"}},
		{
			name: "reused event ID", eventID: 4,
			setup: func(start, end time.Time) { record(4, "先週", start.Add(-7*24*time.Hour), end.Add(-7*24*time.Hour)) },
			want:  []string{},
		},
		{name: "no recording", eventID: 5, setup: func(time.Time, time.Time) {}, want: []string{}},
	}
	from, _ := span(tests[0].eventID)
	_, to := span(tests[len(tests)-1].eventID)
	for _, tt := range tests {
		tt.setup(span(tt.eventID))
	}

	var got struct {
		Guide []struct {
			Programs []struct {
				Name       string `json:"name"`
				Recordings []struct {
					Name string `json:"name"`
				} `json:"recordings"`
			} `json:"programs"`
		} `json:"guide"`
	}
	require.Empty(t, f.query(t, `query($from: Time!, $to: Time!, $services: [ID!]) {
		guide(from: $from, to: $to, services: $services) { programs { name recordings { name } } } }`,
		guideVariables(from.Format(time.RFC3339), to.Format(time.RFC3339), []string{serviceID}), &got))
	require.Len(t, got.Guide, 1)
	recordings := map[string][]string{}
	for _, program := range got.Guide[0].Programs {
		names := []string{}
		for _, recording := range program.Recordings {
			names = append(names, recording.Name)
		}
		recordings[program.Name] = names
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := recordings[programName(tt.eventID)]
			require.True(t, ok, "the program is in the guide")
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestProgramRecorded は、番組表の番組に、録画があるかを返すことを確認する (#1278)。
// 失敗した録画は数えず、eventId が同じでも放送時間の重ならない録画は数えない。
func TestProgramRecorded(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	serviceID := f.serviceIDs(t)["こたつテスト1"]
	span := func(eventID int) (time.Time, time.Time) {
		t.Helper()

		var start, end time.Time
		require.NoError(t, f.pool.QueryRow(t.Context(), `SELECT start_at, end_at FROM programs WHERE event_id = $1
			AND service_id = (SELECT id FROM services WHERE name = 'こたつテスト1')`, eventID).Scan(&start, &end))

		return start, end
	}
	record := func(eventID int, start, end time.Time, state string) {
		t.Helper()

		_, err := f.pool.Exec(t.Context(), `INSERT INTO recordings (id, service_id, event_id, name, description, start_at, end_at,
			state, recorded_from, created_at, updated_at)
			SELECT $1, id, $2, '録画', '', $3, $4, $5, $3, $3, $3 FROM services WHERE name = 'こたつテスト1'`,
			id.New(), eventID, start, end, state)
		require.NoError(t, err)
	}

	tests := []struct {
		name    string
		eventID int
		setup   func(start, end time.Time)
		want    bool
	}{
		{name: "completed", eventID: 2, setup: func(start, end time.Time) { record(2, start, end, "completed") }, want: true},
		{name: "in progress", eventID: 3, setup: func(start, end time.Time) { record(3, start, end, inProgressState) }, want: true},
		{name: "failed", eventID: 4, setup: func(start, end time.Time) { record(4, start, end, "failed") }, want: false},
		{
			name: "reused event ID", eventID: 5,
			setup: func(start, end time.Time) {
				record(5, start.Add(-7*24*time.Hour), end.Add(-7*24*time.Hour), "completed")
			},
			want: false,
		},
		{name: "no recording", eventID: 6, setup: func(time.Time, time.Time) {}, want: false},
	}
	from, _ := span(tests[0].eventID)
	_, to := span(tests[len(tests)-1].eventID)
	for _, tt := range tests {
		tt.setup(span(tt.eventID))
	}

	var got struct {
		Guide []struct {
			Programs []struct {
				Name     string `json:"name"`
				Recorded bool   `json:"recorded"`
			} `json:"programs"`
		} `json:"guide"`
	}
	require.Empty(t, f.query(t, `query($from: Time!, $to: Time!, $services: [ID!]) {
		guide(from: $from, to: $to, services: $services) { programs { name recorded } } }`,
		guideVariables(from.Format(time.RFC3339), to.Format(time.RFC3339), []string{serviceID}), &got))
	require.Len(t, got.Guide, 1)
	recorded := map[string]bool{}
	for _, program := range got.Guide[0].Programs {
		recorded[program.Name] = program.Recorded
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, ok := recorded[programName(tt.eventID)]
			require.True(t, ok, "the program is in the guide")
			assert.Equal(t, tt.want, got)
		})
	}
}
