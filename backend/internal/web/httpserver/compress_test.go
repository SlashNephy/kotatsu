package httpserver_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/testutil/httpclienttest"
	"github.com/SlashNephy/kotatsu/internal/web/httpserver"
)

const (
	gzipCoding  = "gzip"
	typeJSON    = "application/json"
	strongETag  = `"v1"`
	largeBytes  = 4096
	minimumSize = 1024

	acceptEncoding  = "Accept-Encoding"
	contentEncoding = "Content-Encoding"
)

// fetchCompressed は、handler を Compress で包んで立て、リクエストを送って、状態、ヘッダー、展開していない本文を返す。
func fetchCompressed(t *testing.T, handler http.Handler, method string, header map[string]string) (int, http.Header, []byte) {
	t.Helper()

	server := httptest.NewServer(httpserver.Compress(handler))
	t.Cleanup(server.Close)
	req, err := http.NewRequestWithContext(t.Context(), method, server.URL+"/file.js", nil)
	require.NoError(t, err)
	// Accept-Encoding を明示して送ると、net/http のクライアントは応答を展開しない。
	req.Header.Set(acceptEncoding, gzipCoding)
	for key, value := range header {
		req.Header.Set(key, value)
	}
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer func() {
		_ = resp.Body.Close()
	}()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	return resp.StatusCode, resp.Header, body
}

func gunzip(t *testing.T, compressed []byte) string {
	t.Helper()

	reader, err := gzip.NewReader(bytes.NewReader(compressed))
	require.NoError(t, err)
	body, err := io.ReadAll(reader)
	require.NoError(t, err)

	return string(body)
}

// TestCompressByResponse は、応答の型、状態、大きさ、ヘッダーごとに、圧縮するかどうかを確認する (設計書 9.1)。
func TestCompressByResponse(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		method      string
		request     map[string]string
		contentType string
		response    map[string]string
		status      int
		size        int
		compressed  bool
		wantVary    string
	}{
		{name: "JSON", contentType: typeJSON, size: largeBytes, compressed: true, wantVary: acceptEncoding},
		{name: "JSON with charset", contentType: "application/json; charset=utf-8", size: largeBytes, compressed: true, wantVary: acceptEncoding},
		{name: "GraphQL", contentType: "application/graphql-response+json", size: largeBytes, compressed: true, wantVary: acceptEncoding},
		{name: "HTML", contentType: "text/html; charset=utf-8", size: largeBytes, compressed: true, wantVary: acceptEncoding},
		{name: "JavaScript", contentType: "text/javascript; charset=utf-8", size: largeBytes, compressed: true, wantVary: acceptEncoding},
		{name: "WebAssembly", contentType: "application/wasm", size: largeBytes, compressed: true, wantVary: acceptEncoding},
		{name: "HLS playlist", contentType: "application/vnd.apple.mpegurl", size: largeBytes, compressed: true, wantVary: acceptEncoding},
		{name: "MPEG-TS", contentType: "video/mp2t", size: largeBytes},
		{name: "MP4", contentType: "video/mp4", size: largeBytes},
		{name: "WebP", contentType: "image/webp", size: largeBytes},
		{name: "font", contentType: "font/woff2", size: largeBytes},
		{name: "random bytes for the probe", contentType: "application/octet-stream", size: largeBytes},
		{name: "event stream", contentType: "text/event-stream", size: largeBytes},
		{name: "incremental delivery", contentType: `multipart/mixed; boundary="-"`, size: largeBytes},
		{name: "invalid content type", contentType: ";", size: largeBytes},
		{name: "smallest compressed size", contentType: typeJSON, size: minimumSize, compressed: true, wantVary: acceptEncoding},
		{name: "just below the smallest size", contentType: typeJSON, size: minimumSize - 1, wantVary: acceptEncoding},
		{name: "empty body", contentType: typeJSON, size: 0, wantVary: acceptEncoding},
		{name: "already encoded", contentType: typeJSON, response: map[string]string{contentEncoding: "br"}, size: largeBytes},
		{name: "existing Vary", contentType: typeJSON, response: map[string]string{"Vary": "Origin, accept-encoding"}, size: largeBytes, compressed: true, wantVary: "Origin, accept-encoding"},
		{name: "partial content", contentType: typeJSON, status: http.StatusPartialContent, size: largeBytes, wantVary: acceptEncoding},
		{name: "error", contentType: typeJSON, status: http.StatusInternalServerError, size: largeBytes, wantVary: acceptEncoding},
		{name: "no content", status: http.StatusNoContent, size: 0},
		{name: "not modified", status: http.StatusNotModified, size: 0, wantVary: acceptEncoding},
		{name: "HEAD", method: http.MethodHead, contentType: typeJSON, size: largeBytes, wantVary: acceptEncoding},
		{name: "range request", request: map[string]string{"Range": "bytes=0-1"}, contentType: typeJSON, size: largeBytes, wantVary: acceptEncoding},
		{name: "subscription request", request: map[string]string{"Accept": "Text/Event-Stream"}, contentType: typeJSON, size: largeBytes},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			want := strings.Repeat("a", tt.size)
			method, wantStatus := tt.method, tt.status
			if method == "" {
				method = http.MethodGet
			}
			if wantStatus == 0 {
				wantStatus = http.StatusOK
			}
			status, header, got := fetchCompressed(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tt.contentType != "" {
					w.Header().Set("Content-Type", tt.contentType)
				}
				if tt.size > 0 {
					w.Header().Set("Content-Length", strconv.Itoa(tt.size))
				}
				for key, value := range tt.response {
					w.Header().Set(key, value)
				}
				w.WriteHeader(wantStatus)
				// 分けて書いても、合わせた大きさで決める。
				_, _ = io.WriteString(w, want[:tt.size/2])
				_, _ = io.WriteString(w, want[tt.size/2:])
			}), method, tt.request)

			assert.Equal(t, wantStatus, status)
			assert.Equal(t, tt.contentType, header.Get("Content-Type"))
			assert.Equal(t, tt.wantVary, header.Get("Vary"))
			if tt.compressed {
				assert.Equal(t, gzipCoding, header.Get(contentEncoding))
				assert.Less(t, len(got), tt.size)
				assert.Equal(t, want, gunzip(t, got))

				return
			}
			assert.Equal(t, tt.response[contentEncoding], header.Get(contentEncoding))
			if tt.size > 0 {
				assert.Equal(t, strconv.Itoa(tt.size), header.Get("Content-Length"))
			}
			if method != http.MethodHead {
				assert.Equal(t, want, string(got))
			}
		})
	}
}

// TestCompressNegotiation は、Accept-Encoding の重みと * に従うことを確認する (RFC 9110 12.5.3)。
func TestCompressNegotiation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		accept     string
		compressed bool
	}{
		{accept: "gzip", compressed: true},
		{accept: "GZIP", compressed: true},
		{accept: "x-gzip", compressed: true},
		{accept: "gzip, deflate, br, zstd", compressed: true},
		{accept: "br;q=1.0, gzip;q=0.5", compressed: true},
		{accept: "gzip ; q=0.001", compressed: true},
		{accept: "*", compressed: true},
		{accept: "br, *;q=0.1", compressed: true},
		{accept: "identity;q=0, *", compressed: true},
		{accept: "identity;q=0.5, gzip", compressed: true},
		{accept: "", compressed: false},
		{accept: "identity", compressed: false},
		{accept: "br", compressed: false},
		{accept: "gzip;q=0", compressed: false},
		{accept: "gzip;Q=0.000", compressed: false},
		{accept: "gzip;q=0, *", compressed: false},
		{accept: "*;q=0", compressed: false},
		{accept: "gzip;q=invalid", compressed: false},
		{accept: "identity, gzip;q=0.5", compressed: false},
		// identity を書いていなければ、* の重みになる。
		{accept: "gzip;q=0.5, *", compressed: false},
		// 重みは 0 から 1 まで。読めない重みは 0 とみなす。
		{accept: "gzip;q=2", compressed: false},
		{accept: "gzip;q=-1", compressed: false},
		{accept: "gzip;q=Inf", compressed: false},
		{accept: "gzip;q=NaN", compressed: false},
		{accept: "identity;q=NaN, gzip", compressed: true},
	}
	for _, tt := range tests {
		t.Run(tt.accept, func(t *testing.T) {
			t.Parallel()

			_, header, _ := fetchCompressed(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", typeJSON)
				_, _ = io.WriteString(w, strings.Repeat("a", largeBytes))
			}), http.MethodGet, map[string]string{acceptEncoding: tt.accept})
			assert.Equal(t, tt.compressed, header.Get(contentEncoding) == gzipCoding)
			assert.Equal(t, acceptEncoding, header.Get("Vary"))
		})
	}
}

// TestCompressFileServer は、http.FileServerFS の応答で、キャッシュの検証と範囲の指定が、圧縮しても正しく働くことを確認する。
func TestCompressFileServer(t *testing.T) {
	t.Parallel()

	script := strings.Repeat("const answer = 42;\n", 1000)
	files := http.FileServerFS(fstest.MapFS{"file.js": &fstest.MapFile{Data: []byte(script), Mode: 0, ModTime: time.Time{}, Sys: nil}})
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", strongETag)
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})

	tests := []struct {
		name             string
		request          map[string]string
		wantStatus       int
		wantEncoding     string
		wantETag         string
		wantAcceptRanges string
		wantBody         string
	}{
		// 圧縮の前と後で、同じ強い ETag を使わない。
		{name: "compressed", wantStatus: http.StatusOK, wantEncoding: gzipCoding, wantETag: "W/" + strongETag, wantBody: script},
		{name: "not compressed", request: map[string]string{acceptEncoding: "identity"}, wantStatus: http.StatusOK, wantETag: strongETag, wantAcceptRanges: "bytes", wantBody: script},
		{name: "revalidation of the compressed response", request: map[string]string{"If-None-Match": "W/" + strongETag}, wantStatus: http.StatusNotModified, wantETag: strongETag},
		{name: "revalidation of the plain response", request: map[string]string{"If-None-Match": strongETag}, wantStatus: http.StatusNotModified, wantETag: strongETag},
		{name: "range", request: map[string]string{"Range": "bytes=0-4"}, wantStatus: http.StatusPartialContent, wantETag: strongETag, wantAcceptRanges: "bytes", wantBody: "const"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			status, header, got := fetchCompressed(t, handler, http.MethodGet, tt.request)
			assert.Equal(t, tt.wantStatus, status)
			assert.Equal(t, tt.wantEncoding, header.Get(contentEncoding))
			assert.Equal(t, tt.wantETag, header.Get("ETag"))
			assert.Equal(t, tt.wantAcceptRanges, header.Get("Accept-Ranges"))
			assert.Equal(t, "no-cache", header.Get("Cache-Control"))
			assert.Equal(t, acceptEncoding, header.Get("Vary"))
			if tt.wantEncoding == gzipCoding {
				assert.Equal(t, tt.wantBody, gunzip(t, got))

				return
			}
			assert.Equal(t, tt.wantBody, string(got))
		})
	}
}

// TestCompressFlush は、Flush した分を、ハンドラーが終わるのを待たずに届けることを確認する。
func TestCompressFlush(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		first      string
		compressed bool
	}{
		{name: "before the smallest size", first: "first", compressed: false},
		{name: "after the smallest size", first: strings.Repeat("first", largeBytes), compressed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			release := make(chan struct{})
			server := httptest.NewServer(httpserver.Compress(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", typeJSON)
				_, _ = io.WriteString(w, tt.first)
				assert.NoError(t, http.NewResponseController(w).Flush())
				<-release
				_, _ = io.WriteString(w, "second")
			})))
			t.Cleanup(server.Close)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
			require.NoError(t, err)
			req.Header.Set(acceptEncoding, gzipCoding)
			resp, err := httpclienttest.New(t).Do(req)
			require.NoError(t, err)
			defer func() {
				_ = resp.Body.Close()
			}()
			body := io.Reader(resp.Body)
			if tt.compressed {
				require.Equal(t, gzipCoding, resp.Header.Get(contentEncoding))
				body, err = gzip.NewReader(resp.Body)
				require.NoError(t, err)
			} else {
				require.Empty(t, resp.Header.Get(contentEncoding))
			}
			first := make([]byte, len(tt.first))
			_, err = io.ReadFull(body, first)
			require.NoError(t, err)
			assert.Equal(t, tt.first, string(first))
			close(release)
			rest, err := io.ReadAll(body)
			require.NoError(t, err)
			assert.Equal(t, "second", string(rest))
		})
	}
}

// TestCompressAbortedResponse は、ハンドラーが途中で panic したとき、圧縮した応答を、終わりまで届いたものに見せないことを確認する。
func TestCompressAbortedResponse(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(httpserver.Compress(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", typeJSON)
		_, _ = io.WriteString(w, strings.Repeat("a", largeBytes))
		_ = http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler)
	})))
	t.Cleanup(server.Close)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	req.Header.Set(acceptEncoding, gzipCoding)
	resp, err := httpclienttest.New(t).Do(req)
	require.NoError(t, err)
	defer func() {
		_ = resp.Body.Close()
	}()
	_, err = io.ReadAll(resp.Body)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

// TestCompressKeepsResponseController は、包んだ後も、書き込みの期限を設定できることを確認する。
func TestCompressKeepsResponseController(t *testing.T) {
	t.Parallel()

	status, _, _ := fetchCompressed(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}), http.MethodGet, nil)
	assert.Equal(t, http.StatusOK, status)
}

// TestDisableCompression は、本文を書き始める前にハンドラーが DisableCompression を呼んだ応答を圧縮しないことを確認する。
func TestDisableCompression(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// afterStatus は、状態を決めた後に呼ぶかどうか。
		afterStatus bool
	}{
		{name: "状態を決める前に呼ぶ", afterStatus: false},
		{name: "状態を決めた後に呼ぶ", afterStatus: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, header, got := fetchCompressed(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", typeJSON)
				if tt.afterStatus {
					w.WriteHeader(http.StatusOK)
				}
				httpserver.DisableCompression(r.Context())
				_, _ = io.WriteString(w, strings.Repeat("a", largeBytes))
			}), http.MethodGet, nil)
			assert.Empty(t, header.Get(contentEncoding))
			assert.Len(t, got, largeBytes)
		})
	}
}
