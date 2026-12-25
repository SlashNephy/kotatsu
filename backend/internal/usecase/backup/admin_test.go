package backup_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/backup"
)

// recorderFunc は、監査ログを残す代わりに呼ぶ関数。
type recorderFunc func() error

var _ audit.Recorder = new(recorderFunc)

func (f recorderFunc) Record(context.Context, sqlc.DBTX, *audit.Event) error { return f() }

// TestUpdateSettingsConcurrently は、2 人が違う項目を同時に変えても、どちらの変更も残ることを確認する。
// 公開鍵の変更が消えると、登録したつもりでも、定期のバックアップが作られない。
func TestUpdateSettingsConcurrently(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// existing は、設定を既に保存してあるかどうか。
		existing bool
	}{
		{name: "the settings are saved for the first time", existing: false},
		{name: "the settings already exist", existing: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			pool := newDB(t)
			now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			if tt.existing {
				require.NoError(t, backup.SaveSettings(t.Context(), pool, now, &backup.Settings{
					Recipients: []string{}, IntervalHours: backup.DefaultIntervalHours, Generations: backup.DefaultGenerations, UpdatedAt: nil,
				}))
			}
			key := newIdentity(t).Recipient().String()

			// 先の変更は、書いた後、確定する前に待たせる。
			written, commit := make(chan struct{}), make(chan struct{})
			first, second := make(chan error, 1), make(chan error, 1)
			go func() {
				first <- backup.UpdateSettings(t.Context(), pool, recorderFunc(func() error {
					close(written)
					<-commit

					return nil
				}), nil, now, &backup.SettingsUpdate{Recipients: []string{key}, IntervalHours: nil, Generations: nil})
			}()
			select {
			case <-written:
			case err := <-first:
				require.FailNow(t, "the first update returned before it was recorded", "error: %v", err)
			}
			go func() {
				second <- backup.UpdateSettings(t.Context(), pool, recorderFunc(func() error { return nil }), nil, now,
					&backup.SettingsUpdate{Recipients: nil, IntervalHours: nil, Generations: new(30)})
			}()
			// 後の変更は、先の変更が確定するのを待つ。
			assert.Eventually(t, func() bool {
				waiting := 0
				err := pool.QueryRow(t.Context(),
					"SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&waiting)

				return err == nil && waiting == 1
			}, 10*time.Second, 10*time.Millisecond)
			close(commit)
			require.NoError(t, <-first)
			require.NoError(t, <-second)

			got, err := backup.LoadSettings(t.Context(), pool)
			require.NoError(t, err)
			assert.Equal(t, []string{key}, got.Recipients)
			assert.Equal(t, 30, got.Generations)
			assert.Equal(t, backup.DefaultIntervalHours, got.IntervalHours)
		})
	}
}
