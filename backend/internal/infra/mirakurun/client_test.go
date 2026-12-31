package mirakurun_test

import (
	"bytes"
	"errors"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/testutil/faketuner"
)

// testNow は、テストで使う現在時刻。
func testNow() time.Time {
	return time.Date(2026, 10, 9, 21, 10, 0, 0, time.UTC)
}

const (
	// grServiceID は、偽チューナーの GR 27 のサービス (networkId 0x7FE0、serviceId 0x0400) の ID。
	grServiceID = int64(32736_01024)

	resourceProgram     = "program"
	resourceTuner       = "tuner"
	resourceEPG         = "epg"
	typeUpdate          = "update"
	typeStatusChanged   = "status-changed"
	typeProgramsUpdated = "programs-updated"

	pathVersion = "/api/version"
	// pathSSEEvents は、mirakc のイベントストリーム (SSE)。
	pathSSEEvents = "/events"
)

// recorder は、偽チューナーへのリクエストを記録する。
type recorder struct {
	handler http.Handler

	mu       sync.Mutex
	requests []*http.Request
}

func (r *recorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	r.requests = append(r.requests, req.Clone(req.Context()))
	r.mu.Unlock()
	r.handler.ServeHTTP(w, req)
}

func (r *recorder) last(path string) *http.Request {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, req := range slices.Backward(r.requests) {
		if req.URL.Path == path {
			return req
		}
	}

	return nil
}

func newFakeTuner(t *testing.T) (*faketuner.Server, *recorder, *mirakurun.Client) {
	t.Helper()

	fake := faketuner.New(faketuner.DefaultOptions(testNow(), nil))
	rec := &recorder{handler: fake}
	server := httptest.NewServer(rec)
	t.Cleanup(server.Close)

	client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
	require.NoError(t, err)

	return fake, rec, client
}

func TestClientGetters(t *testing.T) {
	t.Parallel()

	_, _, client := newFakeTuner(t)
	ctx := t.Context()

	t.Run("version", func(t *testing.T) {
		t.Parallel()

		version, err := client.Version(ctx)
		require.NoError(t, err)
		assert.Equal(t, "3.9.0-faketuner", version.Current)
		assert.Empty(t, version.Server)
	})

	t.Run("channels", func(t *testing.T) {
		t.Parallel()

		channels, err := client.Channels(ctx)
		require.NoError(t, err)
		require.Len(t, channels, 4)
		assert.Equal(t, "GR", channels[0].Type)
		assert.Equal(t, "27", channels[0].Channel)
		assert.Len(t, channels[0].Services, 2)
		assert.Equal(t, "BS", channels[3].Type)
	})

	t.Run("services", func(t *testing.T) {
		t.Parallel()

		services, err := client.Services(ctx)
		require.NoError(t, err)
		require.Len(t, services, 5)
		assert.Equal(t, grServiceID, services[0].ID)
		assert.Equal(t, &tunerserver.ChannelRef{Type: "GR", Channel: "27"}, services[0].Channel)
	})

	t.Run("tuners", func(t *testing.T) {
		t.Parallel()

		tuners, err := client.Tuners(ctx)
		require.NoError(t, err)
		require.Len(t, tuners, 3)
		assert.Equal(t, []string{"BS", "CS"}, tuners[2].Types)
	})
}

func TestClientPrograms(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		query     *tunerserver.ProgramsQuery
		wantQuery url.Values
		wantCount int
	}{
		{
			name:      "all",
			query:     nil,
			wantQuery: url.Values{},
			wantCount: 5 * 14,
		},
		{
			name:      "service",
			query:     &tunerserver.ProgramsQuery{NetworkID: 0x7FE0, ServiceID: 0x0400},
			wantQuery: url.Values{"networkId": {"32736"}, "serviceId": {"1024"}},
			wantCount: 14,
		},
		{
			name:      "event",
			query:     &tunerserver.ProgramsQuery{NetworkID: 0x7FE0, ServiceID: 0x0400, EventID: 3},
			wantQuery: url.Values{"networkId": {"32736"}, "serviceId": {"1024"}, "eventId": {"3"}},
			wantCount: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, rec, client := newFakeTuner(t)
			programs, err := client.Programs(t.Context(), tt.query)
			require.NoError(t, err)
			assert.Len(t, programs, tt.wantCount)
			assert.Equal(t, tt.wantQuery, rec.last("/api/programs").URL.Query())
			for _, p := range programs {
				assert.Equal(t, faketuner.ProgramID(p.NetworkID, p.ServiceID, p.EventID), p.ID)
			}
		})
	}
}

// mirakc の /api/programs はクエリを無視し、すべての番組を返す。
func TestClientProgramsFiltersWhenTheServerIgnoresTheQuery(t *testing.T) {
	t.Parallel()

	all := []int64{
		faketuner.ProgramID(0x7FE0, 0x0400, 1),
		faketuner.ProgramID(0x7FE0, 0x0400, 2),
		faketuner.ProgramID(0x7FE0, 0x0401, 1),
		faketuner.ProgramID(0x7FE1, 0x0400, 1),
		0, // null の要素
	}
	tests := []struct {
		name  string
		query *tunerserver.ProgramsQuery
		want  []int64
	}{
		{name: "all", query: nil, want: all},
		{name: "no condition", query: &tunerserver.ProgramsQuery{}, want: all},
		{name: "one network", query: &tunerserver.ProgramsQuery{NetworkID: 0x7FE0}, want: all[:3]},
		{name: "one service", query: &tunerserver.ProgramsQuery{NetworkID: 0x7FE0, ServiceID: 0x0400}, want: all[:2]},
		{name: "one event", query: &tunerserver.ProgramsQuery{NetworkID: 0x7FE0, ServiceID: 0x0400, EventID: 2}, want: all[1:2]},
		{name: "service of any network", query: &tunerserver.ProgramsQuery{ServiceID: 0x0401}, want: all[2:3]},
		{name: "event of any service", query: &tunerserver.ProgramsQuery{EventID: 2}, want: all[1:2]},
		{name: "no match", query: &tunerserver.ProgramsQuery{NetworkID: 0x7FE0, ServiceID: 0x0402}, want: []int64{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, `[
					{"id": 327360102400001, "networkId": 32736, "serviceId": 1024, "eventId": 1},
					{"id": 327360102400002, "networkId": 32736, "serviceId": 1024, "eventId": 2},
					{"id": 327360102500001, "networkId": 32736, "serviceId": 1025, "eventId": 1},
					{"id": 327370102400001, "networkId": 32737, "serviceId": 1024, "eventId": 1},
					null
				]`)
			}))
			t.Cleanup(server.Close)
			client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
			require.NoError(t, err)

			programs, err := client.Programs(t.Context(), tt.query)
			require.NoError(t, err)
			got := make([]int64, 0, len(programs))
			for _, p := range programs {
				var id int64
				if p != nil {
					id = p.ID
				}
				got = append(got, id)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestClientOpenServiceStream(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		opts         *tunerserver.StreamOptions
		wantDecode   string
		wantPriority string
	}{
		{name: "decode", opts: &tunerserver.StreamOptions{Decode: true, Priority: 2}, wantDecode: "1", wantPriority: "2"},
		{name: "raw", opts: &tunerserver.StreamOptions{Decode: false, Priority: -1}, wantDecode: "", wantPriority: "-1"},
		{name: "default", opts: nil, wantDecode: "", wantPriority: "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			fake, rec, client := newFakeTuner(t)
			stream, err := client.OpenServiceStream(t.Context(), grServiceID, tt.opts)
			require.NoError(t, err)

			packet := make([]byte, 188)
			_, err = io.ReadFull(stream, packet)
			require.NoError(t, err)
			assert.Equal(t, byte(0x47), packet[0], "TS packets start with the sync byte")

			req := rec.last("/api/services/3273601024/stream")
			require.NotNil(t, req)
			assert.Equal(t, tt.wantDecode, req.URL.Query().Get("decode"))
			assert.Equal(t, tt.wantPriority, req.Header.Get(mirakurun.PriorityHeader))
			assert.Equal(t, "kotatsu", req.UserAgent())

			users := fake.Tuners()[0].Users
			require.Len(t, users, 1)
			assert.Equal(t, tt.wantPriority, strconv.Itoa(users[0].Priority))
			// 応答のヘッダーの利用者の ID から、ストリームを受信しているチューナーを見つけられる (#1467)。
			tuners, err := client.Tuners(t.Context())
			require.NoError(t, err)
			opened, ok := stream.(*mirakurun.Stream)
			require.True(t, ok)
			used := tunerserver.TunerOf(tuners, opened.TunerUserID())
			require.NotNil(t, used)
			assert.Equal(t, "GR0", used.Name)

			require.NoError(t, stream.Close())
			// 閉じたら、チューナーが解放される。
			assert.Eventually(t, func() bool { return len(fake.Tuners()[0].Users) == 0 }, 5*time.Second, 10*time.Millisecond)
		})
	}
}

func TestClientOpenServiceStreamErrors(t *testing.T) {
	t.Parallel()

	// 地上波のチューナーを 1 本だけにして、チューナーが足りない状況を作る。
	opts := faketuner.DefaultOptions(testNow(), nil)
	opts.Tuners = []*faketuner.TunerConfig{{Name: "GR0", Types: []string{"GR"}}}
	server := httptest.NewServer(faketuner.New(opts))
	t.Cleanup(server.Close)
	client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
	require.NoError(t, err)

	occupied, err := client.OpenServiceStream(t.Context(), grServiceID, &tunerserver.StreamOptions{Decode: true, Priority: 1})
	require.NoError(t, err)
	t.Cleanup(func() { _ = occupied.Close() })

	tests := []struct {
		name       string
		serviceID  int64
		wantStatus int
		wantErr    error
	}{
		{name: "unknown service", serviceID: 1, wantStatus: http.StatusNotFound, wantErr: tunerserver.ErrNotFound},
		// GR 26 のサービス。唯一のチューナーを、優先度の高い利用者が GR 27 で使っている。
		{
			name: "no available tuner", serviceID: faketuner.ServiceItemID(0x7FE1, 0x0408),
			wantStatus: http.StatusServiceUnavailable, wantErr: tunerserver.ErrTunerUnavailable,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := client.OpenServiceStream(t.Context(), tt.serviceID, &tunerserver.StreamOptions{Decode: true, Priority: 0})
			var apiErr *mirakurun.APIError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, tt.wantStatus, apiErr.StatusCode)
			assert.NotEmpty(t, apiErr.Reason)
			require.ErrorIs(t, err, tt.wantErr)
			require.ErrorIs(t, err, tunerserver.ErrRefused)
		})
	}
}

// TestClientOpenServiceStreamStatus は、ストリームを開くときの状態を、選局を拒否されたのか、チューナーの空きがないのかに読み替えることを確認する (#1519)。
// Mahiron は設定にないチャンネルに本文なしの 404 を、Mirakurun は空きがなければ 503 を、ほかのストリームの失敗には 500 を返す。
func TestClientOpenServiceStreamStatus(t *testing.T) {
	t.Parallel()

	sentinels := []error{tunerserver.ErrNotFound, tunerserver.ErrTunerUnavailable, tunerserver.ErrTuningFailed}
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr error
	}{
		{name: "設定にないチャンネル (本文なし)", status: http.StatusNotFound, body: "", wantErr: tunerserver.ErrNotFound},
		{
			name: "チューナーの空きがない", status: http.StatusServiceUnavailable,
			body: `{"code":503,"reason":"Tuner Resource Unavailable"}`, wantErr: tunerserver.ErrTunerUnavailable,
		},
		{
			name: "選局に失敗した", status: http.StatusInternalServerError,
			body: `{"code":500,"reason":"Error: tuner process exited"}`, wantErr: tunerserver.ErrTuningFailed,
		},
		// リバースプロキシの 502 などは、選局の失敗とは限らないので、どれにも読み替えない。
		{name: "リバースプロキシのエラー", status: http.StatusBadGateway, body: "Bad Gateway", wantErr: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(server.Close)
			client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
			require.NoError(t, err)

			_, err = client.OpenServiceStream(t.Context(), grServiceID, nil)
			var apiErr *mirakurun.APIError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, tt.status, apiErr.StatusCode)
			require.ErrorIs(t, err, tunerserver.ErrRefused)
			for _, sentinel := range sentinels {
				if errors.Is(tt.wantErr, sentinel) {
					assert.ErrorIs(t, err, sentinel)
				} else {
					assert.NotErrorIs(t, err, sentinel)
				}
			}
		})
	}
}

func TestClientServiceLogo(t *testing.T) {
	t.Parallel()

	_, rec, client := newFakeTuner(t)

	tests := []struct {
		name      string
		serviceID int64
		wantErr   error
	}{
		{name: "logo", serviceID: grServiceID, wantErr: nil},
		// GR 26 のサービスは、ロゴの番号はあるが、画像をまだ受信していない。ストリームとは違い、503 はチューナーが足りないことではない。
		{name: "logo not received", serviceID: faketuner.ServiceItemID(0x7FE1, 0x0408), wantErr: tunerserver.ErrLogoUnavailable},
		{name: "unknown service", serviceID: 1, wantErr: tunerserver.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			logo, err := client.ServiceLogo(t.Context(), tt.serviceID)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				require.NotErrorIs(t, err, tunerserver.ErrTunerUnavailable)
				assert.Nil(t, logo)

				return
			}
			require.NoError(t, err)
			config, err := png.DecodeConfig(bytes.NewReader(logo))
			require.NoError(t, err)
			assert.Equal(t, 64, config.Width)
			assert.Equal(t, 36, config.Height)
			req := rec.last("/api/services/3273601024/logo")
			require.NotNil(t, req)
			assert.Equal(t, "kotatsu", req.UserAgent())
		})
	}
}

func TestClientBasicAuth(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		url      func(base string) string
		username string
		password string
	}{
		{
			name:     "options",
			url:      func(base string) string { return base },
			username: "user",
			password: "secret",
		},
		{
			name:     "URL",
			url:      func(base string) string { return "http://user:secret@" + base[len("http://"):] },
			username: "",
			password: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if u, p, ok := r.BasicAuth(); !ok || u != "user" || p != "secret" {
					w.WriteHeader(http.StatusUnauthorized)
					_, _ = w.Write([]byte(`{"code":401,"reason":"unauthorized"}`))

					return
				}
				_, _ = w.Write([]byte(`{"current":"3.9.0","latest":"3.9.0"}`))
			}))
			t.Cleanup(server.Close)

			client, err := mirakurun.New(&mirakurun.Options{URL: tt.url(server.URL), Username: tt.username, Password: config.Secret(tt.password)})
			require.NoError(t, err)
			version, err := client.Version(t.Context())
			require.NoError(t, err)
			assert.Equal(t, "3.9.0", version.Current)
		})
	}
}

func TestClientAPIErrorHidesCredentials(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("boom"))
	}))
	t.Cleanup(server.Close)

	client, err := mirakurun.New(&mirakurun.Options{URL: "http://user:secret@" + server.URL[len("http://"):]})
	require.NoError(t, err)
	_, err = client.Channels(t.Context())
	var apiErr *mirakurun.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusInternalServerError, apiErr.StatusCode)
	require.ErrorIs(t, err, tunerserver.ErrRefused)
	assert.Contains(t, err.Error(), "boom")
	assert.NotContains(t, err.Error(), "secret")
}

// TestClientOpenChannelStream は、チャンネルのストリームを、チャンネルの URL と優先度で開くことを確認する (#830)。
func TestClientOpenChannelStream(t *testing.T) {
	t.Parallel()

	_, rec, client := newFakeTuner(t)
	stream, err := client.OpenChannelStream(t.Context(), "GR", "27", &tunerserver.StreamOptions{Decode: true, Priority: -1})
	require.NoError(t, err)
	t.Cleanup(func() { _ = stream.Close() })

	packet := make([]byte, 188)
	_, err = io.ReadFull(stream, packet)
	require.NoError(t, err)
	assert.Equal(t, byte(0x47), packet[0], "TS packets start with the sync byte")

	req := rec.last("/api/channels/GR/27/stream")
	require.NotNil(t, req)
	assert.Equal(t, "1", req.URL.Query().Get("decode"))
	assert.Equal(t, "-1", req.Header.Get(mirakurun.PriorityHeader))
}

// TestClientDropsNUL は、番組とサービスの文字列から、PostgreSQL に保存できない NUL を除くことを確認する。
func TestClientDropsNUL(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/programs":
			_, _ = w.Write([]byte(`[{"id":1,"eventId":1,"serviceId":2,"networkId":3,"name":"\u0000番組\u0000名","description":"概要\u0000",` +
				`"extended":{"出\u0000演者":"俳優\u0000A"},"audios":[{"componentType":2,"isMain":true,"samplingRate":48000,"langs":["\u0000\u0000\u0000","eng"]}]}]`))
		case "/api/services":
			_, _ = w.Write([]byte(`[{"id":300002,"serviceId":2,"networkId":3,"name":"サービス\u0000","type":1}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
	require.NoError(t, err)

	programs, err := client.Programs(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, programs, 1)
	assert.Equal(t, "番組名", programs[0].Name)
	assert.Equal(t, "概要", programs[0].Description)
	assert.Equal(t, map[string]string{"出演者": "俳優A"}, programs[0].Extended)
	require.Len(t, programs[0].Audios, 1)
	assert.Equal(t, []string{"", "eng"}, programs[0].Audios[0].Langs)

	services, err := client.Services(t.Context())
	require.NoError(t, err)
	require.Len(t, services, 1)
	assert.Equal(t, "サービス", services[0].Name)
}

// TestClientProgramsBody は、/api/programs の配列を 1 件ずつ読んでも、encoding/json (v1) と同じに解釈することを確認する (#2226)。
func TestClientProgramsBody(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		body      string
		wantNames []string
		wantNil   []bool
		wantErr   bool
	}{
		{name: "null", body: `null`, wantNames: []string{}, wantNil: []bool{}},
		{name: "empty", body: ` [ ] `, wantNames: []string{}, wantNil: []bool{}},
		{
			name:      "programs and null",
			body:      `[{"id":1,"eventId":1,"serviceId":2,"networkId":3,"name":"a"},null,{"id":2,"eventId":2,"name":"b"}]`,
			wantNames: []string{"a", "", "b"},
			wantNil:   []bool{false, true, false},
		},
		{
			// encoding/json (v1) はフィールドの名前の大文字と小文字を区別しない。
			name:      "case-insensitive field",
			body:      `[{"EventId":7,"NAME":"c"}]`,
			wantNames: []string{"c"},
			wantNil:   []bool{false},
		},
		{
			// encoding/json (v1) は不正な UTF-8 を U+FFFD に置き換えて読む。
			name:      "invalid UTF-8",
			body:      "[{\"name\":\"d\xff\"}]",
			wantNames: []string{"d�"},
			wantNil:   []bool{false},
		},
		{name: "truncated", body: `[{"name":"e"},`, wantErr: true},
		{name: "missing end", body: `[{"name":"e"}`, wantErr: true},
		{name: "empty body", body: ``, wantErr: true},
		{name: "object", body: `{"name":"f"}`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(server.Close)
			client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
			require.NoError(t, err)

			programs, err := client.Programs(t.Context(), nil)
			if tt.wantErr {
				require.Error(t, err)

				return
			}
			require.NoError(t, err)
			names := make([]string, 0, len(programs))
			nils := make([]bool, 0, len(programs))
			for _, p := range programs {
				nils = append(nils, p == nil)
				if p == nil {
					names = append(names, "")

					continue
				}
				names = append(names, p.Name)
			}
			assert.Equal(t, tt.wantNames, names)
			assert.Equal(t, tt.wantNil, nils)
		})
	}
}
