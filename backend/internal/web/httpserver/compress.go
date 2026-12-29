package httpserver

import (
	"compress/gzip"
	"context"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	// compressMinBytes は、圧縮する応答の本文の大きさの下限 (設計書 9.1、付録 A)。
	// 1 つのパケットに収まるほど小さい応答は、縮めても届く時間が変わらない。
	compressMinBytes = 1 << 10

	gzipCoding            = "gzip"
	acceptEncodingHeader  = "Accept-Encoding"
	contentEncodingHeader = "Content-Encoding"
	contentTypeHeader     = "Content-Type"
	varyHeader            = "Vary"
	etagHeader            = "ETag"
)

// compressibleTypes は、圧縮する応答の Content-Type。ここにない型 (映像、画像、woff2 のように既に縮めたもの、SSE、multipart) は圧縮しない。
func compressibleTypes() []string {
	return []string{
		"application/graphql-response+json",
		"application/javascript",
		"application/json",
		"application/manifest+json",
		"application/vnd.apple.mpegurl",
		"application/wasm",
		"image/svg+xml",
		"text/css",
		"text/html",
		"text/javascript",
		"text/plain",
	}
}

// noCompressionKey は、応答を圧縮しないと決めたかどうかを、リクエストの context に入れるキー。
type noCompressionKey struct{}

// DisableCompression は、ctx のリクエストの応答を、Compress に圧縮させない。応答の本文を書き始める前に呼ぶ。
// 秘密の値を本文に含む応答で呼ぶ。圧縮後の大きさは本文の内容で変わるので、暗号化した通信の大きさから秘密の値を推測される手がかりになる (BREACH)。
// Compress を通らないリクエストでは、何もしない。並行に呼んでもよい。
func DisableCompression(ctx context.Context) {
	if disabled, ok := ctx.Value(noCompressionKey{}).(*atomic.Bool); ok {
		disabled.Store(true)
	}
}

// Compress は、next の応答を gzip で圧縮するミドルウェアを返す (設計書 9.1)。
//
// 圧縮するのは、gzip を受け付けるクライアントへの、状態が 200、型が compressibleTypes、本文が compressMinBytes 以上の応答だけ。
// 次の応答は、next が書いたまま送る。
//
//   - HEAD と、Range のリクエストへの応答。圧縮した本文の範囲を返すと、範囲の意味が変わる。
//   - 既に Content-Encoding のある応答。
//   - DisableCompression を呼んだ応答。
//   - 本文が compressMinBytes に届く前に Flush した応答。ハンドラーが送り出したものを待たせない。
//
// SSE (Accept: text/event-stream) のリクエストは、包まずに next に渡す。
// 映像の配信や WebSocket のように、応答を長く流すか接続を引き継ぐハンドラーは包まない。包むのは、圧縮したいルートだけにする。
func Compress(next http.Handler) http.Handler {
	// gzip.Writer は、1 つで数百 KB を確保するので、使い回す。
	writers := &sync.Pool{New: func() any { return gzip.NewWriter(io.Discard) }}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if acceptsEventStream(r) {
			next.ServeHTTP(w, r)

			return
		}
		disabled := new(atomic.Bool)
		cw := &compressWriter{
			ResponseWriter: w,
			accepted:       r.Method != http.MethodHead && r.Header.Get("Range") == "" && acceptsGzip(r.Header.Values(acceptEncodingHeader)),
			disabled:       disabled,
			writers:        writers,
			status:         0,
			decided:        false,
			pending:        []byte{},
			gz:             nil,
		}
		next.ServeHTTP(cw, r.WithContext(context.WithValue(r.Context(), noCompressionKey{}, disabled)))
		// next が panic したら、ここには来ない。gzip の終わりを書かずに接続が切れるので、クライアントは途中で切れたと分かる。
		cw.finish()
	})
}

// acceptsEventStream は、リクエストが SSE を求めているかどうかを返す。
func acceptsEventStream(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream")
}

// acceptsGzip は、Accept-Encoding の値から、gzip で圧縮した応答を返してよいかを決める (RFC 9110 12.5.3)。
// gzip か identity を書いていなければ、* の重みを使う。圧縮しない応答 (identity) に gzip より大きい重みを付けたクライアントには、圧縮しない。
func acceptsGzip(values []string) bool {
	weights := map[string]float64{}
	for element := range strings.SplitSeq(strings.Join(values, ","), ",") {
		coding, params, _ := strings.Cut(element, ";")
		coding = strings.ToLower(strings.TrimSpace(coding))
		// x-gzip は gzip の別名 (RFC 9110 8.4.1.3)。
		if coding == "x-gzip" {
			coding = gzipCoding
		}
		if coding != "" {
			weights[coding] = qualityOf(params)
		}
	}
	weight, ok := weights[gzipCoding]
	if !ok {
		weight = weights["*"]
	}
	identity, ok := weights["identity"]
	if !ok {
		identity = weights["*"]
	}
	// どちらも * の重みになるときは、圧縮する。
	return weight > 0 && weight >= identity
}

// qualityOf は、Accept-Encoding の要素のパラメーターから重み (q) を読む。書いていなければ 1、0 から 1 までの数として読めなければ 0 を返す。
func qualityOf(params string) float64 {
	name, value, ok := strings.Cut(params, "=")
	if !ok || !strings.EqualFold(strings.TrimSpace(name), "q") {
		return 1
	}
	weight, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	// NaN は、どの比較も成り立たないので、ここで除く。
	if err != nil || !(weight >= 0 && weight <= 1) {
		return 0
	}

	return weight
}

// compressWriter は、本文が compressMinBytes に届くまでバッファしてから、圧縮するかを決める http.ResponseWriter。
type compressWriter struct {
	http.ResponseWriter

	// accepted は、リクエストが圧縮した応答を受け付けるかどうか。
	accepted bool
	disabled *atomic.Bool
	// writers は、使い終えた gzip.Writer。
	writers *sync.Pool
	// status は、ハンドラーが決めた状態。0 なら、まだ決めていない。
	status int
	// decided は、圧縮するかを決め、ヘッダーを送ったかどうか。
	decided bool
	// pending は、決めるまでにバッファした本文。
	pending []byte
	// gz は、圧縮すると決めたら、本文を書く先。圧縮しないなら nil。
	gz *gzip.Writer
}

var (
	_ http.ResponseWriter = new(compressWriter)
	_ http.Flusher        = new(compressWriter)
)

func (w *compressWriter) WriteHeader(status int) {
	// 1xx は、最後の応答の前に送るものなので、状態を決めない。
	if w.decided || status < http.StatusOK {
		w.ResponseWriter.WriteHeader(status)

		return
	}
	if w.status != 0 {
		return
	}
	w.status = status
	compressible := w.compressible()
	// 304 には、200 で返すときと同じ Vary を付ける (RFC 9110 15.4.5)。http.ServeContent は、304 から Content-Type を消す。
	if compressible || status == http.StatusNotModified {
		addVary(w.Header(), acceptEncodingHeader)
	}
	if !compressible || !w.accepted || status != http.StatusOK || w.disabled.Load() {
		w.pass()
	}
}

func (w *compressWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	// 状態を決めた後に DisableCompression を呼んだ応答も、圧縮しない。
	if !w.decided && w.disabled.Load() {
		w.pass()
	}
	if !w.decided {
		if len(w.pending)+len(p) < compressMinBytes {
			w.pending = append(w.pending, p...)

			return len(p), nil
		}
		if err := w.compress(); err != nil {
			return 0, err
		}
	}
	if w.gz != nil {
		return w.gz.Write(p)
	}

	return w.ResponseWriter.Write(p)
}

// Flush は、ここまでに書いた本文を送り出す。圧縮するかを決める前なら、圧縮せずに送る。
func (w *compressWriter) Flush() {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if !w.decided {
		w.pass()
	}
	if w.gz != nil {
		_ = w.gz.Flush()
	}
	// 流せない応答なら、書いたものは応答を終えるときに届く。
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap は、http.ResponseController が、書き込みの期限などを元の応答に設定できるようにする。
func (w *compressWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// compressible は、応答の型が圧縮してよいもので、まだ圧縮していないかどうかを返す。
func (w *compressWriter) compressible() bool {
	if w.Header().Get(contentEncodingHeader) != "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(w.Header().Get(contentTypeHeader))

	return err == nil && slices.Contains(compressibleTypes(), mediaType)
}

// pass は、圧縮しないと決め、バッファした本文をそのまま送る。
func (w *compressWriter) pass() {
	w.decided = true
	w.ResponseWriter.WriteHeader(w.status)
	if len(w.pending) > 0 {
		_, _ = w.ResponseWriter.Write(w.pending)
		w.pending = nil
	}
}

// compress は、圧縮すると決め、ヘッダーを修正してから、バッファした本文を圧縮して送る。
func (w *compressWriter) compress() error {
	w.decided = true
	header := w.Header()
	header.Set(contentEncodingHeader, gzipCoding)
	header.Del("Content-Length")
	// 圧縮した本文の範囲は返せない。
	header.Del("Accept-Ranges")
	// 圧縮の前と後の本文はバイト列が違うので、同じ強い ETag を付けられない (RFC 9110 8.8.3.3)。
	// 弱い ETag にすれば、If-None-Match の比較では元の ETag と一致する。
	if etag := header.Get(etagHeader); etag != "" && !strings.HasPrefix(etag, "W/") {
		header.Set(etagHeader, "W/"+etag)
	}
	w.ResponseWriter.WriteHeader(w.status)
	gz, ok := w.writers.Get().(*gzip.Writer)
	if !ok {
		gz = gzip.NewWriter(io.Discard)
	}
	gz.Reset(w.ResponseWriter)
	w.gz = gz
	if len(w.pending) == 0 {
		return nil
	}
	_, err := gz.Write(w.pending)
	w.pending = nil

	return err
}

// finish は、ハンドラーが返った後に、残りを送る。
func (w *compressWriter) finish() {
	if w.status != 0 && !w.decided {
		w.pass()
	}
	if w.gz == nil {
		return
	}
	// 書けないのは接続が切れたときなので、伝える先がない。
	_ = w.gz.Close()
	// 使い回すまで、応答を参照したままにしない。
	w.gz.Reset(io.Discard)
	w.writers.Put(w.gz)
	w.gz = nil
}

// addVary は、Vary に name がなければ足す。
func addVary(header http.Header, name string) {
	for _, value := range header.Values(varyHeader) {
		for element := range strings.SplitSeq(value, ",") {
			if element = strings.TrimSpace(element); element == "*" || strings.EqualFold(element, name) {
				return
			}
		}
	}
	header.Add(varyHeader, name)
}
