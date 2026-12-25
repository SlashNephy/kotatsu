package streamapi

import (
	"errors"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/query"
)

// kindOther は、EPGStation からインポートした TS 以外のファイルと、録画を終えた後に変換した MP4 (#1253) の種類 (設計書 6.3)。
const kindOther = "other"

// videoContentTypeOf は、拡張子 ext の動画の種類を返す。動画でなければ false を返す。
// 動画だけを、その種類で返してブラウザで再生させる。HTML や SVG などをそのまま返すと、
// Kotatsu と同じオリジンで表示され、中のスクリプトが動きうるので、動画以外はダウンロードさせる。
// 拡張子から種類を検索する mime.types はコンテナイメージにないので、種類は自分で持つ。
func videoContentTypeOf(ext string) (string, bool) {
	switch strings.ToLower(ext) {
	case ".mp4", ".m4v":
		return "video/mp4", true
	case ".webm":
		return "video/webm", true
	case ".mkv":
		return "video/x-matroska", true
	case ".ts", ".m2ts":
		return "video/mp2t", true
	}

	return "", false
}

// OtherFileURL は、録画のその他のファイルを流す URL のパスを返す。
func OtherFileURL(recordingID, fileID uuid.UUID) string {
	return "/internal/streams/recordings/" + recordingID.String() + "/files/" + fileID.String()
}

// OtherFileHandler は、EPGStation からインポートした、エンコード済みの MP4 のような TS 以外のファイルを、そのまま流す
// (GET /internal/streams/recordings/{id}/files/{file}、設計書 6.3)。ブラウザがそのコーデックに対応していれば、そのまま再生できる。
// ファイルは、このインスタンスにマウントしたプールから読む。
type OtherFileHandler struct {
	queries *query.Queries
	store   *kago.Store
	logger  *slog.Logger
}

var _ http.Handler = new(OtherFileHandler)

// NewOtherFileHandler は OtherFileHandler を返す。
func NewOtherFileHandler(pool *pgxpool.Pool, store *kago.Store, logger *slog.Logger) *OtherFileHandler {
	return &OtherFileHandler{queries: query.New(pool), store: store, logger: logger}
}

func (h *OtherFileHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	recordingID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid recording ID", http.StatusBadRequest)

		return
	}
	fileID, err := uuid.Parse(r.PathValue("file"))
	if err != nil {
		http.Error(w, "invalid file ID", http.StatusBadRequest)

		return
	}
	files, err := h.queries.ListRecordingFiles(r.Context(), recordingID)
	if err != nil {
		h.internalError(w, r, err)

		return
	}
	var file *domain.RecordingFile
	for i := range files {
		if files[i].ID == fileID && files[i].Kind == kindOther {
			file = &files[i]
		}
	}
	if file == nil {
		http.Error(w, "the recording has no such file", http.StatusNotFound)

		return
	}

	f, err := h.store.Open(file.PoolID, file.Path)
	switch {
	case errors.Is(err, kago.ErrPoolNotMounted):
		http.Error(w, "the pool is not mounted on this instance", http.StatusServiceUnavailable)

		return
	case errors.Is(err, fs.ErrNotExist):
		http.Error(w, "the file is missing", http.StatusNotFound)

		return
	case err != nil:
		h.internalError(w, r, err)

		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		h.internalError(w, r, err)

		return
	}

	if contentType, ok := videoContentTypeOf(path.Ext(file.Path)); ok {
		w.Header().Set("Content-Type", contentType)
	} else {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(file.Path)}))
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// 直に開かれても、スクリプトを動かさず、Kotatsu のオリジンとして扱わせない。
	w.Header().Set("Content-Security-Policy", "sandbox")
	// ServeContent は、Range に答えるので、シークできる。
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// internalError は、流せなかったことを記録して 500 を返す。クライアントが切断したときは、何もしない。
func (h *OtherFileHandler) internalError(w http.ResponseWriter, r *http.Request, err error) {
	if disconnected(r, err) {
		return
	}
	h.logger.ErrorContext(r.Context(), "failed to serve the recording file", slog.Any("error", err))
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}
