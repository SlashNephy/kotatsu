package cli_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/cli"
	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
)

const (
	subcommandMigrate = "migrate"
	roleNekonote      = "nekonote"
	roleTenban        = "tenban"
	roleKyusu         = "kyusu"
)

type pingArgs struct{}

func (pingArgs) Kind() string { return "test_ping" }

type pingWorker struct {
	river.WorkerDefaults[pingArgs]

	done chan struct{}
}

var _ river.Worker[pingArgs] = new(pingWorker)

func (w *pingWorker) Work(context.Context, *river.Job[pingArgs]) error {
	close(w.done)

	return nil
}

// TestNekonoteWorksJobs は、kotatsu nekonote が本物の DB で River のジョブを実行し、止まることを確認する。
func TestNekonoteWorksJobs(t *testing.T) {
	t.Parallel()

	dbConfig := databasetest.New(t)
	env := testEnv()
	env["KOTATSU_DATABASE_URL"] = dbConfig.URL.Value()

	worker := &pingWorker{done: make(chan struct{})}
	opts := cli.DefaultOptions(slog.New(slog.DiscardHandler))
	opts.LookupEnv = func(key string) (string, bool) {
		v, ok := env[key]

		return v, ok
	}
	opts.JobWorkers = func(*cli.Deps, *slog.Logger) (*river.Workers, []*river.PeriodicJob, error) {
		workers := river.NewWorkers()
		river.AddWorker(workers, worker)

		return workers, []*river.PeriodicJob{}, nil
	}
	// neko のリースや登録簿は、このテストの対象ではない。
	opts.Roles = filterRoles(opts.Roles, roleNekonote)

	migrateCmd := cli.NewCommand(opts)
	migrateCmd.SetArgs([]string{subcommandMigrate})
	require.NoError(t, migrateCmd.ExecuteContext(t.Context()))

	ctx, cancel := context.WithCancel(t.Context())
	cmd := cli.NewCommand(opts)
	cmd.SetArgs([]string{roleNekonote})
	done := make(chan error, 1)
	go func() {
		done <- cmd.ExecuteContext(ctx)
	}()

	pool, err := database.Open(t.Context(), dbConfig)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	inserter, err := jobs.NewClient(pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil})
	require.NoError(t, err)
	require.NoError(t, pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		_, err := inserter.InsertTx(t.Context(), tx, pingArgs{}, nil)

		return err
	}))

	select {
	case <-worker.done:
	case err := <-done:
		t.Fatalf("nekonote stopped before working the job: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("nekonote did not work the job")
	}

	cancel()
	assert.NoError(t, <-done)
}

type stoppingArgs struct{}

func (stoppingArgs) Kind() string { return "test_stopping" }

// stoppingWorker は、release を閉じるまで終わらないジョブを実行する。
type stoppingWorker struct {
	river.WorkerDefaults[stoppingArgs]

	started chan struct{}
	release chan struct{}
}

var _ river.Worker[stoppingArgs] = new(stoppingWorker)

func (w *stoppingWorker) Work(ctx context.Context, _ *river.Job[stoppingArgs]) error {
	close(w.started)
	select {
	case <-w.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// TestNekonoteWaitsForRunningJobs は、止めるときに、実行中のジョブを取りやめずに、終わるのを待つことを確認する (設計書 11.4)。
// 取りやめると、やり直さないジョブ (MaxAttempts が 1) は、終わらないまま破棄される。
func TestNekonoteWaitsForRunningJobs(t *testing.T) {
	t.Parallel()

	dbConfig := databasetest.New(t)
	env := testEnv()
	env["KOTATSU_DATABASE_URL"] = dbConfig.URL.Value()

	worker := &stoppingWorker{started: make(chan struct{}), release: make(chan struct{})}
	opts := cli.DefaultOptions(slog.New(slog.DiscardHandler))
	opts.LookupEnv = func(key string) (string, bool) {
		v, ok := env[key]

		return v, ok
	}
	opts.JobWorkers = func(*cli.Deps, *slog.Logger) (*river.Workers, []*river.PeriodicJob, error) {
		workers := river.NewWorkers()
		river.AddWorker(workers, worker)

		return workers, []*river.PeriodicJob{}, nil
	}
	opts.Roles = filterRoles(opts.Roles, roleNekonote)

	migrateCmd := cli.NewCommand(opts)
	migrateCmd.SetArgs([]string{subcommandMigrate})
	require.NoError(t, migrateCmd.ExecuteContext(t.Context()))

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := cli.NewCommand(opts)
	cmd.SetArgs([]string{roleNekonote})
	done := make(chan error, 1)
	go func() {
		done <- cmd.ExecuteContext(ctx)
	}()

	pool, err := database.Open(t.Context(), dbConfig)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	inserter, err := jobs.NewClient(pool, slog.New(slog.DiscardHandler), &jobs.Options{PollOnly: false, Workers: nil})
	require.NoError(t, err)
	require.NoError(t, pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		_, err := inserter.InsertTx(t.Context(), tx, stoppingArgs{}, &river.InsertOpts{MaxAttempts: 1})

		return err
	}))
	select {
	case <-worker.started:
	case err := <-done:
		t.Fatalf("nekonote stopped before working the job: %v", err)
	case <-time.After(30 * time.Second):
		t.Fatal("nekonote did not work the job")
	}

	cancel()
	select {
	case err := <-done:
		t.Errorf("nekonote stopped without waiting for the running job: %v", err)
	case <-time.After(500 * time.Millisecond):
		close(worker.release)
		require.NoError(t, <-done)
	}
	var state string
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT state FROM river_job WHERE kind = $1", stoppingArgs{}.Kind()).Scan(&state))
	assert.Equal(t, "completed", state)
}

// TestNekonotePrunesAuditEvents は、既定の nekonote が、保持期間を過ぎた監査ログを起動時に消すことを確認する。
func TestNekonotePrunesAuditEvents(t *testing.T) {
	t.Parallel()

	dbConfig := databasetest.New(t)
	env := testEnv()
	env["KOTATSU_DATABASE_URL"] = dbConfig.URL.Value()

	opts := cli.DefaultOptions(slog.New(slog.DiscardHandler))
	opts.LookupEnv = func(key string) (string, bool) {
		v, ok := env[key]

		return v, ok
	}
	opts.Roles = filterRoles(opts.Roles, roleNekonote)

	migrateCmd := cli.NewCommand(opts)
	migrateCmd.SetArgs([]string{subcommandMigrate})
	require.NoError(t, migrateCmd.ExecuteContext(t.Context()))

	pool, err := database.Open(t.Context(), dbConfig)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	// 保持期間は、管理者が画面で変える (#1869)。画面で変えると監査ログが 1 件増えるので、数を変えないよう DB に直接書く。
	_, err = pool.Exec(t.Context(), `INSERT INTO system_settings (id, recording_defaults, archive_retention_days, audit_retention_days, updated_at)
		VALUES (1, '{}', 90, 30, now())`)
	require.NoError(t, err)
	for _, at := range []time.Time{time.Now().AddDate(0, 0, -31), time.Now().AddDate(0, 0, -29)} {
		require.NoError(t, audit.NewRecorder(clocktest.NewFake(at)).Record(t.Context(), pool, &audit.Event{
			Actor:      audit.System("neko"),
			Action:     "test",
			TargetType: "test",
		}))
	}

	ctx, cancel := context.WithCancel(t.Context())
	cmd := cli.NewCommand(opts)
	cmd.SetArgs([]string{roleNekonote})
	done := make(chan error, 1)
	go func() {
		done <- cmd.ExecuteContext(ctx)
	}()

	// 設定した保持期間 (30 日) を過ぎた 1 件だけが消える。
	// nekonote が先に止まったら、待ち続けずに、止まった理由で失敗させる。
	deadline := time.After(30 * time.Second)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for pruned := false; !pruned; {
		select {
		case err := <-done:
			t.Fatalf("nekonote stopped before pruning: %v", err)
		case <-deadline:
			var count int
			require.NoError(t, pool.QueryRow(t.Context(), "SELECT count(*) FROM audit_events").Scan(&count))
			t.Fatalf("nekonote did not prune the audit events in time: %d events remain", count)
		case <-ticker.C:
			var count int
			err := pool.QueryRow(t.Context(), "SELECT count(*) FROM audit_events").Scan(&count)
			pruned = err == nil && count == 1
		}
	}

	cancel()
	assert.NoError(t, <-done)
}

// TestNekonoteDispatchesNotifications は、既定の nekonote が、記録された通知するイベントを、ユーザーの画面内の通知に配信することを確認する (設計書 6.2)。
func TestNekonoteDispatchesNotifications(t *testing.T) {
	t.Parallel()

	dbConfig := databasetest.New(t)
	env := testEnv()
	env["KOTATSU_DATABASE_URL"] = dbConfig.URL.Value()

	opts := cli.DefaultOptions(slog.New(slog.DiscardHandler))
	opts.LookupEnv = func(key string) (string, bool) {
		v, ok := env[key]

		return v, ok
	}
	opts.Roles = filterRoles(opts.Roles, roleNekonote)

	migrateCmd := cli.NewCommand(opts)
	migrateCmd.SetArgs([]string{subcommandMigrate})
	require.NoError(t, migrateCmd.ExecuteContext(t.Context()))

	pool, err := database.Open(t.Context(), dbConfig)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	clk := new(clock.Real)
	user, err := auth.NewUsers(clk).Create(t.Context(), pool, &auth.NewUser{
		Username: "notified", DisplayName: "Notified", Role: domain.RoleViewer, PasswordHash: nil,
	})
	require.NoError(t, err)
	require.NoError(t, notification.Emit(t.Context(), pool, clk, domain.NotificationKindStorageLow, map[string]any{"pool": "default"}))

	ctx, cancel := context.WithCancel(t.Context())
	cmd := cli.NewCommand(opts)
	cmd.SetArgs([]string{roleNekonote})
	done := make(chan error, 1)
	go func() {
		done <- cmd.ExecuteContext(ctx)
	}()

	// 配信の定期ジョブは起動時にも走るので、イベントがユーザーの通知になるのを待つ。
	deadline := time.After(30 * time.Second)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for delivered := false; !delivered; {
		select {
		case err := <-done:
			t.Fatalf("nekonote stopped before dispatching: %v", err)
		case <-deadline:
			t.Fatal("nekonote did not dispatch the notification event in time")
		case <-ticker.C:
			var count int
			err := pool.QueryRow(t.Context(), "SELECT count(*) FROM notifications WHERE user_id = $1", user.ID).Scan(&count)
			delivered = err == nil && count == 1
		}
	}

	cancel()
	assert.NoError(t, <-done)
}

func filterRoles(roles []*cli.Role, names ...string) []*cli.Role {
	keep := map[string]bool{}
	for _, name := range names {
		keep[name] = true
	}
	filtered := make([]*cli.Role, 0, len(names))
	for _, role := range roles {
		if keep[role.Name] {
			filtered = append(filtered, role)
		}
	}

	return filtered
}
