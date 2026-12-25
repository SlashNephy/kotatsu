package captureapi_test

import (
	"bytes"
	"context"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/capture"
	"github.com/SlashNephy/kotatsu/internal/web/captureapi"
)

// stalledUpload は、本文の途中で止まったままのアップロード。読み取りの期限が来るまで、本文の読み取りは終わらない。
type stalledUpload struct {
	*httptest.ResponseRecorder

	sent     *bytes.Reader
	deadline time.Time
	// reading は、ハンドラーが本文を読み始めたかどうか。done は、ハンドラーが返ったかどうか。
	reading, done atomic.Bool
}

// SetReadDeadline は、http.ResponseController から呼ばれる。
func (u *stalledUpload) SetReadDeadline(deadline time.Time) error {
	u.deadline = deadline

	return nil
}

func (u *stalledUpload) Read(p []byte) (int, error) {
	u.reading.Store(true)
	if u.sent.Len() > 0 {
		return u.sent.Read(p)
	}
	if u.deadline.IsZero() {
		select {}
	}
	time.Sleep(time.Until(u.deadline))

	return 0, os.ErrDeadlineExceeded
}

func (u *stalledUpload) Close() error { return nil }

// startStalledUploads は、userID として、画像の途中で止まったままのアップロードを n 件始める。
func startStalledUploads(t *testing.T, handler http.Handler, userID uuid.UUID, n int) []*stalledUpload {
	t.Helper()

	uploads := make([]*stalledUpload, 0, n)
	for range n {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		image, err := writer.CreateFormFile(captureapi.ImagePart, "capture.png")
		require.NoError(t, err)
		_, err = image.Write([]byte(pngImage))
		require.NoError(t, err)
		uploads = append(uploads, startStalledUpload(context.WithoutCancel(t.Context()), handler, userID, body.Bytes(), writer.FormDataContentType()))
	}
	synctest.Wait()

	return uploads
}

// startStalledUpload は、userID として、sent を送ったところで止まるアップロードを始める。
func startStalledUpload(ctx context.Context, handler http.Handler, userID uuid.UUID, sent []byte, contentType string) *stalledUpload {
	upload := &stalledUpload{
		ResponseRecorder: httptest.NewRecorder(), sent: bytes.NewReader(sent), deadline: time.Time{}, reading: atomic.Bool{}, done: atomic.Bool{},
	}
	ctx = auth.WithPrincipal(ctx, &auth.Principal{UserID: userID, Role: domain.RoleViewer})
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/internal/media/captures", upload)
	req.Header.Set("Content-Type", contentType)
	go func() {
		handler.ServeHTTP(upload, req)
		upload.done.Store(true)
	}()

	return upload
}

// newStalledUploadHandler は、DB を使わずに、本文を読むところまでを試すハンドラーを返す。
func newStalledUploadHandler(t *testing.T) http.Handler {
	t.Helper()

	logger := slog.New(slog.DiscardHandler)
	store := kago.New(nil, func(string) (uint64, error) { return 1 << 40, nil }).WithDataDir(t.TempDir())

	return captureapi.NewUploadHandler(nil, capture.New(store, clock.Real{}, logger, maxImageBytes), logger)
}

// countReading は、本文を読んでいる途中のアップロードを数える。
func countReading(uploads []*stalledUpload) int {
	n := 0
	for _, upload := range uploads {
		if upload.reading.Load() && !upload.done.Load() {
			n++
		}
	}

	return n
}

// countStatus は、status で終わったアップロードを数える。
func countStatus(uploads []*stalledUpload, status int) int {
	n := 0
	for _, upload := range uploads {
		if upload.done.Load() && upload.Code == status {
			n++
		}
	}

	return n
}

// TestUploadLimitsStalledUploads は、途中で止まったアップロードを並べても、同時に読み込むのはユーザーごとに上限までで、
// ほかのユーザーのアップロードは待たせず、止まったものは期限で打ち切ることを確認する。
func TestUploadLimitsStalledUploads(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		handler := newStalledUploadHandler(t)
		alice, bob := uuid.New(), uuid.New()

		first := startStalledUploads(t, handler, alice, captureapi.MaxConcurrentUploads)
		time.Sleep(time.Second)
		waiting := startStalledUploads(t, handler, alice, 2*captureapi.MaxConcurrentUploads)
		others := startStalledUploads(t, handler, bob, 1)
		assert.Equal(t, captureapi.MaxConcurrentUploads, countReading(first))
		assert.Equal(t, 0, countReading(waiting))
		assert.Equal(t, 1, countReading(others))

		// 先に始めたものが期限で打ち切られ、待っていたものが、空いた枠の分だけ読み始める。
		time.Sleep(captureapi.UploadTimeout - time.Second)
		synctest.Wait()
		assert.Equal(t, captureapi.MaxConcurrentUploads, countStatus(first, http.StatusRequestTimeout))
		assert.Equal(t, captureapi.MaxConcurrentUploads, countReading(waiting))

		// 枠が空かなかったものは、待つ期限で拒否される。
		time.Sleep(time.Second)
		synctest.Wait()
		assert.Equal(t, captureapi.MaxConcurrentUploads, countStatus(waiting, http.StatusTooManyRequests))

		time.Sleep(captureapi.UploadTimeout)
		synctest.Wait()
		assert.Equal(t, captureapi.MaxConcurrentUploads, countStatus(waiting, http.StatusRequestTimeout))
	})
}

// TestUploadTimesOutAfterLastPart は、すべてのパートを送った後に、本文を終えずに止まったアップロードも、期限で打ち切ることを確認する。
func TestUploadTimesOutAfterLastPart(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		metadata, err := writer.CreateFormField(captureapi.MetadataPart)
		require.NoError(t, err)
		_, err = metadata.Write([]byte(`{"serviceName":"NHK総合","broadcastAt":"2026-10-10T11:59:00Z","takenAt":"2026-10-10T12:00:00Z"}`))
		require.NoError(t, err)
		image, err := writer.CreateFormFile(captureapi.ImagePart, "capture.png")
		require.NoError(t, err)
		_, err = image.Write([]byte(pngImage))
		require.NoError(t, err)
		require.NoError(t, writer.Close())

		upload := startStalledUpload(t.Context(), newStalledUploadHandler(t), uuid.New(), body.Bytes(), writer.FormDataContentType())
		time.Sleep(captureapi.UploadTimeout)
		synctest.Wait()

		require.True(t, upload.done.Load())
		assert.Equal(t, http.StatusRequestTimeout, upload.Code)
	})
}

// TestUploadCanceledWhileWaiting は、枠が空くのを待っている間にリクエストが取りやめになったら、混んでいると答えずに、すぐに待つのをやめることを確認する。
func TestUploadCanceledWhileWaiting(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		handler := newStalledUploadHandler(t)
		userID := uuid.New()
		startStalledUploads(t, handler, userID, captureapi.MaxConcurrentUploads)
		ctx, cancel := context.WithCancel(t.Context())
		waiting := startStalledUpload(ctx, handler, userID, nil, "")
		synctest.Wait()
		require.False(t, waiting.done.Load())

		cancel()
		synctest.Wait()

		assert.True(t, waiting.done.Load())
		assert.NotEqual(t, http.StatusTooManyRequests, waiting.Code)
		// 読み込んでいるものが期限で打ち切られるまで進め、残った goroutine をなくす。
		time.Sleep(captureapi.UploadTimeout)
	})
}
