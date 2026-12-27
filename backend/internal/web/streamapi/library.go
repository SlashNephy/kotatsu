package streamapi

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
	"github.com/SlashNephy/kotatsu/internal/usecase/filelib"
	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
)

// LibraryHandler は、ライブラリのファイル (録画として登録していない TS) を配信する (GET /internal/streams/library/{id}?start=秒、設計書 5.8、7.2)。
// id は、ライブラリの名前とパスを符号化したもの (filelib.Ref.Encode)。
// 録画の再生と同じく、インデックスを使って start 秒の位置の手前の I フレームから流し、実際に流し始めた位置 (ファイルの始まりからの秒) を
// X-Kotatsu-Start で返す。HEAD でも返す。インデックスがまだできていなければ、作り始め、できた所までの I フレームから流す。
type LibraryHandler struct {
	source *filelib.Source
	logger *slog.Logger
}

var _ http.Handler = new(LibraryHandler)

// NewLibraryHandler は LibraryHandler を返す。
func NewLibraryHandler(source *filelib.Source, logger *slog.Logger) *LibraryHandler {
	return &LibraryHandler{source: source, logger: logger}
}

func (h *LibraryHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ref, ok := filelib.DecodeRef(r.PathValue("id"))
	if !ok {
		http.Error(w, "invalid file ID", http.StatusBadRequest)

		return
	}
	start, ok := parseStart(r.URL.Query().Get("start"), maxRecordingStart)
	if !ok {
		http.Error(w, "start must be a non-negative number of seconds", http.StatusBadRequest)

		return
	}
	file, err := h.source.Open(r.Context(), ref)
	switch {
	case errors.Is(err, medialib.ErrNotFound), errors.Is(err, filelib.ErrNotAFile):
		http.Error(w, "file not found", http.StatusNotFound)

		return
	case errors.Is(err, medialib.ErrInvalidPath):
		http.Error(w, "invalid file ID", http.StatusBadRequest)

		return
	case disconnected(r, err):
		// 準備している間にクライアントが切断した。
		return
	case err != nil:
		h.logger.ErrorContext(r.Context(), "failed to prepare the library stream", slog.Any("error", err))
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)

		return
	}
	// 位置を指定しなければ、録画を終えた録画と同じく、長さの決まった 1 本のファイルとして返す。Range に答えるので、
	// 端末への保存 (設計書 7.8) が、止まったところから読み直せる (#2837)。インデックスを作っている途中のファイルは、長さが決まらないので流す。
	if r.URL.Query().Get("start") == "" && !file.Recording.InProgress {
		h.serveContent(w, r, file.Recording)

		return
	}
	pos := file.Recording.Seek(start)
	w.Header().Set(StartHeader, strconv.FormatFloat(pos.At.Seconds(), 'f', 3, 64))
	writeStreamHeader(w)
	if r.Method == http.MethodHead {
		return
	}
	if err := file.Recording.Write(r.Context(), w, pos); err != nil && r.Context().Err() == nil {
		h.logger.WarnContext(r.Context(), "failed to stream the library file",
			slog.String("library", ref.Library), slog.String("path", ref.Path), slog.Any("error", err))
	}
}

// serveContent は、インデックスを作り終えたファイルを、長さの決まった 1 本のファイルとして返す。Range に答える。
func (h *LibraryHandler) serveContent(w http.ResponseWriter, r *http.Request, recording *stream.Recording) {
	content, err := recording.Content(r.Context())
	if err != nil {
		if disconnected(r, err) {
			// 開いている間にクライアントが切断した。
			return
		}
		h.logger.ErrorContext(r.Context(), "failed to open the library file", slog.Any("error", err))
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)

		return
	}
	defer content.Close()
	w.Header().Set("Content-Type", contentTypeTS)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.Time{}, content)
}
