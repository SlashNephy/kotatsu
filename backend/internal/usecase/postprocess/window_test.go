package postprocess_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/jobwindow"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/postprocess"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

// TestWindowMiddleware は、後処理のジョブを、時間帯の外では次の始まりまで延ばし、時間帯の中か、
// 時間帯を決めていない種類と、ほかのジョブはそのまま始めることを確認する (#2613)。
func TestWindowMiddleware(t *testing.T) {
	t.Parallel()

	tokyo, err := time.LoadLocation("Asia/Tokyo")
	require.NoError(t, err)
	// 12:00 (日本時間)。変換は 22:00〜6:00 に決め、CM の見分けは 9:00〜17:00 に決める。字幕の自動生成は決めない。
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, tokyo)
	pool, err := database.Open(t.Context(), databasetest.New(t))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))
	clk := clocktest.NewFake(now)
	changes := new(settings.Changes)
	changes.PostProcessingWindows = map[jobwindow.Kind]*jobwindow.Window{
		jobwindow.KindTranscode: {Start: 22 * 60, End: 6 * 60},
		jobwindow.KindCMDetect:  {Start: 9 * 60, End: 17 * 60},
	}
	_, err = settings.NewStore(clk, audit.NewRecorder(clk)).Update(t.Context(), pool, audit.System("test"), changes)
	require.NoError(t, err)
	middleware := postprocess.NewWindowMiddleware(pool, clk, tokyo)

	tests := []struct {
		name       string
		jobKind    string
		wantRun    bool
		wantSnooze time.Duration
	}{
		{name: "時間帯の外の変換は、22 時まで延ばす", jobKind: "recording_transcode", wantRun: false, wantSnooze: 10 * time.Hour},
		{name: "時間帯の中のライブラリの CM の見分けは始める", jobKind: "library_cm_detect", wantRun: true, wantSnooze: 0},
		{name: "時間帯を決めていない字幕の自動生成は始める", jobKind: "recording_auto_captions", wantRun: true, wantSnooze: 0},
		{name: "後処理でないジョブは始める", jobKind: "recording_join", wantRun: true, wantSnooze: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ran := false
			err := middleware.Work(t.Context(), &rivertype.JobRow{Kind: tt.jobKind}, func(_ context.Context) error {
				ran = true

				return nil
			})
			assert.Equal(t, tt.wantRun, ran)
			if tt.wantRun {
				require.NoError(t, err)

				return
			}
			var snooze *river.JobSnoozeError
			require.ErrorAs(t, err, &snooze)
			assert.Equal(t, tt.wantSnooze, snooze.Duration)
		})
	}
}
