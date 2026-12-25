package streamapi

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"strconv"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
)

// RecordingHandler は、録画を配信する (GET /internal/streams/recordings/{id}?start=秒)。download を付けると、録画ファイルの名前で保存させる。
// 録画を終えた録画を start なしで要求されたら、長さを返し、HTTP の Range に答える。外部プレイヤーは Range でシークする。
//
// インデックスを使って、録画の始まりから start 秒の位置を GOP の先頭のバイト位置に変換し、そこからセグメントを連結して流す。
// 引き継ぎで重なった区間は切り詰める。録画中の録画は、ファイルの末尾まで読んだら、ファイルが伸びるのを待ちながら流し続ける。
type RecordingHandler struct {
	source *stream.RecordingSource
	gate   DownloadGate
	logger *slog.Logger
}

// DownloadGate は、管理者が録画のダウンロードを有効にしているかを返す (#1762)。*settings.URLGate が満たす。
type DownloadGate interface {
	RecordingDownloadsEnabled(ctx context.Context) (bool, error)
}

var _ DownloadGate = new(settings.URLGate)

var _ http.Handler = new(RecordingHandler)

// NewRecordingHandler は RecordingHandler を返す。store は、このインスタンスにマウントされたプール。
// gate で、download を受け付けるかを確認する。pollInterval が 0 なら 500 ミリ秒にする。
func NewRecordingHandler(pool *pgxpool.Pool, store *kago.Store, gate DownloadGate, logger *slog.Logger, pollInterval time.Duration) *RecordingHandler {
	return &RecordingHandler{source: stream.NewRecordingSource(pool, store, pollInterval), gate: gate, logger: logger}
}

func (h *RecordingHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	recordingID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid recording ID", http.StatusBadRequest)

		return
	}
	start, ok := parseStart(r.URL.Query().Get("start"), maxRecordingStart)
	if !ok {
		http.Error(w, "start must be a non-negative number of seconds", http.StatusBadRequest)

		return
	}
	recording, err := h.source.Open(r.Context(), recordingID)
	switch {
	case errors.Is(err, stream.ErrRecordingNotFound), errors.Is(err, stream.ErrNoSegment):
		http.Error(w, err.Error(), http.StatusNotFound)

		return
	case errors.Is(err, stream.ErrNotMounted):
		http.Error(w, err.Error(), http.StatusServiceUnavailable)

		return
	case err != nil:
		h.internalError(w, r, err)

		return
	}

	// download を付けたら、録画ファイルの名前で保存させる (#474)。録画中の録画は、長さが決まらないので保存させない。
	// 管理者が録画のダウンロードを有効にしていなければ、保存させない (#1762)。
	download := r.URL.Query().Has("download")
	if download && !h.downloadsEnabled(w, r) {
		return
	}
	if download && r.URL.Query().Has("start") {
		http.Error(w, "start cannot be combined with download; the whole recording is downloaded", http.StatusBadRequest)

		return
	}
	if download && recording.InProgress {
		http.Error(w, "the recording is still in progress; download it after it finishes", http.StatusConflict)

		return
	}
	if !recording.InProgress && r.URL.Query().Get("start") == "" {
		if download {
			w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": recording.FileName()}))
		}
		h.serveContent(w, r, recording)

		return
	}
	// 流し始めるのは、指定した位置の手前の I フレームから。実際に流し始めた位置を返し、画面はそれを再生位置の起点にする (#536)。
	// インデックスのないセグメントは、その始まりから流すので、指定した位置と大きくずれる。HEAD でも返すので、先に位置だけを取得できる。
	pos := recording.Seek(start)
	w.Header().Set(StartHeader, strconv.FormatFloat(pos.At.Seconds(), 'f', 3, 64))
	writeStreamHeader(w)
	if r.Method == http.MethodHead {
		return
	}
	if err := recording.Write(r.Context(), w, pos); err != nil && r.Context().Err() == nil {
		h.logger.WarnContext(r.Context(), "failed to stream the recording", slog.String("recording_id", recordingID.String()), slog.Any("error", err))
	}
}

// downloadsEnabled は、管理者が録画のダウンロードを有効にしているかを確認する。有効でなければ、応答を書いて false を返す。
func (h *RecordingHandler) downloadsEnabled(w http.ResponseWriter, r *http.Request) bool {
	enabled, err := h.gate.RecordingDownloadsEnabled(r.Context())
	switch {
	case errors.Is(err, settings.ErrDatabaseUnavailable):
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)

		return false
	case err != nil:
		h.internalError(w, r, err)

		return false
	case !enabled:
		http.Error(w, "recording downloads are disabled by the administrator", http.StatusForbidden)

		return false
	}

	return true
}

// serveContent は、録画を終えた録画を、長さの決まった 1 本のファイルとして返す。Range に答えるので、外部プレイヤーがシークできる (#535)。
func (h *RecordingHandler) serveContent(w http.ResponseWriter, r *http.Request, recording *stream.Recording) {
	content, err := recording.Content(r.Context())
	if err != nil {
		h.internalError(w, r, err)

		return
	}
	defer content.Close()
	w.Header().Set("Content-Type", contentTypeTS)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.Time{}, content)
}

// StartHeader は、録画を流し始めた位置 (録画の始まりからの秒) を返す応答のヘッダー。
const StartHeader = "X-Kotatsu-Start"

// maxRecordingStart は、録画とライブラリのファイルの開始位置の上限 (設計書 付録 A)。
const maxRecordingStart = 24 * time.Hour

// parseStart は、開始位置の秒を読む。空なら 0 にする。負の値と、limit を超える値は受け付けない。
func parseStart(raw string, limit time.Duration) (time.Duration, bool) {
	if raw == "" {
		return 0, true
	}
	seconds, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(seconds) || seconds < 0 || seconds > limit.Seconds() {
		return 0, false
	}

	return time.Duration(seconds * float64(time.Second)), true
}

// internalError は、準備できなかったことを記録して 500 を返す。準備している間にクライアントが切断したときは、何もしない。
func (h *RecordingHandler) internalError(w http.ResponseWriter, r *http.Request, err error) {
	if disconnected(r, err) {
		return
	}
	h.logger.ErrorContext(r.Context(), "failed to prepare the recording stream", slog.Any("error", err))
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}
