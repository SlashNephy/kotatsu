package streamapi_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/filelib"
	"github.com/SlashNephy/kotatsu/internal/web/streamapi"
)

// brokenScope は、Google Drive の接続を確認できない。取り消されていれば、その理由を返す。
type brokenScope struct{}

var _ medialib.DriveScope = new(brokenScope)

func (brokenScope) Connected(ctx context.Context) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	return false, errors.New("the connection is broken")
}

func (brokenScope) Folders(context.Context) ([]*medialib.DriveFolder, error) {
	return []*medialib.DriveFolder{{ID: "folder", DriveID: "", Library: libraryName}}, nil
}

// TestCanceledRequestsAreNotLogged は、準備している間にクライアントが切断したときは失敗を記録せず、
// 切断していなければ、準備できなかったことを ERROR で記録することを確認する。
func TestCanceledRequestsAreNotLogged(t *testing.T) {
	t.Parallel()

	// 閉じたプールへの問い合わせは、必ず失敗する。
	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	pool.Close()
	dataDir := t.TempDir()
	store := kago.New(map[string]string{poolID: t.TempDir()}, nil).WithDataDir(t.TempDir()).WithTimeshiftDir(t.TempDir())
	libraries := medialib.NewSet(map[string]string{}, []string{}, map[string]string{}).
		WithProvider(medialib.NewDrive(nil, brokenScope{}, time.Now))

	tests := []struct {
		name    string
		handler func(logger *slog.Logger) http.Handler
		values  map[string]string
		query   string
	}{
		{
			name: "録画",
			handler: func(logger *slog.Logger) http.Handler {
				return streamapi.NewRecordingHandler(pool, store, new(downloadGate), logger, pollInterval)
			},
			values: map[string]string{"id": id.New().String()},
		},
		{
			name:    "録画のその他のファイル",
			handler: func(logger *slog.Logger) http.Handler { return streamapi.NewOtherFileHandler(pool, store, logger) },
			values:  map[string]string{"id": id.New().String(), "file": id.New().String()},
		},
		{
			name: "タイムシフト",
			handler: func(logger *slog.Logger) http.Handler {
				return streamapi.NewTimeshiftHandler(pool, store, logger, pollInterval)
			},
			values: map[string]string{"id": "3273601024"}, query: "?from=2026-10-29T12:00:00Z",
		},
		{
			name: "ライブラリ",
			handler: func(logger *slog.Logger) http.Handler {
				indexer := filelib.NewIndexer(dataDir, libraries, clocktest.NewFake(time.Now()), logger, true)

				return streamapi.NewLibraryHandler(filelib.NewSource(libraries, indexer), logger)
			},
			values: map[string]string{"id": filelib.Ref{Library: libraryName, Path: "show.ts"}.Encode()},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			serve := func(ctx context.Context) string {
				var logs bytes.Buffer
				r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/"+tt.query, nil)
				for key, value := range tt.values {
					r.SetPathValue(key, value)
				}
				tt.handler(slog.New(slog.NewTextHandler(&logs, nil))).ServeHTTP(httptest.NewRecorder(), r)

				return logs.String()
			}
			canceled, cancel := context.WithCancel(t.Context())
			cancel()

			assert.Contains(t, serve(t.Context()), "level=ERROR")
			assert.Empty(t, serve(canceled))
		})
	}
}

// disconnectingGate は、確認している間にクライアントが切断し、err で失敗する。
type disconnectingGate struct {
	disconnect context.CancelFunc
	err        error
}

var _ streamapi.DownloadGate = new(disconnectingGate)

func (g *disconnectingGate) RecordingDownloadsEnabled(ctx context.Context) (bool, error) {
	g.disconnect()
	if g.err == nil {
		return false, ctx.Err()
	}

	return false, g.err
}

// TestFailureDuringDisconnectIsLogged は、切断と重なっても、取り消しによるものでない失敗は ERROR で記録することを確認する。
func TestFailureDuringDisconnectIsLogged(t *testing.T) {
	t.Parallel()

	f := newRecordingFixture(t, nil)
	recordingID := f.recording(t, "completed")
	f.segment(t, recordingID, "a.m2ts", loadTestTS(t), 0, false)

	tests := []struct {
		name    string
		err     error
		wantLog bool
	}{
		{name: "切断による失敗", err: nil, wantLog: false},
		{name: "ほかの失敗", err: errors.New("the settings are broken"), wantLog: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var logs bytes.Buffer
			gate := &disconnectingGate{disconnect: cancel, err: tt.err}
			store := kago.New(f.pools, nil).WithDataDir(f.dir)
			handler := streamapi.NewRecordingHandler(f.pool, store, gate, slog.New(slog.NewTextHandler(&logs, nil)), pollInterval)
			r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/"+downloadQuery, nil)
			r.SetPathValue("id", recordingID.String())
			handler.ServeHTTP(httptest.NewRecorder(), r)

			if tt.wantLog {
				assert.Contains(t, logs.String(), "the settings are broken")
			} else {
				assert.Empty(t, logs.String())
			}
		})
	}
}
