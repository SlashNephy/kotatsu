package kyusu_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"testing"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/registry"
	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/usecase/kyusu"
)

const (
	// hlsPattern は、ライブ視聴の HLS のパス。
	hlsPattern = "GET /internal/streams/services/{id}/hls/{preset}/{audio}/{file}"
	// kyusuRole は、kyusu のロールの名前。
	kyusuRole = "kyusu"
)

// fakeInstances は、決まった kyusu のインスタンスを返す。
type fakeInstances struct {
	instances []*registry.Instance
}

func (f *fakeInstances) ListAlive(_ context.Context, role string) ([]*registry.Instance, error) {
	if role != kyusuRole {
		return []*registry.Instance{}, nil
	}

	return f.instances, nil
}

var _ kyusu.Instances = new(fakeInstances)

// fakeKyusu は、トークンを確認して、受け取ったパスを残し、パスに応じた応答を返す kyusu。
type fakeKyusu struct {
	mu    sync.Mutex
	paths []string
}

func (k *fakeKyusu) requests() []string {
	k.mu.Lock()
	defer k.mu.Unlock()

	return append([]string{}, k.paths...)
}

// newFakeKyusu は、fakeKyusu を立て、そのインスタンスを返す。
func newFakeKyusu(t *testing.T, token *kyusu.Token) (*fakeKyusu, *registry.Instance) {
	t.Helper()

	k := &fakeKyusu{mu: sync.Mutex{}, paths: []string{}}
	server := httptest.NewServer(token.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k.mu.Lock()
		k.paths = append(k.paths, r.URL.Path)
		k.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/missing.ts") {
			http.Error(w, "the live session is not running", http.StatusNotFound)

			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, "#EXTM3U\n")
	})))
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	require.NoError(t, err)

	return k, &registry.Instance{ID: uuid.New(), Role: kyusuRole, Address: address.Host}
}

func newHLSServer(t *testing.T, instances kyusu.Instances, token *kyusu.Token) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()
	mux.Handle(hlsPattern, kyusu.NewRelay(instances, token, slog.New(slog.DiscardHandler)))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return server
}

// relayed は、プロキシした応答。
type relayed struct {
	status       int
	contentType  string
	cacheControl string
	body         string
}

func fetch(t *testing.T, rawURL string) *relayed {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, rawURL, nil)
	require.NoError(t, err)
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return &relayed{
		status: resp.StatusCode, contentType: resp.Header.Get("Content-Type"), cacheControl: resp.Header.Get("Cache-Control"), body: string(body),
	}
}

// TestRelayRelaysToKyusu は、ライブ視聴の HLS を、トークンを付けて kyusu にプロキシし、
// 同じサービスと画質は、インスタンスの並びによらず同じ kyusu にプロキシすることを確認する (設計書 7.3)。
func TestRelayRelaysToKyusu(t *testing.T) {
	t.Parallel()

	token, err := kyusu.NewToken(keyMaterial)
	require.NoError(t, err)
	first, firstInstance := newFakeKyusu(t, token)
	second, secondInstance := newFakeKyusu(t, token)
	forward := newHLSServer(t, &fakeInstances{instances: []*registry.Instance{firstInstance, secondInstance}}, token)
	backward := newHLSServer(t, &fakeInstances{instances: []*registry.Instance{secondInstance, firstInstance}}, token)

	got := fetch(t, forward.URL+"/internal/streams/services/3273601024/hls/720p/1/playlist.m3u8")
	assert.Equal(t, &relayed{status: http.StatusOK, contentType: "application/vnd.apple.mpegurl", cacheControl: "no-store", body: "#EXTM3U\n"}, got)
	assert.Equal(t, http.StatusOK, fetch(t, backward.URL+"/internal/streams/services/3273601024/hls/720p/1/segment00000.ts").status)

	// どちらの tenban からも、同じ kyusu に届く。
	assert.ElementsMatch(t, []string{
		"/internal/kyusu/live/3273601024/720p/1/playlist.m3u8", "/internal/kyusu/live/3273601024/720p/1/segment00000.ts",
	}, append(first.requests(), second.requests()...))
	assert.True(t, len(first.requests()) == 2 || len(second.requests()) == 2, "both requests reach the same kyusu")

	// サービスと画質の組が違えば、ほかの kyusu も使う。
	for _, preset := range kyusu.Presets() {
		for _, service := range []string{"3273601024", "3273601025", "3273601026"} {
			require.Equal(t, http.StatusOK, fetch(t, forward.URL+"/internal/streams/services/"+service+"/hls/"+preset.Name+"/1/playlist.m3u8").status)
		}
	}
	assert.NotEmpty(t, first.requests())
	assert.NotEmpty(t, second.requests())
}

// TestRelayErrors は、kyusu がないときと、kyusu がエラーを返したときの状態を確認する。
func TestRelayErrors(t *testing.T) {
	t.Parallel()

	token, err := kyusu.NewToken(keyMaterial)
	require.NoError(t, err)
	_, instance := newFakeKyusu(t, token)
	tests := []struct {
		name       string
		instances  []*registry.Instance
		path       string
		wantStatus int
		wantBody   string
	}{
		{
			name: "kyusu が動いていない", instances: []*registry.Instance{}, path: "/internal/streams/services/3273601024/hls/720p/1/playlist.m3u8",
			wantStatus: http.StatusServiceUnavailable, wantBody: "server-side transcoding is not available; no kyusu instance is running",
		},
		{
			name: "kyusu のエラーをそのまま返す", instances: []*registry.Instance{instance}, path: "/internal/streams/services/3273601024/hls/720p/1/missing.ts",
			wantStatus: http.StatusNotFound, wantBody: "the live session is not running",
		},
		{
			name: "届かない kyusu", path: "/internal/streams/services/3273601024/hls/720p/1/playlist.m3u8",
			instances:  []*registry.Instance{{ID: uuid.New(), Role: kyusuRole, Address: "127.0.0.1:1"}},
			wantStatus: http.StatusBadGateway, wantBody: "failed to reach kyusu",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := newHLSServer(t, &fakeInstances{instances: tt.instances}, token)
			got := fetch(t, server.URL+tt.path)
			assert.Equal(t, tt.wantStatus, got.status)
			assert.Equal(t, tt.wantBody, strings.TrimSpace(got.body))
		})
	}
}

// cutKyusu は、セグメントの途中まで送り、cut が閉じるか、Relay がリクエストを取りやめたら、残りを送らずに接続を切る kyusu を立てる。
func cutKyusu(t *testing.T, cut <-chan struct{}) *registry.Instance {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp2t")
		_, _ = w.Write(make([]byte, 188*1000))
		_ = http.NewResponseController(w).Flush()
		select {
		case <-cut:
		case <-r.Context().Done():
		}
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(server.Close)
	address, err := url.Parse(server.URL)
	require.NoError(t, err)

	return &registry.Instance{ID: uuid.New(), Role: kyusuRole, Address: address.Host}
}

// TestRelayCutOff は、kyusu の応答が途中で切れたら、受け取った分で終わる正しい応答に見せず、クライアントへの応答も打ち切ることを確認する。
// 完全な応答に見えると、プレイヤーは欠けたセグメントを取得し直さない。クライアントが先に去ったときは、プロキシの失敗としてログに残さない。
func TestRelayCutOff(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// clientLeaves は、kyusu が切る前に、クライアントが読むのをやめるか。
		clientLeaves bool
		wantErr      error
		wantLogs     []string
	}{
		{name: "kyusu dies", clientLeaves: false, wantErr: io.ErrUnexpectedEOF, wantLogs: []string{"WARN: the response from kyusu was cut off"}},
		{name: "the client leaves", clientLeaves: true, wantErr: context.Canceled, wantLogs: []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			token, err := kyusu.NewToken(keyMaterial)
			require.NoError(t, err)
			cut := make(chan struct{})
			var logs bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logs, nil))
			mux := http.NewServeMux()
			mux.Handle(hlsPattern, kyusu.NewRelay(&fakeInstances{instances: []*registry.Instance{cutKyusu(t, cut)}}, token, logger))
			server := httptest.NewUnstartedServer(mux)
			// panic のスタックなど、net/http が書くものも同じログに集める。
			server.Config.ErrorLog = slog.NewLogLogger(logger.Handler(), slog.LevelError)
			server.Start()
			t.Cleanup(server.Close)

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/internal/streams/services/3273601024/hls/720p/1/segment00001.ts", nil)
			require.NoError(t, err)
			resp, err := httpclienttest.New(t).Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()
			require.Equal(t, http.StatusOK, resp.StatusCode)
			if tt.clientLeaves {
				cancel()
			} else {
				close(cut)
			}
			_, err = io.ReadAll(resp.Body)
			require.ErrorIs(t, err, tt.wantErr)

			// Relay のハンドラーが返るのを待ってから、ログを読む。
			server.Close()
			assert.Equal(t, tt.wantLogs, logLines(t, &logs))
		})
	}
}

// brokenWriter は、クライアントとの接続が切れていて、本文を書けない ResponseWriter。
type brokenWriter struct{ *httptest.ResponseRecorder }

func (brokenWriter) Write([]byte) (int, error) { return 0, syscall.EPIPE }

// TestRelayWriteError は、クライアントへの書き込みの失敗を、kyusu の応答が切れたと取り違えないことを確認する。
// 書き込みは、net/http がクライアントの切断に気づいて context を取りやめるより先に失敗することがある。
func TestRelayWriteError(t *testing.T) {
	t.Parallel()

	token, err := kyusu.NewToken(keyMaterial)
	require.NoError(t, err)
	var logs bytes.Buffer
	mux := http.NewServeMux()
	mux.Handle(hlsPattern, kyusu.NewRelay(&fakeInstances{instances: []*registry.Instance{cutKyusu(t, make(chan struct{}))}}, token, slog.New(slog.NewJSONHandler(&logs, nil))))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/internal/streams/services/3273601024/hls/720p/1/segment00001.ts", nil)

	require.NotPanics(t, func() { mux.ServeHTTP(brokenWriter{httptest.NewRecorder()}, req) })

	assert.Empty(t, logLines(t, &logs))
}

// logLines は、JSON のログを、「レベル: メッセージ」の並びにする。
func logLines(t *testing.T, logs io.Reader) []string {
	t.Helper()

	lines := []string{}
	decoder := json.NewDecoder(logs)
	for decoder.More() {
		var record struct {
			Level string `json:"level"`
			Msg   string `json:"msg"`
		}
		require.NoError(t, decoder.Decode(&record))
		lines = append(lines, record.Level+": "+record.Msg)
	}

	return lines
}

// TestRecordingRelay は、録画の仮想 HLS を、書き方をそろえた録画の ID で kyusu にプロキシし、録画の ID でないものはプロキシしないことを確認する。
func TestRecordingRelay(t *testing.T) {
	t.Parallel()

	token, err := kyusu.NewToken(keyMaterial)
	require.NoError(t, err)
	recordingID := uuid.New().String()
	tests := []struct {
		name       string
		id         string
		wantStatus int
		wantPaths  []string
	}{
		{
			name: "録画の ID", id: recordingID, wantStatus: http.StatusOK,
			wantPaths: []string{"/internal/kyusu/recordings/" + recordingID + "/720p/1/playlist.m3u8"},
		},
		{
			name: "大文字の録画の ID", id: strings.ToUpper(recordingID), wantStatus: http.StatusOK,
			wantPaths: []string{"/internal/kyusu/recordings/" + recordingID + "/720p/1/playlist.m3u8"},
		},
		{name: "サービスの ID", id: "3273601024", wantStatus: http.StatusBadRequest, wantPaths: []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			backend, instance := newFakeKyusu(t, token)
			mux := http.NewServeMux()
			mux.Handle("GET /internal/streams/recordings/{id}/hls/{preset}/{audio}/{file}",
				kyusu.NewRecordingRelay(&fakeInstances{instances: []*registry.Instance{instance}}, token, slog.New(slog.DiscardHandler)))
			server := httptest.NewServer(mux)
			t.Cleanup(server.Close)

			assert.Equal(t, tt.wantStatus, fetch(t, server.URL+"/internal/streams/recordings/"+tt.id+"/hls/720p/1/playlist.m3u8").status)
			assert.Equal(t, tt.wantPaths, backend.requests())
		})
	}
}
