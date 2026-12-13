package graph_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/testutil/tstest"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const timeshiftStreamRates = `query($service: ID!, $at: Time!) {
	timeshiftStreamRates(service: $service, at: $at) { videoBps audioBps otherBps psiBps unknownBps totalBps } }`

type timeshiftStreamRatesResult struct {
	TimeshiftStreamRates *struct {
		VideoBps   int `json:"videoBps"`
		AudioBps   int `json:"audioBps"`
		OtherBps   int `json:"otherBps"`
		PsiBps     int `json:"psiBps"`
		UnknownBps int `json:"unknownBps"`
		TotalBps   int `json:"totalBps"`
	} `json:"timeshiftStreamRates"`
}

// TestTimeshiftStreamRates は、視聴者が、バッファの指定した放送時刻の位置の内訳を読めることを確認する (#2665)。
// 区間の TS を読めない位置と、タイムシフトのディレクトリがない tenban では null を返す。
func TestTimeshiftStreamRates(t *testing.T) {
	t.Parallel()

	const packetBits = ts.PacketSize * 8
	tests := []struct {
		name       string
		configured bool
		// at は、チャンクの始まりからの時間。
		at        time.Duration
		wantNull  bool
		wantVideo int
		wantPSI   int
	}{
		// 0.5 秒ごとに、I フレーム、PAT と PMT、PCR、P フレーム 3 個を並べたので、1 秒の区間は、映像 10 パケットと番組情報 4 パケット。
		{name: "バッファの中", configured: true, at: 2 * time.Second, wantNull: false, wantVideo: 10 * packetBits, wantPSI: 4 * packetBits},
		{name: "バッファより後", configured: true, at: time.Hour, wantNull: true, wantVideo: 0, wantPSI: 0},
		{name: "タイムシフトのディレクトリがない", configured: false, at: 2 * time.Second, wantNull: true, wantVideo: 0, wantPSI: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			opts := &graph.Options{DataDir: t.TempDir()}
			bufferDir := t.TempDir()
			if tt.configured {
				opts.TimeshiftDir = bufferDir
			}
			f := newFixture(t, opts)
			f.syncEPG(t)
			startedAt := f.clock.Now().Add(-time.Minute)
			s := tstest.NewStream(1024)
			for i := range 20 {
				at := uint64(9_000_000 + i*45_000)
				s.Keyframe(at).Tables().PCR(at).Frame(at).Frame(at).Frame(at)
			}
			data := s.Bytes()
			require.NoError(t, os.MkdirAll(filepath.Join(bufferDir, "3273601024"), 0o755))
			path := "3273601024/a.m2ts"
			require.NoError(t, os.WriteFile(filepath.Join(bufferDir, path), data, 0o600))
			var index bytes.Buffer
			writer, err := ts.NewIndexWriter(&index)
			require.NoError(t, err)
			_, err = ts.NewAnalyzer(&ts.AnalyzerOptions{Index: writer}).Write(data)
			require.NoError(t, err)
			chunkID := id.New()
			location := kago.IndexLocation(chunkID)
			require.NoError(t, os.MkdirAll(filepath.Join(opts.DataDir, chunkID.String()), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(opts.DataDir, location.Path), index.Bytes(), 0o600))
			_, err = f.pool.Exec(t.Context(), `INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at) VALUES ($1, 7200, $2, $2)`,
				timeshiftServiceKey, startedAt)
			require.NoError(t, err)
			_, err = f.pool.Exec(t.Context(), `INSERT INTO timeshift_chunks (id, service_id, path, size, started_at, ended_at, created_at)
				VALUES ($1, $2, $3, $4, $5, $6, $5)`, chunkID, timeshiftServiceKey, path, len(data), startedAt, startedAt.Add(10*time.Second))
			require.NoError(t, err)

			viewer := f.as(t, "viewer", domain.RoleViewer)
			var got timeshiftStreamRatesResult
			require.Empty(t, viewer.query(t, timeshiftStreamRates,
				map[string]any{varService: timeshiftServiceID(), "at": startedAt.Add(tt.at).Format(time.RFC3339Nano)}, &got))
			if tt.wantNull {
				assert.Nil(t, got.TimeshiftStreamRates)

				return
			}
			require.NotNil(t, got.TimeshiftStreamRates)
			assert.Equal(t, tt.wantVideo, got.TimeshiftStreamRates.VideoBps)
			assert.Equal(t, tt.wantPSI, got.TimeshiftStreamRates.PsiBps)
			assert.Equal(t, 0, got.TimeshiftStreamRates.AudioBps)
			assert.Equal(t, 0, got.TimeshiftStreamRates.OtherBps)
			assert.Equal(t, 0, got.TimeshiftStreamRates.UnknownBps)
			assert.Equal(t, tt.wantVideo+tt.wantPSI, got.TimeshiftStreamRates.TotalBps)
		})
	}
}
