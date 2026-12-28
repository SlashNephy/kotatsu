package cli_test

import (
	"bytes"
	"encoding/base32"
	"log/slog"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/cli"
	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/lib/password"
	"github.com/SlashNephy/kotatsu/internal/lib/totp"
	"github.com/SlashNephy/kotatsu/internal/testutil/clocktest"
	"github.com/SlashNephy/kotatsu/internal/testutil/databasetest"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
)

const adminUsername = "kotatsu"

// userCommand は、ローカルのアカウントを管理するサブコマンドの名前。
const userCommand = "user"

// TestUserSetPassword は、kotatsu user set-password が、標準入力のパスワードを規定に照らして設定することを確認する。
func TestUserSetPassword(t *testing.T) {
	t.Parallel()

	dbConfig := databasetest.New(t)
	env := testEnv()
	env["KOTATSU_DATABASE_URL"] = dbConfig.URL.Value()
	opts := cli.DefaultOptions(slog.New(slog.DiscardHandler))
	// -race では、パスワードの強度の判定が 10 倍以上遅くなる。
	opts.PasswordStrengthTimeout = 10 * time.Minute
	opts.LookupEnv = func(key string) (string, bool) {
		v, ok := env[key]

		return v, ok
	}
	migrateCmd := cli.NewCommand(opts)
	migrateCmd.SetArgs([]string{subcommandMigrate})
	require.NoError(t, migrateCmd.ExecuteContext(t.Context()))

	pool, err := database.Open(t.Context(), dbConfig)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	user, err := auth.NewUsers(clocktest.NewFake(time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))).Create(t.Context(), pool, &auth.NewUser{
		Username: adminUsername, DisplayName: adminUsername, Role: domain.RoleAdmin, PasswordHash: nil,
	})
	require.NoError(t, err)

	tests := []struct {
		name     string
		username string
		stdin    string
		wantOut  string
		wantErr  string
	}{
		{name: "weak password is rejected", username: adminUsername, stdin: "kotatsukotatsu\n", wantErr: "the password was rejected: too_weak"},
		{name: "empty input", username: adminUsername, stdin: "", wantErr: "the password must be given on the standard input: EOF"},
		{name: "empty line", username: adminUsername, stdin: "\n", wantErr: "the password must be given on the standard input"},
		{name: "unknown user", username: "nobody", stdin: "neko-to-mikan-no-fuyu-2026\n", wantErr: "user not found"},
		{name: "strong password is set", username: "KOTATSU", stdin: "neko-to-mikan-no-fuyu-2026\n", wantOut: "set the password of KOTATSU\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var out bytes.Buffer
			cmd := cli.NewCommand(opts)
			cmd.SetArgs([]string{userCommand, "set-password", tt.username})
			cmd.SetIn(strings.NewReader(tt.stdin))
			cmd.SetOut(&out)
			err := cmd.ExecuteContext(t.Context())
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantOut, out.String())

			var encoded string
			require.NoError(t, pool.QueryRow(t.Context(), "SELECT password_hash FROM users WHERE id = $1", user.ID).Scan(&encoded))
			verification, err := password.Verify(strings.TrimSpace(tt.stdin), encoded)
			require.NoError(t, err)
			assert.True(t, verification.OK)
		})
	}
}

// TestAdminSetupToken は、kotatsu admin setup-token が、管理者がいない間だけトークンを発行することを確認する。
func TestAdminSetupToken(t *testing.T) {
	t.Parallel()

	dbConfig := databasetest.New(t)
	env := testEnv()
	env["KOTATSU_DATABASE_URL"] = dbConfig.URL.Value()
	opts := cli.DefaultOptions(slog.New(slog.DiscardHandler))
	opts.LookupEnv = func(key string) (string, bool) {
		v, ok := env[key]

		return v, ok
	}
	migrateCmd := cli.NewCommand(opts)
	migrateCmd.SetArgs([]string{subcommandMigrate})
	require.NoError(t, migrateCmd.ExecuteContext(t.Context()))
	pool, err := database.Open(t.Context(), dbConfig)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	issue := func() (string, error) {
		var out bytes.Buffer
		cmd := cli.NewCommand(opts)
		cmd.SetArgs([]string{"admin", "setup-token"})
		cmd.SetOut(&out)
		err := cmd.ExecuteContext(t.Context())

		return out.String(), err
	}
	token, err := issue()
	require.NoError(t, err)
	assert.Regexp(t, `^[A-Za-z0-9_-]{43}\n$`, token)

	// all の起動時にも、管理者がいなければ、トークンをログに出す。
	var logs bytes.Buffer
	require.NoError(t, opts.LogSetupToken(t.Context(), slog.New(slog.NewJSONHandler(&logs, nil)), opts.Clock, pool))
	assert.Regexp(t, `"setup_token":"[A-Za-z0-9_-]{43}"`, logs.String())

	_, err = auth.NewUsers(clocktest.NewFake(time.Now())).Create(t.Context(), pool, &auth.NewUser{
		Username: adminUsername, DisplayName: adminUsername, Role: domain.RoleAdmin, PasswordHash: nil,
	})
	require.NoError(t, err)
	_, err = issue()
	require.ErrorContains(t, err, "an administrator already exists")
	logs.Reset()
	require.NoError(t, opts.LogSetupToken(t.Context(), slog.New(slog.NewJSONHandler(&logs, nil)), opts.Clock, pool))
	assert.Empty(t, logs.String())
}

// TestUserLinkOIDC は、kotatsu user link-oidc が、設定の IdP のユーザーとローカルのアカウントを紐付けることを確認する。
func TestUserLinkOIDC(t *testing.T) {
	t.Parallel()

	const issuer = "https://idp.example.com"
	dbConfig := databasetest.New(t)
	env := testEnv()
	env["KOTATSU_DATABASE_URL"] = dbConfig.URL.Value()
	opts := cli.DefaultOptions(slog.New(slog.DiscardHandler))
	opts.LookupEnv = func(key string) (string, bool) {
		v, ok := env[key]

		return v, ok
	}
	migrateCmd := cli.NewCommand(opts)
	migrateCmd.SetArgs([]string{subcommandMigrate})
	require.NoError(t, migrateCmd.ExecuteContext(t.Context()))
	pool, err := database.Open(t.Context(), dbConfig)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	_, err = auth.NewUsers(clocktest.NewFake(time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))).Create(t.Context(), pool, &auth.NewUser{
		Username: adminUsername, DisplayName: adminUsername, Role: domain.RoleAdmin, PasswordHash: nil,
	})
	require.NoError(t, err)

	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		cmd := cli.NewCommand(opts)
		cmd.SetArgs(append([]string{userCommand, "link-oidc"}, args...))
		cmd.SetOut(&out)
		err := cmd.ExecuteContext(t.Context())

		return out.String(), err
	}

	// IdP を設定していなければ、紐付けられない。
	_, err = run(adminUsername, "sub-1")
	require.ErrorIs(t, err, auth.ErrOIDCDisabled)

	env["KOTATSU_AUTH_OIDC_ISSUER"] = issuer
	env["KOTATSU_AUTH_OIDC_CLIENT_ID"] = "kotatsu"
	out, err := run(adminUsername, "sub-1")
	require.NoError(t, err)
	assert.Equal(t, "linked kotatsu to sub-1 at "+issuer+"\n", out)
	var linked int
	require.NoError(t, pool.QueryRow(t.Context(), "SELECT count(*) FROM user_oidc_identities WHERE issuer = $1 AND subject = 'sub-1'", issuer).Scan(&linked))
	assert.Equal(t, 1, linked)

	_, err = run(adminUsername, "sub-1")
	require.ErrorIs(t, err, auth.ErrOIDCIdentityLinked)
}

// TestUserResetTOTP は、アプリの秘密キーを変えて TOTP を確認できなくなったユーザーの TOTP とリカバリーコードを、
// kotatsu user reset-totp で消し、登録し直せるようにすることを確認する。ほかのユーザーの TOTP は消さない。
func TestUserResetTOTP(t *testing.T) {
	t.Parallel()

	dbConfig := databasetest.NewMigrated(t)
	env := testEnv()
	env["KOTATSU_DATABASE_URL"] = dbConfig.URL.Value()
	opts := cli.DefaultOptions(slog.New(slog.DiscardHandler))
	opts.LookupEnv = func(key string) (string, bool) {
		v, ok := env[key]

		return v, ok
	}
	pool, err := database.Open(t.Context(), dbConfig)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	clk := clocktest.NewFake(time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))
	// コマンドに渡す秘密キー (testEnv) とは別の秘密キーで登録しておく。
	before, err := auth.NewSecondFactors(clk, audit.NewRecorder(clk), "the-application-key-before-the-change-0123456789")
	require.NoError(t, err)
	enroll := func(username string) uuid.UUID {
		user, err := auth.NewUsers(clk).Create(t.Context(), pool, &auth.NewUser{
			Username: username, DisplayName: username, Role: domain.RoleAdmin, PasswordHash: nil,
		})
		require.NoError(t, err)
		enrollment, err := before.BeginTOTP(t.Context(), pool, user.ID, username)
		require.NoError(t, err)
		secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(enrollment.Secret)
		require.NoError(t, err)
		code, err := totp.Code(secret, totp.Step(clk.Now()), totp.Digits)
		require.NoError(t, err)
		_, err = before.ConfirmTOTP(t.Context(), pool, audit.User(user.ID), user.ID, code)
		require.NoError(t, err)

		return user.ID
	}
	userID, otherID := enroll(adminUsername), enroll("yuzu")
	count := func(table string, userID uuid.UUID) int {
		var n int
		require.NoError(t, pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table+" WHERE user_id = $1", userID).Scan(&n))

		return n
	}
	run := func(username string) (string, error) {
		var out bytes.Buffer
		cmd := cli.NewCommand(opts)
		cmd.SetArgs([]string{userCommand, "reset-totp", username})
		cmd.SetOut(&out)
		err := cmd.ExecuteContext(t.Context())

		return out.String(), err
	}

	_, err = run("nobody")
	require.ErrorIs(t, err, auth.ErrUserNotFound)

	out, err := run("KOTATSU")
	require.NoError(t, err)
	assert.Equal(t, "deleted the TOTP and the recovery codes of KOTATSU\n", out)
	assert.Zero(t, count("user_totps", userID))
	assert.Zero(t, count("user_recovery_codes", userID))
	assert.Equal(t, 1, count("user_totps", otherID))
	assert.Positive(t, count("user_recovery_codes", otherID))
	var recorded int
	require.NoError(t, pool.QueryRow(t.Context(),
		"SELECT count(*) FROM audit_events WHERE action = 'user.totp_disabled' AND target_id = $1", userID.String()).Scan(&recorded))
	assert.Equal(t, 1, recorded)

	_, err = run(adminUsername)
	require.ErrorIs(t, err, auth.ErrNoTOTP)
}
