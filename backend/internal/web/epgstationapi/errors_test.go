package epgstationapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/web/epgstationapi"
)

// TestJSONErrors は、プレーンテキストのエラーの応答だけを、EPGStation と同じ形の JSON に変えることを確認する (#3350)。
func TestJSONErrors(t *testing.T) {
	t.Parallel()

	const contentType, rangeHeader, disposition = "Content-Type", "Content-Range", "Content-Disposition"
	tests := []struct {
		name       string
		handler    http.HandlerFunc
		wantStatus int
		wantType   string
		wantBody   string
	}{
		{
			name: "プレーンテキストのエラー",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set(rangeHeader, "bytes */10")
				w.Header().Set(disposition, "attachment; filename=a.m2ts")
				http.Error(w, "out of range", http.StatusRequestedRangeNotSatisfiable)
			},
			wantStatus: http.StatusRequestedRangeNotSatisfiable, wantType: "application/json; charset=utf-8", wantBody: `{"code":416,"message":"out of range"}` + "\n",
		},
		{
			name:       "本文のないエラー",
			handler:    func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) },
			wantStatus: http.StatusNotFound, wantType: "application/json; charset=utf-8", wantBody: `{"code":404,"message":"Not Found"}` + "\n",
		},
		{
			name: "JSON のエラー",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set(contentType, "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"a":1}`)
			},
			wantStatus: http.StatusBadRequest, wantType: "application/json", wantBody: `{"a":1}`,
		},
		{
			name: "成功の応答",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set(contentType, "text/plain")
				_, _ = io.WriteString(w, "ok")
			},
			wantStatus: http.StatusOK, wantType: "text/plain", wantBody: "ok",
		},
		{
			name:       "リダイレクト",
			handler:    func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotModified) },
			wantStatus: http.StatusNotModified, wantType: "", wantBody: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			rec := httptest.NewRecorder()
			epgstationapi.JSONErrors(tt.handler).ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody))
			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, tt.wantType, rec.Header().Get(contentType))
			assert.Equal(t, tt.wantBody, rec.Body.String())
			if tt.wantStatus == http.StatusRequestedRangeNotSatisfiable {
				assert.Equal(t, "bytes */10", rec.Header().Get(rangeHeader))
				assert.Empty(t, rec.Header().Get(disposition), "エラーを録画ファイルの名前で保存させない")
			}
		})
	}
}

// TestJSONErrorsKeepsStreaming は、流し続ける応答を、書いたそばから届け、書き込みの期限も設定できることを確認する。
func TestJSONErrorsKeepsStreaming(t *testing.T) {
	t.Parallel()

	done := make(chan struct{})
	server := httptest.NewServer(epgstationapi.JSONErrors(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		controller := http.NewResponseController(w)
		assert.NoError(t, controller.SetWriteDeadline(time.Now().Add(time.Minute)))
		_, _ = io.WriteString(w, "ts")
		assert.NoError(t, controller.Flush())
		<-done
	})))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(done) })

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, http.NoBody)
	require.NoError(t, err)
	res, err := server.Client().Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { _ = res.Body.Close() })
	body := make([]byte, 2)
	_, err = io.ReadFull(res.Body, body)
	require.NoError(t, err)
	assert.Equal(t, "ts", string(body))
}

// TestRequireEnabledErrors は、無効の間の 404 を、ほかの知らないパスと同じ応答のままにし、設定を読めないときは JSON で返すことを確認する (#3350)。
func TestRequireEnabledErrors(t *testing.T) {
	t.Parallel()

	serve := func(handler http.Handler) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody))

		return rec
	}
	disabled := new(apiGate)
	disabled.disabled.Store(true)
	got, unknown := serve(epgstationapi.RequireEnabled(disabled, http.NotFoundHandler())), serve(http.NotFoundHandler())
	assert.Equal(t, unknown.Body.String(), got.Body.String())
	assert.Equal(t, unknown.Header(), got.Header())

	for status, gateErr := range map[int]error{
		http.StatusInternalServerError: io.ErrUnexpectedEOF,
		http.StatusServiceUnavailable:  settings.ErrDatabaseUnavailable,
	} {
		broken := serve(epgstationapi.RequireEnabled(&apiGate{err: gateErr}, http.NotFoundHandler()))
		var body struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		require.NoError(t, json.Unmarshal(broken.Body.Bytes(), &body))
		assert.Equal(t, status, broken.Code)
		assert.Equal(t, status, body.Code)
		assert.Equal(t, http.StatusText(status), body.Message)
	}
}

// TestWithDownload は、isDownload が true のときだけ、録画の配信に download を渡すことを確認する (#3350)。
func TestWithDownload(t *testing.T) {
	t.Parallel()

	for query, want := range map[string]bool{"": false, "?isDownload=false": false, "?isDownload=true": true, "?isDownload=true&x=1": true} {
		var got bool
		mux := http.NewServeMux()
		mux.Handle("GET /api/videos/{id}", epgstationapi.WithDownload(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got = r.URL.Query().Has("download")
			assert.Equal(t, "5", r.PathValue("id"))
		})))
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/videos/5"+query, http.NoBody))
		assert.Equal(t, want, got, query)
	}
}
