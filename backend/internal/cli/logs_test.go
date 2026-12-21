package cli_test

import (
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/cli"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/config"
	"github.com/SlashNephy/kotatsu/internal/lib/logring"
	"github.com/SlashNephy/kotatsu/internal/lib/redact"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/google"
)

// TestLogReportMasksGoogleSecrets は、管理者に返すログの報告で、登録した Google の OAuth クライアントのシークレットを
// マスクすることを確認する (#2328)。Google の連携を使えないとき (部品が nil) も、報告を作れることを確認する。
func TestLogReportMasksGoogleSecrets(t *testing.T) {
	t.Parallel()

	const clientSecret = "google-client-secret-for-log-report"
	tests := []struct {
		name string
		// useGoogle は、Google の連携の部品を渡すか。
		useGoogle bool
		want      string
	}{
		{name: "Google is available", useGoogle: true, want: "refresh failed client_secret=" + redact.SecretMark},
		{name: "Google is unavailable", useGoogle: false, want: "refresh failed client_secret=" + clientSecret},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dbConfig := databasetest.New(t)
			pool, err := database.Open(t.Context(), dbConfig)
			require.NoError(t, err)
			t.Cleanup(pool.Close)
			require.NoError(t, database.Migrate(t.Context(), slog.New(slog.DiscardHandler), new(clock.Real), pool))
			env := testEnv()
			env["KOTATSU_DATABASE_URL"] = dbConfig.URL.Value()
			lookupEnv := func(key string) (string, bool) {
				v, ok := env[key]

				return v, ok
			}
			cfg, err := config.Load("", lookupEnv)
			require.NoError(t, err)
			clk := clocktest.NewFake(time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
			googleService, err := google.NewService(&google.Options{
				Clock: clk, Recorder: audit.NewRecorder(clk), AppSecret: testKeyMaterial, HTTPClient: nil,
				Logger: slog.New(slog.DiscardHandler), ReservedLibraryNames: nil, URL: "",
			})
			require.NoError(t, err)
			require.NoError(t, googleService.UpdateApp(t.Context(), pool, audit.System("test"),
				&google.AppChanges{ClientID: "client", ClientSecret: new(clientSecret)}))
			buffer := logring.NewBuffer(10, 0)
			buffer.Add(logring.Line{Time: clk.Now().UnixMilli(), Level: logring.LevelWarn, Text: "refresh failed client_secret=" + clientSecret})
			deps := &cli.Deps{Config: cfg, DB: pool, Clock: clk, LookupEnv: lookupEnv, Logs: buffer}
			if !tt.useGoogle {
				googleService = nil
			}

			service, err := cli.NewLogReport(deps, googleService)
			require.NoError(t, err)
			report, err := service.Report(t.Context(), "kotatsu.test")
			require.NoError(t, err)
			require.NotEmpty(t, report.Sources)
			require.Len(t, report.Sources[0].Lines, 1)
			assert.Equal(t, tt.want, report.Sources[0].Lines[0].Text)
		})
	}
}
