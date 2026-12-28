package captionmodel_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/captionmodel"
)

const (
	// modelBody は、手元のサーバーが返すモデルの内容。
	modelBody = "ggml model body"
	// testModelID は、テストの一覧の書き起こしのモデルの ID。
	testModelID = "test-whisper"
	// modelPath は、データディレクトリの中の、書き起こしのモデルの置き場所。
	modelPath = "whisper/ggml-model.bin"
	// vadPath は、データディレクトリの中の、VAD のモデルの置き場所。
	vadPath = "whisper/ggml-silero-vad.bin"
	// oldBody は、前に置いてあったモデルの内容。
	oldBody = "old model"
	// sileroID は、一覧の Silero VAD の ID。
	sileroID = "silero-v5.1.2"
	// stateCancelled は、取りやめたジョブの状態。
	stateCancelled = "cancelled"
	// stateRunning は、動いているジョブの状態。
	stateRunning = "running"
	schemeHTTPS  = "https"
)

type fixture struct {
	pool     *pgxpool.Pool
	clock    *clocktest.Fake
	dataDir  string
	inserter *jobs.Client
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	pool, err := database.Open(t.Context(), databasetest.NewMigrated(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	inserter, err := jobs.NewClient(pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil, PeriodicJobs: nil})
	require.NoError(t, err)

	return &fixture{pool: pool, clock: clocktest.NewFake(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)), dataDir: t.TempDir(), inserter: inserter}
}

func checksum(body string) string {
	sum := sha256.Sum256([]byte(body))

	return hex.EncodeToString(sum[:])
}

// testModel は、手元のサーバー url から落とす、書き起こしのモデル。
func testModel(url string) captionmodel.Model {
	return captionmodel.Model{
		ID: testModelID, Kind: captionmodel.KindWhisper, Name: "テスト", URL: url + "/model.bin",
		Size: int64(len(modelBody)), SHA256: checksum(modelBody), License: "MIT", Recommended: true,
	}
}

// TestWorker は、モデルを落として照合し、既定の場所に置いて記録することと、照合できなければ前のモデルを残すことを確認する。
func TestWorker(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// body と status は、手元のサーバーが返すもの。
		body   string
		status int
		// modelID と kind は、ジョブの引数。
		modelID string
		kind    captionmodel.Kind
		// wantCancel は、やり直さずに取りやめるかどうか。wantErr は、失敗するかどうか。
		wantErr    bool
		wantCancel bool
		// wantBody は、置き場所のファイルの内容。
		wantBody string
	}{
		{name: "照合できたら置き換える", body: modelBody, status: http.StatusOK, modelID: testModelID, kind: captionmodel.KindWhisper, wantErr: false, wantCancel: false, wantBody: modelBody},
		{name: "SHA-256 が違えば取りやめて前のモデルを残す", body: "ggml model BODY", status: http.StatusOK, modelID: testModelID, kind: captionmodel.KindWhisper, wantErr: true, wantCancel: true, wantBody: oldBody},
		{name: "途中で切れたらやり直す", body: "ggml", status: http.StatusOK, modelID: testModelID, kind: captionmodel.KindWhisper, wantErr: true, wantCancel: false, wantBody: oldBody},
		{name: "大きすぎるものは読み切らずにやり直す", body: modelBody + "!", status: http.StatusOK, modelID: testModelID, kind: captionmodel.KindWhisper, wantErr: true, wantCancel: false, wantBody: oldBody},
		{name: "入手先がエラーならやり直す", body: "", status: http.StatusServiceUnavailable, modelID: testModelID, kind: captionmodel.KindWhisper, wantErr: true, wantCancel: false, wantBody: oldBody},
		{name: "一覧にないモデルは取りやめる", body: modelBody, status: http.StatusOK, modelID: "unknown", kind: captionmodel.KindWhisper, wantErr: true, wantCancel: true, wantBody: oldBody},
		{name: "種類の合わないモデルは取りやめる", body: modelBody, status: http.StatusOK, modelID: testModelID, kind: captionmodel.KindVAD, wantErr: true, wantCancel: true, wantBody: oldBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			}))
			t.Cleanup(server.Close)
			dest := filepath.Join(f.dataDir, filepath.FromSlash(modelPath))
			require.NoError(t, os.MkdirAll(filepath.Dir(dest), 0o755))
			require.NoError(t, os.WriteFile(dest, []byte(oldBody), 0o600))
			worker := captionmodel.NewWorker(f.pool, f.clock, slog.New(slog.DiscardHandler), nil, f.dataDir)
			captionmodel.SetCatalog(worker, []captionmodel.Model{testModel(server.URL)})

			err := worker.Work(t.Context(), &river.Job[captionmodel.DownloadArgs]{
				JobRow: new(rivertype.JobRow), Args: captionmodel.DownloadArgs{Slot: tt.kind, ModelID: tt.modelID},
			})

			if tt.wantErr {
				require.Error(t, err)
				var cancel *rivertype.JobCancelError
				assert.Equal(t, tt.wantCancel, errors.As(err, &cancel))
			} else {
				require.NoError(t, err)
			}
			got, err := os.ReadFile(dest)
			require.NoError(t, err)
			assert.Equal(t, tt.wantBody, string(got))
			assert.NoFileExists(t, dest+".part")
			records, err := sqlc.New(f.pool).ListCaptionModels(t.Context())
			require.NoError(t, err)
			if tt.wantErr {
				assert.Empty(t, records)
			} else {
				require.Len(t, records, 1)
				assert.Equal(t, sqlc.CaptionModel{
					Kind: "WHISPER", ModelID: testModelID, Size: int64(len(modelBody)), SHA256: checksum(modelBody), InstalledAt: f.clock.Now(),
				}, records[0])
			}
		})
	}
}

// TestEnqueueTx は、同じ種類のダウンロードを重ねて入れず、ほかの種類は入れることを確認する。
func TestEnqueueTx(t *testing.T) {
	t.Parallel()

	f := newFixture(t)
	whisper, ok := captionmodel.Lookup("kotoba-whisper-v2.0-q5_0")
	require.True(t, ok)
	small, ok := captionmodel.Lookup("whisper-small-q5_1")
	require.True(t, ok)
	vad, ok := captionmodel.Lookup(sileroID)
	require.True(t, ok)
	tests := []struct {
		name  string
		model *captionmodel.Model
		want  bool
	}{
		{name: "最初のダウンロードは入れる", model: whisper, want: true},
		{name: "同じ種類のほかのモデルは重ねて入れない", model: small, want: false},
		{name: "ほかの種類は入れる", model: vad, want: true},
	}
	for _, tt := range tests {
		var inserted bool
		err := pgx.BeginFunc(t.Context(), f.pool, func(tx pgx.Tx) error {
			var err error
			inserted, err = captionmodel.EnqueueTx(t.Context(), tx, f.inserter, tt.model)

			return err
		})
		require.NoError(t, err, tt.name)
		assert.Equal(t, tt.want, inserted, tt.name)
	}
}

// insertJob は、種類 kind のモデル modelID のダウンロードのジョブを入れ、状態を state にし、errorText を最後のエラーにする。
func (f *fixture) insertJob(t *testing.T, kind captionmodel.Kind, modelID, state, errorText string) int64 {
	t.Helper()

	result, err := f.inserter.Insert(t.Context(), captionmodel.DownloadArgs{Slot: kind, ModelID: modelID}, nil)
	require.NoError(t, err)
	errs := "{}"
	if errorText != "" {
		errs = `{"{\"at\":\"2026-11-16T12:00:00Z\",\"attempt\":1,\"error\":\"` + errorText + `\",\"trace\":\"\"}"}`
	}
	_, err = f.pool.Exec(t.Context(), `UPDATE river_job SET state = $2::river_job_state, errors = $3::jsonb[],
		finalized_at = CASE WHEN $2 IN ('completed', 'cancelled', 'discarded') THEN now() END, attempt = 1, attempted_at = $4 WHERE id = $1`,
		result.Job.ID, state, errs, f.clock.Now())
	require.NoError(t, err)

	return result.Job.ID
}

// TestStatuses は、置いたモデルとダウンロードのジョブとファイルから、種類ごとの状態を決めることを確認する。
func TestStatuses(t *testing.T) {
	t.Parallel()

	kotoba, ok := captionmodel.Lookup("kotoba-whisper-v2.0-q5_0")
	require.True(t, ok)
	tests := []struct {
		name string
		// cancelledByUser は、画面から取り消したかどうか。River が、取り消したことを metadata に残す。
		cancelledByUser bool
		// record は、DB に記録した書き起こしのモデルの大きさ。0 なら記録しない。recordedBefore は、ジョブを試し始める前に記録したかどうか。
		record         int64
		recordedBefore bool
		// file は、置き場所に置くファイルの内容。空なら置かない。
		file string
		// job は、書き起こしのモデルのダウンロードのジョブの状態と最後のエラー。空なら入れない。
		jobState, jobError string
		progress           bool
		// progressBefore は、今の試行を始めるどれだけ前に進み具合を書いたか。
		progressBefore time.Duration
		// mounted は、データディレクトリをマウントしているかどうか。
		mounted bool
		cfg     config.Captions
		want    captionmodel.State
		// wantModel は、置いたモデルが一覧のものと分かるかどうか。wantSize は、置いたモデルの大きさ (置いていなければ 0)。
		wantModel      bool
		wantSize       int64
		wantDownload   bool
		wantProgress   bool
		wantOverridden bool
	}{
		{name: "置いていない", mounted: true, want: captionmodel.StateNotPlaced},
		{name: "画面から置いた", record: 9, file: "123456789", mounted: true, want: captionmodel.StatePlaced, wantModel: true, wantSize: 9},
		{name: "手で置いた", file: "1234", mounted: true, want: captionmodel.StatePlaced, wantSize: 4},
		{name: "記録の後に手で置き換えた", record: 9, file: "1234", mounted: true, want: captionmodel.StatePlaced, wantSize: 4},
		{name: "記録があってもファイルがなければ置いていない", record: 9, mounted: true, want: captionmodel.StateNotPlaced},
		{name: "マウントしていなければ記録で決める", record: 9, mounted: false, want: captionmodel.StatePlaced, wantModel: true, wantSize: 9},
		{name: "待っている", mounted: true, jobState: "available", want: captionmodel.StateDownloading, wantDownload: true},
		{name: "ダウンロードしている", mounted: true, jobState: stateRunning, progress: true, want: captionmodel.StateDownloading, wantDownload: true, wantProgress: true},
		// 止めたジョブは、同じ試行の番号でやり直す。
		{name: "止めて試した回数に数えなかった回の進み具合は出さない", mounted: true, jobState: stateRunning, progress: true, progressBefore: time.Minute, want: captionmodel.StateDownloading, wantDownload: true},
		{name: "前に置いたモデルを置き換えている", record: 9, recordedBefore: true, file: "123456789", mounted: true, jobState: stateRunning, want: captionmodel.StateDownloading, wantModel: true, wantSize: 9, wantDownload: true},
		{name: "置いて記録した後、ジョブを終える前は置いたとする", record: 9, file: "123456789", mounted: true, jobState: stateRunning, want: captionmodel.StatePlaced, wantModel: true, wantSize: 9},
		{name: "試す回数を使い切った", record: 9, file: "123456789", mounted: true, jobState: "discarded", jobError: "failed", want: captionmodel.StateFailed, wantModel: true, wantSize: 9, wantDownload: true},
		{name: "照合に失敗した", mounted: true, jobState: stateCancelled, jobError: "the SHA-256 of the downloaded model does not match", want: captionmodel.StateFailed, wantDownload: true},
		{name: "動いている間に取り消した", mounted: true, jobState: stateCancelled, jobError: "job cancelled remotely", cancelledByUser: true, want: captionmodel.StateNotPlaced},
		{name: "終えたジョブは出さない", record: 9, file: "123456789", mounted: true, jobState: "completed", want: captionmodel.StatePlaced, wantModel: true, wantSize: 9},
		{name: "設定で場所を書いた", mounted: true, cfg: config.Captions{WhisperModel: "/models/ggml.bin"}, want: captionmodel.StateNotPlaced, wantOverridden: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			recordedAt := f.clock.Now()
			if tt.recordedBefore {
				recordedAt = recordedAt.Add(-time.Hour)
			}
			if tt.record > 0 {
				require.NoError(t, sqlc.New(f.pool).UpsertCaptionModel(t.Context(), sqlc.UpsertCaptionModelParams{
					Kind: "WHISPER", ModelID: kotoba.ID, Size: tt.record, SHA256: kotoba.SHA256, Now: recordedAt,
				}))
			}
			if tt.file != "" {
				dest := filepath.Join(f.dataDir, filepath.FromSlash(modelPath))
				require.NoError(t, os.MkdirAll(filepath.Dir(dest), 0o755))
				require.NoError(t, os.WriteFile(dest, []byte(tt.file), 0o600))
			}
			if tt.jobState != "" {
				jobID := f.insertJob(t, captionmodel.KindWhisper, kotoba.ID, tt.jobState, tt.jobError)
				if tt.cancelledByUser {
					_, err := f.pool.Exec(t.Context(), `UPDATE river_job SET metadata = '{"cancel_attempted_at": "2026-11-16T12:00:00Z"}' WHERE id = $1`, jobID)
					require.NoError(t, err)
				}
				if tt.progress {
					require.NoError(t, sqlc.New(f.pool).UpsertJobProgress(t.Context(), sqlc.UpsertJobProgressParams{
						JobID: jobID, Attempt: 1, Ratio: 0.25, RemainingMs: new(int64(60000)), Now: f.clock.Now().Add(-tt.progressBefore),
					}))
				}
			}
			dataDir := ""
			if tt.mounted {
				dataDir = f.dataDir
			}

			statuses, err := captionmodel.Statuses(t.Context(), f.pool, dataDir, &tt.cfg)
			require.NoError(t, err)

			require.Len(t, statuses, 2)
			assert.Equal(t, captionmodel.KindVAD, statuses[1].Kind)
			assert.Equal(t, captionmodel.StateNotPlaced, statuses[1].State)
			got := statuses[0]
			assert.Equal(t, captionmodel.KindWhisper, got.Kind)
			assert.Equal(t, tt.want, got.State)
			assert.Equal(t, tt.wantOverridden, got.Overridden)
			if tt.wantSize == 0 {
				assert.Nil(t, got.Installed)
			} else {
				require.NotNil(t, got.Installed)
				assert.Equal(t, tt.wantSize, got.Installed.Size)
				assert.Equal(t, tt.wantModel, got.Installed.Model != nil)
			}
			assertDownload(t, got.Download, tt.wantDownload, tt.wantProgress, kotoba.ID)
		})
	}
}

// assertDownload は、ダウンロード got が、want なら modelID のもので、wantProgress なら進み具合を持つことを確認する。
func assertDownload(t *testing.T, got *captionmodel.Download, want, wantProgress bool, modelID string) {
	t.Helper()

	if !want {
		assert.Nil(t, got)

		return
	}
	require.NotNil(t, got)
	require.NotNil(t, got.Model)
	assert.Equal(t, modelID, got.Model.ID)
	if !wantProgress {
		assert.Nil(t, got.Progress)

		return
	}
	require.NotNil(t, got.Progress)
	assert.InDelta(t, 0.25, got.Progress.Ratio, 1e-9)
	assert.Equal(t, new(time.Minute), got.Progress.Remaining)
}

// TestRemove は、置いたモデルのファイルと記録を消すことと、ダウンロードしている間や、置いていなければ消さないことを確認する。
func TestRemove(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// record と file は、VAD のモデルを記録したか、置いたか。active は、VAD のダウンロードが動いているか。
		record, file, active bool
		mounted              bool
		wantErr              error
		wantModel            string
	}{
		{name: "画面から置いたモデルを消す", record: true, file: true, mounted: true, wantErr: nil, wantModel: sileroID},
		{name: "手で置いたモデルを消す", file: true, mounted: true, wantErr: nil, wantModel: ""},
		{name: "ファイルのない記録を消す", record: true, mounted: true, wantErr: nil, wantModel: sileroID},
		{name: "置いていない", mounted: true, wantErr: captionmodel.ErrNotFound},
		{name: "ダウンロードしている間は消さない", record: true, file: true, active: true, mounted: true, wantErr: captionmodel.ErrDownloading},
		{name: "マウントしていなければ消せない", record: true, file: true, mounted: false, wantErr: captionmodel.ErrNoDataDir},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			dest := filepath.Join(f.dataDir, filepath.FromSlash(vadPath))
			if tt.record {
				require.NoError(t, sqlc.New(f.pool).UpsertCaptionModel(t.Context(), sqlc.UpsertCaptionModelParams{
					Kind: "VAD", ModelID: sileroID, Size: 5, SHA256: checksum("model"), Now: f.clock.Now(),
				}))
			}
			if tt.file {
				require.NoError(t, os.MkdirAll(filepath.Dir(dest), 0o755))
				require.NoError(t, os.WriteFile(dest, []byte("model"), 0o600))
			}
			if tt.active {
				f.insertJob(t, captionmodel.KindVAD, sileroID, "running", "")
			}
			dataDir := ""
			if tt.mounted {
				dataDir = f.dataDir
			}

			var removed *sqlc.CaptionModel
			err := pgx.BeginFunc(t.Context(), f.pool, func(tx pgx.Tx) error {
				var err error
				removed, err = captionmodel.Remove(t.Context(), tx, dataDir, captionmodel.KindVAD)

				return err
			})

			records, listErr := sqlc.New(f.pool).ListCaptionModels(t.Context())
			require.NoError(t, listErr)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Len(t, records, map[bool]int{true: 1, false: 0}[tt.record])
				if tt.file {
					assert.FileExists(t, dest)
				}

				return
			}
			require.NoError(t, err)
			assert.Empty(t, records)
			assert.NoFileExists(t, dest)
			if tt.wantModel == "" {
				assert.Nil(t, removed)
			} else {
				require.NotNil(t, removed)
				assert.Equal(t, tt.wantModel, removed.ModelID)
			}
		})
	}
}

// TestAllowedHost は、ダウンロードの転送を、HTTPS の Hugging Face とその配信網にだけ許すことを確認する。
func TestAllowedHost(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		scheme string
		host   string
		want   bool
	}{
		{name: "Hugging Face", scheme: schemeHTTPS, host: "huggingface.co", want: true},
		{name: "配信網", scheme: schemeHTTPS, host: "us.aws.cdn.hf.co", want: true},
		{name: "以前の配信網", scheme: schemeHTTPS, host: "cdn-lfs.huggingface.co", want: true},
		{name: "HTTP には従わない", scheme: "http", host: "huggingface.co", want: false},
		{name: "名前の似たほかのホスト", scheme: schemeHTTPS, host: "evilhf.co", want: false},
		{name: "ほかのホスト", scheme: schemeHTTPS, host: "example.com", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, captionmodel.AllowedHost(tt.scheme, tt.host))
		})
	}
}

// TestCatalog は、一覧のモデルが、種類ごとに 1 つ勧めるものを持ち、置き場所の違う種類が入り混じらないことを確認する。
func TestCatalog(t *testing.T) {
	t.Parallel()

	recommended := map[captionmodel.Kind]int{}
	ids := map[string]bool{}
	for _, m := range captionmodel.Catalog() {
		assert.False(t, ids[m.ID], "duplicate ID %s", m.ID)
		ids[m.ID] = true
		assert.True(t, captionmodel.AllowedHost(schemeHTTPS, hostOf(t, m.URL)), m.ID)
		assert.Len(t, m.SHA256, sha256.Size*2, m.ID)
		if m.Recommended {
			recommended[m.Kind]++
		}
	}
	assert.Equal(t, map[captionmodel.Kind]int{captionmodel.KindWhisper: 1, captionmodel.KindVAD: 1}, recommended)
}

func hostOf(t *testing.T, raw string) string {
	t.Helper()

	parsed, err := url.Parse(raw)
	require.NoError(t, err)

	return parsed.Hostname()
}

// TestStatusAfterCancellingWaitingDownload は、待っているダウンロードを画面から取り消したら、前に失敗していても、
// 失敗ではなく、置いていないとすることを確認する。
func TestStatusAfterCancellingWaitingDownload(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		state     string
		lastError string
	}{
		{name: "まだ試していない", state: "available"},
		{name: "失敗して再試行を待っている", state: "retryable", lastError: "unexpected status 503"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t)
			f.insertJob(t, captionmodel.KindWhisper, "kotoba-whisper-v2.0-q5_0", tt.state, tt.lastError)
			require.NoError(t, captionmodel.Cancel(t.Context(), f.pool, f.inserter, audit.NewRecorder(f.clock), audit.System("nekonote"), captionmodel.KindWhisper))

			statuses, err := captionmodel.Statuses(t.Context(), f.pool, f.dataDir, new(config.Captions))
			require.NoError(t, err)

			assert.Equal(t, captionmodel.StateNotPlaced, statuses[0].State)
			assert.Nil(t, statuses[0].Download)
		})
	}
}
