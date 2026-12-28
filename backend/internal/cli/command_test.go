package cli_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/cli"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/config"
)

func TestHelpListsRolesWithAlias(t *testing.T) {
	t.Parallel()

	var out bytes.Buffer
	cmd := cli.NewCommand(testOptions(slog.New(slog.DiscardHandler), cli.DefaultRoles(), validEnv))
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--help"})
	require.NoError(t, cmd.Execute())

	tests := []string{
		"tenban (server)",
		"neko (scheduler)",
		"mikan (recorder)",
		"nekonote (worker)",
		"kyusu (transcoder)",
		"nabe (hub)",
		"all ",
	}
	for _, want := range tests {
		t.Run(want, func(t *testing.T) {
			t.Parallel()

			assert.Contains(t, out.String(), "\n  "+want)
		})
	}
}

func TestSubcommandAcceptsCodenameAndAlias(t *testing.T) {
	t.Parallel()

	tests := []struct {
		codename string
		alias    string
	}{
		{codename: "tenban", alias: "server"},
		{codename: "neko", alias: "scheduler"},
		{codename: mikanCommand, alias: "recorder"},
		{codename: roleNekonote, alias: "worker"},
		{codename: roleKyusu, alias: "transcoder"},
	}
	for _, tt := range tests {
		for _, arg := range []string{tt.codename, tt.alias} {
			t.Run(arg, func(t *testing.T) {
				t.Parallel()

				assert.Equal(t, []string{tt.codename}, startedRoles(t, arg))
			})
		}
	}
}

func TestAllStartsEveryRole(t *testing.T) {
	t.Parallel()

	roles := cli.DefaultRoles()
	want := make([]string, 0, len(roles))
	for _, role := range roles {
		want = append(want, role.Name)
	}

	assert.ElementsMatch(t, want, startedRoles(t, allCommand))
}

// startedRoles は arg をサブコマンドとして実行し、起動したロールのコードネームを返す。
func startedRoles(t *testing.T, arg string) []string {
	t.Helper()

	var (
		mu      sync.Mutex
		started = []string{}
	)
	roles := cli.DefaultRoles()
	for _, role := range roles {
		role.Run = func(context.Context, *slog.Logger, *cli.Deps) error {
			mu.Lock()
			defer mu.Unlock()
			started = append(started, role.Name)

			return nil
		}
	}

	cmd := cli.NewCommand(testOptions(slog.New(slog.DiscardHandler), roles, validEnv))
	cmd.SetArgs([]string{arg})
	require.NoError(t, cmd.ExecuteContext(t.Context()))

	return started
}

func TestRoleFailureStopsOtherRoles(t *testing.T) {
	t.Parallel()

	errBoom := errors.New("boom")
	roles := cli.DefaultRoles()
	// failed は、ロールが失敗した時点で閉じる。起動にかかる時間は、CI の負荷で大きく変わるので、
	// ほかのロールが止まるまでの時間は、失敗した時点から計測する。
	failed := make(chan struct{})
	for _, role := range roles[1:] {
		role.Run = func(ctx context.Context, _ *slog.Logger, _ *cli.Deps) error {
			<-ctx.Done()

			return nil
		}
	}
	roles[0].Run = func(context.Context, *slog.Logger, *cli.Deps) error {
		close(failed)

		return errBoom
	}

	cmd := cli.NewCommand(testOptions(slog.New(slog.DiscardHandler), roles, validEnv))
	cmd.SetArgs([]string{allCommand})

	done := make(chan error, 1)
	go func() {
		done <- cmd.ExecuteContext(t.Context())
	}()

	// done は、failed を閉じた直後に届くこともあるので、ここでは待たない。
	select {
	case <-failed:
	case <-time.After(time.Minute):
		t.Fatal("the roles did not start")
	}
	select {
	case err := <-done:
		require.ErrorIs(t, err, errBoom)
	case <-time.After(5 * time.Second):
		t.Fatal("other roles did not stop after a role failed")
	}
}

func TestRoleLogsDisplayNameUntilCanceled(t *testing.T) {
	t.Parallel()

	var (
		mu  sync.Mutex
		buf bytes.Buffer
	)
	logger := slog.New(slog.NewJSONHandler(&lockedWriter{mu: &mu, w: &buf}, nil))

	ctx, cancel := context.WithCancel(t.Context())
	cmd := cli.NewCommand(testOptions(logger, cli.DefaultRoles(), validEnv))
	// DB を使わないロールで確認する。
	cmd.SetArgs([]string{"recorder"})

	done := make(chan error, 1)
	go func() {
		done <- cmd.ExecuteContext(ctx)
	}()

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()

		return strings.Contains(buf.String(), `"msg":"role started"`)
	}, 5*time.Second, 10*time.Millisecond)

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("role did not stop after the context was canceled")
	}

	mu.Lock()
	defer mu.Unlock()
	assert.Contains(t, buf.String(), `"role":"mikan (recorder)"`)
	assert.Contains(t, buf.String(), `"msg":"role stopped"`)
	assert.Contains(t, buf.String(), `"msg":"config loaded"`)
	assert.NotContains(t, buf.String(), "hunter2")
}

// TestRegistryLogsDisplayNames は、登録簿に載せる処理のログに、役割名を併記したロールの名前を残すことを確認する (設計書 0.4)。
func TestRegistryLogsDisplayNames(t *testing.T) {
	t.Parallel()

	errRegistry := errors.New("the registry failed")
	var (
		mu  sync.Mutex
		buf bytes.Buffer
	)
	opts := testOptions(slog.New(slog.NewJSONHandler(&lockedWriter{mu: &mu, w: &buf}, nil)), cli.DefaultRoles(), validEnv)
	opts.RunRegistry = func(ctx context.Context, logger *slog.Logger, _ *cli.Deps, roles []string, _ string) error {
		assert.Equal(t, []string{mikanCommand}, roles)
		logger.InfoContext(ctx, "registered")

		return errRegistry
	}
	cmd := cli.NewCommand(opts)
	// DB を使わないロールで確認する。
	cmd.SetArgs([]string{mikanCommand})

	require.ErrorIs(t, cmd.ExecuteContext(t.Context()), errRegistry)
	mu.Lock()
	defer mu.Unlock()
	assert.Contains(t, buf.String(), `"roles":["mikan (recorder)"]`)
}

func TestUnknownSubcommandFails(t *testing.T) {
	t.Parallel()

	cmd := cli.NewCommand(testOptions(slog.New(slog.DiscardHandler), cli.DefaultRoles(), validEnv))
	cmd.SetOut(io.Discard)
	cmd.SetArgs([]string{"kago"})
	require.Error(t, cmd.Execute())
}

func TestRoleDoesNotStartWithInvalidConfig(t *testing.T) {
	t.Parallel()

	var started atomic.Bool
	roles := cli.DefaultRoles()
	for _, role := range roles {
		role.Run = func(context.Context, *slog.Logger, *cli.Deps) error {
			started.Store(true)

			return nil
		}
	}

	cmd := cli.NewCommand(testOptions(slog.New(slog.DiscardHandler), roles, func(string) (string, bool) { return "", false }))
	cmd.SetArgs([]string{allCommand})
	require.ErrorContains(t, cmd.ExecuteContext(t.Context()), "database.url (KOTATSU_DATABASE_URL): is required")
	assert.False(t, started.Load())
}

// TestRolesRequireSecretKey は、アプリの秘密キーがなければ、tenban、nekonote、kyusu と、EDCB を使う nabe を起動しないことを確認する (設計書 8.4)。
func TestRolesRequireSecretKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		role string
		// env は、テストの環境変数に足すもの。
		env map[string]string
	}{
		{name: "TOTP の秘密キーを暗号化する tenban", role: roleTenban, env: nil},
		{name: "Webhook の署名用の秘密キーを復号する nekonote", role: roleNekonote, env: nil},
		{name: "tenban からのリクエストを確かめる kyusu", role: roleKyusu, env: nil},
		{name: "ほかのロールからのリクエストを確かめる nabe", role: "nabe", env: map[string]string{
			"KOTATSU_TUNER_KIND": "edcb", "KOTATSU_TUNER_URL": "", "KOTATSU_TUNER_EDCB_ADDRESS": "127.0.0.1:4510",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var started atomic.Bool
			roles := cli.DefaultRoles()
			for _, role := range roles {
				role.Run = func(context.Context, *slog.Logger, *cli.Deps) error {
					started.Store(true)

					return nil
				}
			}
			env := testEnv()
			delete(env, "KOTATSU_AUTH_SECRET_KEY")
			maps.Copy(env, tt.env)

			cmd := cli.NewCommand(testOptions(slog.New(slog.DiscardHandler), roles, func(key string) (string, bool) {
				v, ok := env[key]

				return v, ok
			}))
			cmd.SetArgs([]string{tt.role})
			require.ErrorContains(t, cmd.ExecuteContext(t.Context()), "auth.secret_key (KOTATSU_AUTH_SECRET_KEY) is required to run tenban, nekonote, kyusu, and nabe with EDCB")
			assert.False(t, started.Load())
		})
	}
}

func TestConfigFlagAndEnv(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	flagPath := filepath.Join(dir, "flag.yaml")
	require.NoError(t, os.WriteFile(flagPath, []byte("server:\n  listen: "+anyLocalPort+"\n"), 0o600))
	envPath := filepath.Join(dir, "env.yaml")
	require.NoError(t, os.WriteFile(envPath, []byte("server:\n  listen: localhost:0\n"), 0o600))

	tests := []struct {
		name string
		args []string
		env  map[string]string
		want string
	}{
		{name: "flag", args: []string{"--config", flagPath}, want: anyLocalPort},
		{name: "env", env: map[string]string{"KOTATSU_CONFIG": envPath}, want: "localhost:0"},
		{name: "flag wins over env", args: []string{"--config", flagPath}, env: map[string]string{"KOTATSU_CONFIG": envPath}, want: anyLocalPort},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got string
			roles := cli.DefaultRoles()
			roles[0].Run = func(_ context.Context, _ *slog.Logger, deps *cli.Deps) error {
				got = deps.Config.Server.Listen

				return nil
			}

			// server.listen は設定ファイルから与えるので、環境変数からは外す。
			env := testEnv()
			delete(env, "KOTATSU_SERVER_LISTEN")
			maps.Copy(env, tt.env)
			cmd := cli.NewCommand(testOptions(slog.New(slog.DiscardHandler), roles, func(key string) (string, bool) {
				v, ok := env[key]

				return v, ok
			}))
			cmd.SetArgs(append(slices.Clone(tt.args), roles[0].Name))
			require.NoError(t, cmd.ExecuteContext(t.Context()))
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRoleDoesNotStartWhenSchemaIsIncompatible(t *testing.T) {
	t.Parallel()

	var started atomic.Bool
	roles := cli.DefaultRoles()
	for _, role := range roles {
		role.Run = func(context.Context, *slog.Logger, *cli.Deps) error {
			started.Store(true)

			return nil
		}
	}

	errIncompatible := errors.New("incompatible schema")
	opts := testOptions(slog.New(slog.DiscardHandler), roles, validEnv)
	opts.CheckSchema = func(context.Context, *pgxpool.Pool) error {
		return errIncompatible
	}

	cmd := cli.NewCommand(opts)
	cmd.SetArgs([]string{roles[0].Name})
	err := cmd.ExecuteContext(t.Context())
	require.ErrorIs(t, err, errIncompatible)
	require.ErrorContains(t, err, "refusing to start")
	assert.False(t, started.Load())
}

func TestMigrateRunsMigrationWithoutStartingRoles(t *testing.T) {
	t.Parallel()

	var started, migrated, checked atomic.Bool
	roles := cli.DefaultRoles()
	for _, role := range roles {
		role.Run = func(context.Context, *slog.Logger, *cli.Deps) error {
			started.Store(true)

			return nil
		}
	}

	opts := testOptions(slog.New(slog.DiscardHandler), roles, validEnv)
	opts.Migrate = func(context.Context, *slog.Logger, clock.Clock, *pgxpool.Pool) error {
		migrated.Store(true)

		return nil
	}
	// migrate はスキーマが古い DB に対して実行するものなので、スキーマを確認してはならない。
	opts.CheckSchema = func(context.Context, *pgxpool.Pool) error {
		checked.Store(true)

		return errors.New("must not be called")
	}

	cmd := cli.NewCommand(opts)
	cmd.SetArgs([]string{subcommandMigrate})
	require.NoError(t, cmd.ExecuteContext(t.Context()))
	assert.True(t, migrated.Load())
	assert.False(t, checked.Load())
	assert.False(t, started.Load())
}

// TestTenbanRegistersPersistedQueriesBeforeStarting は、tenban が、画面のクエリの対応表を登録してから起動し、
// 登録できなければ起動しないことを確認する (#2830)。対応表を使わないロールは、登録しない。
func TestTenbanRegistersPersistedQueriesBeforeStarting(t *testing.T) {
	t.Parallel()

	errRegister := errors.New("failed to register")
	errStarted := errors.New("started")
	tests := []struct {
		name           string
		command        string
		registerErr    error
		wantRegistered bool
		wantErr        error
	}{
		{name: "tenban は、登録してから起動する", command: roleTenban, registerErr: nil, wantRegistered: true, wantErr: errStarted},
		{name: "tenban は、登録できなければ起動しない", command: roleTenban, registerErr: errRegister, wantRegistered: true, wantErr: errRegister},
		{name: "ほかのロールは、登録しない", command: mikanCommand, registerErr: errRegister, wantRegistered: false, wantErr: errStarted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var registered atomic.Bool
			roles := cli.DefaultRoles()
			for _, role := range roles {
				role.Run = func(context.Context, *slog.Logger, *cli.Deps) error { return errStarted }
			}
			opts := testOptions(slog.New(slog.DiscardHandler), roles, validEnv)
			opts.RegisterPersistedQueries = func(_ context.Context, _ *cli.Deps, queries map[string]string) (time.Time, error) {
				registered.Store(len(queries) > 0)

				return time.Now(), tt.registerErr
			}
			cmd := cli.NewCommand(opts)
			cmd.SetArgs([]string{tt.command})
			require.ErrorIs(t, cmd.ExecuteContext(t.Context()), tt.wantErr)
			assert.Equal(t, tt.wantRegistered, registered.Load())
		})
	}
}

// testOptions は、DB に接続しない Options を返す。
func testOptions(logger *slog.Logger, roles []*cli.Role, lookupEnv config.LookupEnv) *cli.Options {
	return &cli.Options{
		Logger:    logger,
		Roles:     roles,
		LookupEnv: lookupEnv,
		Clock:     new(clock.Real),
		OpenDatabase: func(context.Context, *config.Database) (*pgxpool.Pool, error) {
			return nil, nil
		},
		CheckSchema: func(context.Context, *pgxpool.Pool) error { return nil },
		Migrate:     func(context.Context, *slog.Logger, clock.Clock, *pgxpool.Pool) error { return nil },
		RunRegistry: func(ctx context.Context, _ *slog.Logger, _ *cli.Deps, _ []string, _ string) error {
			<-ctx.Done()

			return nil
		},
		JobWorkers: func(*cli.Deps, *slog.Logger) (*river.Workers, []*river.PeriodicJob, error) {
			return nil, []*river.PeriodicJob{}, nil
		},
		WatchChanges: func(context.Context, *slog.Logger, *cli.Deps) (cli.ChangeFeed, error) {
			return idleChanges{}, nil
		},
		RegisterPersistedQueries: func(context.Context, *cli.Deps, map[string]string) (time.Time, error) {
			return time.Now(), nil
		},
		LogSetupToken: func(context.Context, *slog.Logger, clock.Clock, *pgxpool.Pool) error {
			return nil
		},
		PasswordStrengthTimeout: 0,
	}
}

// idleChanges は、変更を通知しない ChangeFeed。DB に接続しないテストで使う。
type idleChanges struct{}

var _ cli.ChangeFeed = new(idleChanges)

func (idleChanges) Subscribe() (<-chan struct{}, func()) { return make(chan struct{}), func() {} }

func (idleChanges) Version(string) int64 { return 0 }

func (idleChanges) Run(ctx context.Context) error {
	<-ctx.Done()

	return nil
}

// validEnv は、起動に必要な設定を与える。HTTP サーバーはテストどうしで衝突しないよう空いているポートで待ち受ける。
func validEnv(key string) (string, bool) {
	v, ok := testEnv()[key]

	return v, ok
}

func testEnv() map[string]string {
	databaseURL := url.URL{Scheme: "postgres", User: url.UserPassword("user", "hunter2"), Host: "db", Path: "/kotatsu"}

	return map[string]string{
		"KOTATSU_DATABASE_URL":    databaseURL.String(),
		"KOTATSU_SERVER_LISTEN":   anyLocalPort,
		"KOTATSU_METRICS_LISTEN":  anyLocalPort,
		"KOTATSU_AUTH_SECRET_KEY": testKeyMaterial,
	}
}

// testKeyMaterial は、テストのアプリの秘密キー。tenban と nekonote は、これがないと起動しない。
const testKeyMaterial = "kotatsu-cli-test-application-key-0123456789"

// anyLocalPort は、テストどうしで衝突しないよう空いているポートで待ち受けるアドレス。
const anyLocalPort = "127.0.0.1:0"

// allCommand は、全ロールを 1 つのプロセスで動かすサブコマンド。
const allCommand = "all"

// mikanCommand は、録画のロール (mikan) だけを動かすサブコマンドの名前。
const mikanCommand = "mikan"

var _ io.Writer = new(lockedWriter)

type lockedWriter struct {
	mu *sync.Mutex
	w  io.Writer
}

func (w *lockedWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.w.Write(p)
}
