package epgstationapi

import (
	"bytes"
	"encoding/json"
	"mime"
	"net/http"
	"strings"
)

// errorResponse は、EPGStation のエラーの応答。Code は HTTP の状態と同じ値にする。
type errorResponse struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// writeError は、エラーを EPGStation と同じ形の JSON で書く。
func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Del("Content-Length")
	// 保存させる応答が途中でエラーに変わると (範囲外の Range など)、エラーを録画ファイルの名前で保存させてしまう。
	w.Header().Del("Content-Disposition")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(&errorResponse{Code: status, Message: message}); err != nil {
		// 書けないのは接続が切れたときなので、伝える先がない。
		return
	}
}

// JSONErrors は、next が http.Error などでプレーンテキストで返すエラーを、EPGStation と同じ形の JSON に変える (#3350、設計書 9.8)。
// 認証、映像、ロゴ、代表画像のハンドラーは、ほかの経路と共有していてプレーンテキストで返すので、まとめてここで変える。
// エラーでない応答には触れず、書いたそばから届ける。
func JSONErrors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ew := &errorWriter{ResponseWriter: w, decided: false, status: 0, message: bytes.Buffer{}}
		next.ServeHTTP(ew, r)
		ew.finish()
	})
}

// errorWriter は、プレーンテキストのエラーの本文をバッファし、finish で JSON にして書く http.ResponseWriter。
type errorWriter struct {
	http.ResponseWriter

	// decided は、最後の応答の状態を決めたかどうか。
	decided bool
	// status は、JSON に変えるエラーの状態。0 なら、応答をそのまま流す。
	status  int
	message bytes.Buffer
}

var (
	_ http.ResponseWriter = new(errorWriter)
	_ http.Flusher        = new(errorWriter)
)

func (w *errorWriter) WriteHeader(status int) {
	// 1xx は、最後の応答の前に送るものなので、状態を決めない。
	if w.decided || status < http.StatusOK {
		if w.status == 0 {
			w.ResponseWriter.WriteHeader(status)
		}

		return
	}
	w.decided = true
	if status >= http.StatusBadRequest && w.isPlainText() {
		w.status = status

		return
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *errorWriter) Write(p []byte) (int, error) {
	if !w.decided {
		w.WriteHeader(http.StatusOK)
	}
	if w.status != 0 {
		return w.message.Write(p)
	}

	return w.ResponseWriter.Write(p)
}

// Flush は、ここまでに書いた本文を送り出す。JSON に変えるエラーは、finish でまとめて書くので送り出さない。
func (w *errorWriter) Flush() {
	if !w.decided {
		w.WriteHeader(http.StatusOK)
	}
	if w.status != 0 {
		return
	}
	// 流せない応答なら、書いたものは応答を終えるときに届く。
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap は、http.ResponseController が、書き込みの期限などを元の応答に設定できるようにする。
func (w *errorWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

// isPlainText は、応答の型がプレーンテキストか、まだ決まっていないかを返す。
func (w *errorWriter) isPlainText() bool {
	contentType := w.Header().Get("Content-Type")
	if contentType == "" {
		return true
	}
	mediaType, _, err := mime.ParseMediaType(contentType)

	return err == nil && mediaType == "text/plain"
}

// finish は、バッファしたエラーを JSON で書く。
func (w *errorWriter) finish() {
	if w.status == 0 {
		return
	}
	message := strings.TrimSpace(w.message.String())
	if message == "" {
		message = http.StatusText(w.status)
	}
	writeError(w.ResponseWriter, w.status, message)
}
