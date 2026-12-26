package auth_test

import (
	"context"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/password"
	"github.com/SlashNephy/kotatsu/internal/lib/totp"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
)

// overlapDB は、トランザクションの途中に、ほかの操作を割り込ませる DB。
// 名前が after のクエリの次の文を送る直前に、overlap を別の goroutine で始める。
// overlap が終わるか、ロックを待ち始めたら、止めていた文を送る。
type overlapDB struct {
	*pgxpool.Pool

	t       *testing.T
	after   string
	overlap func() error

	reached bool
	started bool
	// done は、overlap が終わると閉じる。err は閉じた後に読む。
	done chan struct{}
	err  error
}

func newOverlapDB(t *testing.T, pool *pgxpool.Pool, after string, overlap func() error) *overlapDB {
	t.Helper()

	return &overlapDB{Pool: pool, t: t, after: after, overlap: overlap, done: make(chan struct{})}
}

func (db *overlapDB) Begin(ctx context.Context) (pgx.Tx, error) {
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}

	return &overlapTx{Tx: tx, db: db}, nil
}

// step は、sql を送る直前に呼ぶ。
func (db *overlapDB) step(sql string) {
	if db.reached && !db.started {
		db.started = true
		go func() {
			defer close(db.done)
			db.err = db.overlap()
		}()
		require.Eventually(db.t, db.settled, 30*time.Second, 5*time.Millisecond, "the overlapping operation must finish or wait for a lock")
	}
	if strings.Contains(sql, "-- name: "+db.after+" ") {
		db.reached = true
	}
}

// settled は、割り込ませた操作が終わったか、ロックを待っているかを返す。DB はテストごとに別なので、待っているのは割り込ませた操作だけになる。
func (db *overlapDB) settled() bool {
	select {
	case <-db.done:
		return true
	default:
	}
	var waiting bool
	err := db.QueryRow(db.t.Context(), `SELECT EXISTS (
  SELECT 1 FROM pg_stat_activity
  WHERE datname = current_database() AND backend_type = 'client backend' AND wait_event_type = 'Lock'
)`).Scan(&waiting)

	return err == nil && waiting
}

// result は、割り込ませた操作が終わるのを待ち、その結果を返す。
func (db *overlapDB) result() error {
	db.t.Helper()

	require.True(db.t, db.started, "%s must be executed", db.after)
	<-db.done

	return db.err
}

type overlapTx struct {
	pgx.Tx

	db *overlapDB
}

func (tx *overlapTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	tx.db.step(sql)

	return tx.Tx.Exec(ctx, sql, args...)
}

func (tx *overlapTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	tx.db.step(sql)

	return tx.Tx.Query(ctx, sql, args...)
}

func (tx *overlapTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	tx.db.step(sql)

	return tx.Tx.QueryRow(ctx, sql, args...)
}

func (f *loginFixture) userAdmin(t *testing.T) *auth.UserAdmin {
	t.Helper()

	return auth.NewUserAdmin(f.clock, audit.NewRecorder(f.clock), newTestPolicy(t))
}

// TestPasswordLoginOverlapsRevocation は、パスワードの確認の途中で、パスワードを設定するかユーザーを無効にしたら、
// 前のパスワードで確認したログインを続けさせないことを確認する (設計書 9.5)。
func TestPasswordLoginOverlapsRevocation(t *testing.T) {
	t.Parallel()

	const (
		// ユーザーを読んだ後、パスワードを確認している間。
		verifying = "GetUserByUsername"
		// 第二要素の確認を待つログインを保存する直前。
		saving = "DeleteExpiredLoginChallenges"
	)
	tests := []struct {
		name    string
		after   string
		disable bool
		// oldHash なら、ハッシュを古いパラメーターで作っておき、ログインのときに作り直させる。
		oldHash bool
		wantErr error
	}{
		{name: "password set while verifying", after: verifying, wantErr: auth.ErrInvalidCredentials},
		{name: "password set while verifying an old hash", after: verifying, oldHash: true, wantErr: auth.ErrInvalidCredentials},
		{name: "password set while saving", after: saving},
		{name: "password set while saving a rehashed password", after: saving, oldHash: true},
		{name: "user disabled while verifying", after: verifying, disable: true, wantErr: auth.ErrInvalidCredentials},
		{name: "user disabled while saving", after: saving, disable: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newLoginFixture(t)
			admin := f.userAdmin(t)
			if tt.oldHash {
				_, err := f.db.Exec(t.Context(), "UPDATE users SET password_hash = $1 WHERE id = $2", oldHash(loginPhrase), f.user.ID)
				require.NoError(t, err)
			}
			db := newOverlapDB(t, f.db, tt.after, func() error {
				if tt.disable {
					return admin.Disable(t.Context(), f.db, audit.System("cli"), id.New(), f.user.ID)
				}

				return admin.ResetPassword(t.Context(), f.db, audit.System("cli"), f.user.ID, snowPhrase)
			})

			token, _, err := f.logins.Password(t.Context(), db, loginName, loginPhrase, f.client)
			require.NoError(t, db.result())
			// 有効に戻しても、前に始めたログインは続けられない。
			require.NoError(t, admin.Enable(t.Context(), f.db, audit.System("cli"), f.user.ID))
			assert.Zero(t, f.count(t, "SELECT count(*) FROM login_challenges"), "the login must not wait for the second factor")

			if !tt.disable {
				var encoded string
				require.NoError(t, f.db.QueryRow(t.Context(), "SELECT password_hash FROM users WHERE id = $1", f.user.ID).Scan(&encoded))
				verification, err := password.Verify(snowPhrase, encoded)
				require.NoError(t, err)
				assert.True(t, verification.OK, "the new password must stay")
			}

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				// パスワードを間違えたときと同じく、失敗として数え、監査ログに残す。
				assert.Equal(t, 1, f.count(t, "SELECT failures FROM login_throttles WHERE key = $1", "account-ip:192.168.1.10/kotatsu"))
				assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM audit_events WHERE action = 'user.login_failed' AND summary->>'method' = 'password'"))
				assert.Zero(t, f.count(t, "SELECT count(*) FROM audit_events WHERE action = 'user.password_verified'"))
			} else {
				require.NoError(t, err)
				_, err = f.logins.BeginEnrollment(t.Context(), f.db, token)
				require.ErrorIs(t, err, auth.ErrLoginChallengeInvalid)
			}
		})
	}
}

// TestSecondFactorOverlapsPasswordChange は、第二要素の確認か登録の途中でパスワードを設定しても、
// デッドロックせずに両方が終わり、パスワードを設定した後には前のログインが残らないことを確認する。
func TestSecondFactorOverlapsPasswordChange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		enrolled bool
		run      func(t *testing.T, f *loginFixture, db auth.Database, token string, secret []byte) error
	}{
		{name: "complete with TOTP", enrolled: true, run: func(t *testing.T, f *loginFixture, db auth.Database, token string, secret []byte) error {
			t.Helper()
			_, err := f.logins.CompleteWithTOTP(t.Context(), db, token, f.totpCode(t, secret), f.client)

			return err
		}},
		{name: "begin the enrollment", run: func(t *testing.T, f *loginFixture, db auth.Database, token string, _ []byte) error {
			t.Helper()
			_, err := f.logins.BeginEnrollment(t.Context(), db, token)

			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newLoginFixture(t)
			var secret []byte
			if tt.enrolled {
				secret, _ = f.enrollAtLogin(t)
				f.clock.Advance(totp.Period)
			}
			token := f.passwordStep(t)
			admin := f.userAdmin(t)
			db := newOverlapDB(t, f.db, "GetLoginChallengeForUpdate", func() error {
				return admin.ResetPassword(t.Context(), f.db, audit.System("cli"), f.user.ID, snowPhrase)
			})

			err := tt.run(t, f, db, token, secret)
			require.NoError(t, db.result())
			require.NoError(t, err)
			assert.Zero(t, f.count(t, "SELECT count(*) FROM login_challenges"))
			assert.Zero(t, f.count(t, "SELECT count(*) FROM sessions WHERE revoked_at IS NULL"))
		})
	}
}

// TestSecondFactorAttemptsAreSerialized は、同じユーザーの第二要素の確認を、待っているログインが別でも 1 つずつ行い、
// 後の試行が前の試行の失敗を見て待たされることを確認する (設計書 9.5)。
func TestSecondFactorAttemptsAreSerialized(t *testing.T) {
	t.Parallel()

	f := newLoginFixture(t)
	f.enrollAtLogin(t)
	f.clock.Advance(totp.Period)
	// 5 回までは待たせず、6 回目の失敗から待たせる。
	token := f.passwordStep(t)
	for range 5 {
		_, err := f.logins.CompleteWithTOTP(t.Context(), f.db, token, "000000", f.client)
		require.ErrorIs(t, err, auth.ErrInvalidSecondFactor)
	}
	first, second := f.passwordStep(t), f.passwordStep(t)
	// 待ち時間を確認してから、失敗を数えるまでの間。
	db := newOverlapDB(t, f.db, "GetLoginThrottles", func() error {
		_, err := f.logins.CompleteWithTOTP(t.Context(), f.db, second, "000000", f.client)

		return err
	})

	_, err := f.logins.CompleteWithTOTP(t.Context(), db, first, "000000", f.client)
	require.ErrorIs(t, err, auth.ErrInvalidSecondFactor)
	require.ErrorIs(t, db.result(), auth.ErrThrottled)
}

// TestRevocationOverlapsSecondFactor は、パスワードの設定かユーザーの削除が終わるのを待った第二要素の確認が、
// パスワードの確認からやり直させることを確認する。
func TestRevocationOverlapsSecondFactor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		after string
		run   func(ctx context.Context, admin *auth.UserAdmin, db auth.Database, f *loginFixture) error
	}{
		{name: "password set", after: "DeleteUserLoginChallenges", run: func(ctx context.Context, admin *auth.UserAdmin, db auth.Database, f *loginFixture) error {
			return admin.ResetPassword(ctx, db, audit.System("cli"), f.user.ID, snowPhrase)
		}},
		{name: "user deleted", after: "DeleteUser", run: func(ctx context.Context, admin *auth.UserAdmin, db auth.Database, f *loginFixture) error {
			return admin.Delete(ctx, db, audit.System("cli"), id.New(), f.user.ID)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newLoginFixture(t)
			token := f.passwordStep(t)
			db := newOverlapDB(t, f.db, tt.after, func() error {
				_, err := f.logins.CompleteWithTOTP(t.Context(), f.db, token, "000000", f.client)

				return err
			})

			require.NoError(t, tt.run(t.Context(), f.userAdmin(t), db, f))
			require.ErrorIs(t, db.result(), auth.ErrLoginChallengeInvalid)
		})
	}
}

// TestLoginOverlapsDeletion は、ログインの途中でユーザーを消したら、内部のエラーにせずにログインを拒み、失敗を監査ログに残すことを確認する。
func TestLoginOverlapsDeletion(t *testing.T) {
	t.Parallel()

	t.Run("password", func(t *testing.T) {
		t.Parallel()

		f := newLoginFixture(t)
		db := newOverlapDB(t, f.db, "GetUserByUsername", func() error {
			return f.userAdmin(t).Delete(t.Context(), f.db, audit.System("cli"), id.New(), f.user.ID)
		})

		_, _, err := f.logins.Password(t.Context(), db, loginName, loginPhrase, f.client)
		require.NoError(t, db.result())
		require.ErrorIs(t, err, auth.ErrInvalidCredentials)
		assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM audit_events WHERE action = 'user.login_failed' AND summary->>'method' = 'password'"))
	})

	t.Run("passkey", func(t *testing.T) {
		t.Parallel()

		f := newPasskeyFixture(t)
		a := newAuthenticator(t)
		f.register(t, a)
		assertion, err := f.logins.BeginPasskeyLogin(t.Context(), f.db, f.client)
		require.NoError(t, err)
		response, err := a.Get(assertion.Options)
		require.NoError(t, err)
		db := newOverlapDB(t, f.db, "GetPasskeyByCredentialID", func() error {
			return f.userAdmin(t).Delete(t.Context(), f.db, audit.System("cli"), id.New(), f.user.ID)
		})

		_, err = f.logins.CompleteWithPasskey(t.Context(), db, assertion.Token, response, f.client)
		require.NoError(t, db.result())
		require.ErrorIs(t, err, auth.ErrInvalidPasskey)
	})

	t.Run("OIDC", func(t *testing.T) {
		t.Parallel()

		f := newOIDCFixture(t, auth.OIDCAutoCreate{})
		user := f.linkedUser(t)
		admin := auth.NewUserAdmin(f.clock, audit.NewRecorder(f.clock), newTestPolicy(t))
		db := newOverlapDB(t, f.db, "GetOIDCIdentity", func() error {
			return admin.Delete(t.Context(), f.db, audit.System("cli"), id.New(), user.ID)
		})

		_, err := f.loginWith(t, db, nil)
		require.NoError(t, db.result())
		require.ErrorIs(t, err, auth.ErrOIDCAccessDenied)
		var failures int
		require.NoError(t, f.db.QueryRow(t.Context(), "SELECT count(*) FROM audit_events WHERE action = 'user.login_failed' AND summary->>'method' = 'oidc'").Scan(&failures))
		assert.Equal(t, 1, failures)
	})
}

// TestLoginOverlapsDisable は、パスキーか OIDC でのログインの途中でユーザーを無効にしたら、
// 有効に戻しても、そのログインのセッションを使えないことを確認する (設計書 9.5)。
func TestLoginOverlapsDisable(t *testing.T) {
	t.Parallel()

	t.Run("passkey", func(t *testing.T) {
		t.Parallel()

		f := newPasskeyFixture(t)
		a := newAuthenticator(t)
		f.register(t, a)
		assertion, err := f.logins.BeginPasskeyLogin(t.Context(), f.db, f.client)
		require.NoError(t, err)
		response, err := a.Get(assertion.Options)
		require.NoError(t, err)
		admin := f.userAdmin(t)
		db := newOverlapDB(t, f.db, "RecordPasskeyUse", func() error {
			return admin.Disable(t.Context(), f.db, audit.System("cli"), id.New(), f.user.ID)
		})

		result, err := f.logins.CompleteWithPasskey(t.Context(), db, assertion.Token, response, f.client)
		require.NoError(t, db.result())
		require.NoError(t, err)
		require.NoError(t, admin.Enable(t.Context(), f.db, audit.System("cli"), f.user.ID))
		_, err = f.sessions.Authenticate(t.Context(), f.db, result.Token)
		require.ErrorIs(t, err, auth.ErrSessionInvalid)
	})

	t.Run("OIDC", func(t *testing.T) {
		t.Parallel()

		f := newOIDCFixture(t, auth.OIDCAutoCreate{})
		user := f.linkedUser(t)
		admin := auth.NewUserAdmin(f.clock, audit.NewRecorder(f.clock), newTestPolicy(t))
		db := newOverlapDB(t, f.db, "RecordOIDCIdentityUse", func() error {
			return admin.Disable(t.Context(), f.db, audit.System("cli"), id.New(), user.ID)
		})

		result, err := f.loginWith(t, db, nil)
		require.NoError(t, db.result())
		require.NoError(t, err)
		require.NoError(t, admin.Enable(t.Context(), f.db, audit.System("cli"), user.ID))
		_, err = auth.NewSessions(&auth.SessionsOptions{Clock: f.clock}).Authenticate(t.Context(), f.db, result.Token)
		require.ErrorIs(t, err, auth.ErrSessionInvalid)
	})
}

// TestPasswordLoginOverlapsRehash は、パスワードの確認の途中で、ほかの端末からのログインがハッシュを作り直しても、
// 正しいパスワードのログインを拒まず、失敗にも数えないことを確認する。
func TestPasswordLoginOverlapsRehash(t *testing.T) {
	t.Parallel()

	f := newLoginFixture(t)
	_, err := f.db.Exec(t.Context(), "UPDATE users SET password_hash = $1 WHERE id = $2", oldHash(loginPhrase), f.user.ID)
	require.NoError(t, err)
	other := *f.client
	other.SourceIP = netip.MustParseAddr("192.168.1.11")
	db := newOverlapDB(t, f.db, "GetUserByUsername", func() error {
		_, _, err := f.logins.Password(t.Context(), f.db, loginName, loginPhrase, &other)

		return err
	})

	token, _, err := f.logins.Password(t.Context(), db, loginName, loginPhrase, f.client)
	require.NoError(t, db.result())
	require.NoError(t, err)
	_, err = f.logins.BeginEnrollment(t.Context(), f.db, token)
	require.NoError(t, err)
	assert.Zero(t, f.count(t, "SELECT count(*) FROM login_throttles"))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM audit_events WHERE action = 'user.password_verified' AND summary->>'rehashed' = 'true'"))
}
