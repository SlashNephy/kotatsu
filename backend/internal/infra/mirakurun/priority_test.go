package mirakurun_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/mirakurun"
)

// priorityUser は、優先度を変えるチューナーの利用者の ID。区切りの / を URL でエスケープすることも検査する。
const priorityUser = "user/1"

// priorityServer は、優先度を変える API (#2753) を持つ Mahiron か、持たない Mahiron か、Mirakurun として振る舞うスタブ。
// PUT /api/tuners/users/{id}/priority を受けたら、受けた要求を控え、status を返す。
type priorityServer struct {
	// mahiron は、/api/version で Mahiron と名乗るかどうか。hasAPI は、優先度を変える API を持つかどうか。
	mahiron, hasAPI bool
	// dropProbe は、API があるかを判定する GET の接続を、応答せずに切るかどうか。
	dropProbe bool
	status    int

	mu       sync.Mutex
	requests []priorityRequest
}

// priorityRequest は、スタブが受けた PUT の要求。
type priorityRequest struct {
	path, contentType, body string
}

func (s *priorityServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == pathVersion && s.mahiron:
		_, _ = w.Write([]byte(`{"current":"5.3.4","latest":"","server":"mahiron"}`))
	case r.URL.Path == pathVersion:
		_, _ = w.Write([]byte(`{"current":"4.0.0","latest":"4.0.0"}`))
	case s.dropProbe && r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/tuners/users/"):
		if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
			_ = conn.Close()
		}
	case s.hasAPI && r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/tuners/users/"):
		// Mahiron と同じく、URL はあるが GET は受け付けないことを返す。
		w.WriteHeader(http.StatusMethodNotAllowed)
	case s.hasAPI && r.Method == http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		s.requests = append(s.requests, priorityRequest{path: r.URL.EscapedPath(), contentType: r.Header.Get("Content-Type"), body: string(body)})
		s.mu.Unlock()
		w.WriteHeader(s.status)
		if s.status == http.StatusNotFound {
			_, _ = w.Write([]byte(`{"code":404,"reason":"tuner user not found"}`))
		}
	default:
		http.NotFound(w, r)
	}
}

func (s *priorityServer) received() []priorityRequest {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]priorityRequest{}, s.requests...)
}

func TestDetectPriorityChange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		mahiron   bool
		hasAPI    bool
		dropProbe bool
		want      bool
	}{
		{name: "優先度を変える API を持つ Mahiron", mahiron: true, hasAPI: true, want: true},
		{name: "優先度を変える API を持たない Mahiron", mahiron: true, hasAPI: false, want: false},
		{name: "API を持つかの判定が届かなければ、持たないとみなす", mahiron: true, hasAPI: true, dropProbe: true, want: false},
		{name: "Mirakurun", mahiron: false, hasAPI: false, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(&priorityServer{mahiron: tt.mahiron, hasAPI: tt.hasAPI, dropProbe: tt.dropProbe, status: http.StatusNoContent})
			t.Cleanup(server.Close)
			client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
			require.NoError(t, err)

			got, err := client.Detect(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.PriorityChange)
		})
	}
}

func TestChangeStreamPriority(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mahiron bool
		hasAPI  bool
		status  int
		userID  string
		// wantSent は、PUT を送るかどうか。
		wantSent        bool
		wantUnsupported bool
		wantErr         bool
	}{
		{name: "優先度を変える", mahiron: true, hasAPI: true, status: http.StatusNoContent, userID: priorityUser, wantSent: true},
		{name: "ストリームが終わっている", mahiron: true, hasAPI: true, status: http.StatusNotFound, userID: priorityUser, wantSent: true, wantUnsupported: true, wantErr: true},
		{name: "サーバーが失敗する", mahiron: true, hasAPI: true, status: http.StatusInternalServerError, userID: priorityUser, wantSent: true, wantErr: true},
		{name: "API を持たない Mahiron には送らない", mahiron: true, hasAPI: false, userID: priorityUser, wantUnsupported: true, wantErr: true},
		{name: "Mirakurun には送らない", mahiron: false, hasAPI: false, userID: priorityUser, wantUnsupported: true, wantErr: true},
		{name: "利用者の ID が分からなければ送らない", mahiron: true, hasAPI: true, status: http.StatusNoContent, userID: "", wantUnsupported: true, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stub := &priorityServer{mahiron: tt.mahiron, hasAPI: tt.hasAPI, status: tt.status}
			server := httptest.NewServer(stub)
			t.Cleanup(server.Close)
			client, err := mirakurun.New(&mirakurun.Options{URL: server.URL})
			require.NoError(t, err)

			err = client.ChangeStreamPriority(t.Context(), tt.userID, -1)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantUnsupported, errors.Is(err, tunerserver.ErrPriorityChangeUnsupported))
			if tt.wantSent {
				assert.Equal(t, []priorityRequest{
					{path: "/api/tuners/users/user%2F1/priority", contentType: "application/json", body: `{"priority":-1}`},
				}, stub.received())
			} else {
				assert.Empty(t, stub.received())
			}
		})
	}
}
