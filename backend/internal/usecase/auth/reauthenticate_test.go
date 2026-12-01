package auth_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/totp"
	"github.com/SlashNephy/kotatsu/internal/testutil/webauthntest"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
)

// reauthFixture は、TOTP を登録してログインしたセッションを持つ loginFixture。
type reauthFixture struct {
	*loginFixture

	secret        []byte
	recoveryCodes []string
	principal     *auth.Principal
}

func newReauthFixture(t *testing.T) *reauthFixture {
	t.Helper()

	f := newLoginFixture(t)
	secret, result := f.enrollAtLogin(t)
	// 再認証が要るよう、ログインから時間を進める。TOTP のコードも、ログインのときと違うものになる。
	f.clock.Advance(auth.RecentAuthenticationWindow + totp.Period)

	return &reauthFixture{
		loginFixture:  f,
		secret:        secret,
		recoveryCodes: result.RecoveryCodes,
		principal: &auth.Principal{
			UserID: f.user.ID, Role: f.user.Role, SessionID: result.Session.ID, AuthenticatedAt: result.Session.CreatedAt,
		},
	}
}

// authenticatedAt は、セッションの認証の日時を、セッションのトークンを使わずに DB から読む。
func (f *reauthFixture) authenticatedAt(t *testing.T) time.Time {
	t.Helper()

	var at time.Time
	require.NoError(t, f.db.QueryRow(t.Context(), "SELECT authenticated_at FROM sessions WHERE id = $1", f.principal.SessionID).Scan(&at))

	return at.UTC()
}

// TestReauthenticate は、ログイン中のセッションのまま、パスワードと第二要素で再認証できることを確認する (設計書 9.5)。
func TestReauthenticate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		phrase  string
		method  auth.SecondFactor
		code    func(t *testing.T, f *reauthFixture) string
		prepare func(t *testing.T, f *reauthFixture)
		wantErr error
		// wantFailedMethod は、失敗したときに、監査ログに残す方式。
		wantFailedMethod string
	}{
		{name: "password and TOTP", phrase: loginPhrase, method: auth.SecondFactorTOTP},
		{
			name: "password and recovery code", phrase: loginPhrase, method: auth.SecondFactorRecoveryCode,
			code: func(_ *testing.T, f *reauthFixture) string { return f.recoveryCodes[0] },
		},
		{
			name: caseWrongPassword, phrase: "mikan-kotatsu-neko-2025!", method: auth.SecondFactorTOTP,
			wantErr: auth.ErrInvalidCredentials, wantFailedMethod: passwordText,
		},
		{
			name: "wrong TOTP code", phrase: loginPhrase, method: auth.SecondFactorTOTP,
			code:    func(*testing.T, *reauthFixture) string { return "000000" },
			wantErr: auth.ErrInvalidSecondFactor, wantFailedMethod: "totp",
		},
		{
			name: "used recovery code", phrase: loginPhrase, method: auth.SecondFactorRecoveryCode,
			code: func(t *testing.T, f *reauthFixture) string {
				t.Helper()
				require.NoError(t, f.factors.UseRecoveryCode(t.Context(), f.db, f.user.ID, f.recoveryCodes[0]))

				return f.recoveryCodes[0]
			},
			wantErr: auth.ErrInvalidSecondFactor, wantFailedMethod: "recovery_code",
		},
		{
			// セッションが残っていても、無効にしたユーザーは再認証できない。
			name: caseDisabledUser, phrase: loginPhrase, method: auth.SecondFactorTOTP,
			wantErr: auth.ErrInvalidCredentials, wantFailedMethod: passwordText,
			prepare: func(t *testing.T, f *reauthFixture) {
				t.Helper()
				require.NoError(t, auth.NewUsers(f.clock).Disable(t.Context(), f.db, f.user.ID))
			},
		},
		{name: "passkey with a password", phrase: loginPhrase, method: auth.SecondFactorPasskey, wantErr: auth.ErrUnsupportedSecondFactor},
		{
			name: "revoked session", phrase: loginPhrase, method: auth.SecondFactorTOTP, wantErr: auth.ErrUnauthenticated,
			prepare: func(t *testing.T, f *reauthFixture) {
				t.Helper()
				require.NoError(t, f.sessions.Revoke(t.Context(), f.db, f.user.ID, f.principal.SessionID))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newReauthFixture(t)
			if tt.prepare != nil {
				tt.prepare(t, f)
			}
			code := f.totpCode(t, f.secret)
			if tt.code != nil {
				code = tt.code(t, f)
			}
			before := f.authenticatedAt(t)

			at, err := f.logins.Reauthenticate(t.Context(), f.db, f.principal, tt.phrase, tt.method, code, f.client)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Equal(t, before, f.authenticatedAt(t))
				assert.Equal(t, boolToInt(tt.wantFailedMethod != ""), f.count(t,
					"SELECT count(*) FROM audit_events WHERE action = 'user.reauthentication_failed' AND summary->>'method' = $1 AND source_ip = '192.168.1.10'",
					tt.wantFailedMethod))

				return
			}
			require.NoError(t, err)
			assert.Equal(t, f.clock.Now(), at)
			assert.Equal(t, f.clock.Now().UTC(), f.authenticatedAt(t))
			assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM audit_events WHERE action = 'user.reauthenticated' AND summary->>'method' = $1", string(tt.method)))
		})
	}
}

func boolToInt(b bool) int {
	if b {
		return 1
	}

	return 0
}

// TestReauthenticateIsThrottled は、再認証の失敗も、ログインと同じく数えて待たせることを確認する。
// パスワードを知っている人に、第二要素を総当たりで当てさせないためである。
func TestReauthenticateIsThrottled(t *testing.T) {
	t.Parallel()

	f := newReauthFixture(t)
	for range 6 {
		_, err := f.logins.Reauthenticate(t.Context(), f.db, f.principal, loginPhrase, auth.SecondFactorTOTP, "000000", f.client)
		require.ErrorIs(t, err, auth.ErrInvalidSecondFactor)
	}
	_, err := f.logins.Reauthenticate(t.Context(), f.db, f.principal, loginPhrase, auth.SecondFactorTOTP, f.totpCode(t, f.secret), f.client)
	require.ErrorIs(t, err, auth.ErrThrottled)

	// 待ち時間を過ぎれば、再認証できる。成功すると、アカウントと IP の組の失敗の回数を消す。
	f.clock.Advance(time.Minute)
	_, err = f.logins.Reauthenticate(t.Context(), f.db, f.principal, loginPhrase, auth.SecondFactorTOTP, f.totpCode(t, f.secret), f.client)
	require.NoError(t, err)
	assert.Zero(t, f.count(t, "SELECT count(*) FROM login_throttles WHERE key LIKE 'account-ip:%'"))
}

// TestThrottlesCountAccountAndIPPairs は、ほかの IP からのパスワードの失敗では、本人のログインを待たせないことを確認する (#2365)。
// パスワードの失敗はアカウントと IP の組で数えるので、ユーザー名を知っているだけでは、本人を締め出せない。
// 第二要素の失敗は、アカウント単位でも数える (TestSecondFactorFailuresThrottleAcrossIPs)。
// 本人がログインしても、失敗を重ねた組の回数は数え直さない。
func TestThrottlesCountAccountAndIPPairs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// fail は、攻撃者の IP から 1 回失敗させる。
		fail func(t *testing.T, f *reauthFixture, attacker *auth.ClientInfo) error
	}{
		{
			name: "password failures",
			fail: func(t *testing.T, f *reauthFixture, attacker *auth.ClientInfo) error {
				t.Helper()
				_, _, err := f.logins.Password(t.Context(), f.db, loginName, "wrong-password", attacker)

				return err
			},
		},
		{
			name: "reauthentication password failures",
			fail: func(t *testing.T, f *reauthFixture, attacker *auth.ClientInfo) error {
				t.Helper()
				_, err := f.logins.Reauthenticate(t.Context(), f.db, f.principal, "wrong-password", auth.SecondFactorTOTP, "000000", attacker)

				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newReauthFixture(t)
			attacker := f.client
			for range 6 {
				err := tt.fail(t, f, attacker)
				require.Error(t, err)
				require.NotErrorIs(t, err, auth.ErrThrottled)
			}
			_, _, err := f.logins.Password(t.Context(), f.db, loginName, loginPhrase, attacker)
			require.ErrorIs(t, err, auth.ErrThrottled, "the attacker's pair should be throttled")

			// 本人は、ほかの IP から、待たずにパスワードと第二要素でログインできる。
			owner := &auth.ClientInfo{UserAgent: browserUA, SourceIP: netip.MustParseAddr("192.168.1.11"), Host: testHost, Secure: true}
			token, _, err := f.logins.Password(t.Context(), f.db, loginName, loginPhrase, owner)
			require.NoError(t, err)
			_, err = f.logins.CompleteWithTOTP(t.Context(), f.db, token, f.totpCode(t, f.secret), owner)
			require.NoError(t, err)

			// 本人のログインでは、攻撃者の IP との組の回数を数え直さない。
			_, _, err = f.logins.Password(t.Context(), f.db, loginName, loginPhrase, attacker)
			require.ErrorIs(t, err, auth.ErrThrottled, "the owner's login should not reset the attacker's pair")
		})
	}
}

// TestSecondFactorFailuresThrottleAcrossIPs は、第二要素の失敗を、IP を変えても、アカウント単位で数えて待たせることを確認する。
// 第二要素の確認はパスワードを通った後にしか届かないので、パスワードを知った人が多くの IP からコードを総当たりできないようにする。
// 第二要素まで確認し終えたら、アカウント単位の第二要素の回数も数え直す。
func TestSecondFactorFailuresThrottleAcrossIPs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// fail は、client から第二要素で 1 回失敗させる。
		fail func(t *testing.T, f *reauthFixture, client *auth.ClientInfo) error
		// succeed は、client から第二要素まで確認する。
		succeed func(t *testing.T, f *reauthFixture, client *auth.ClientInfo) error
	}{
		{
			name: "login",
			fail: func(t *testing.T, f *reauthFixture, client *auth.ClientInfo) error {
				t.Helper()
				token, _, err := f.logins.Password(t.Context(), f.db, loginName, loginPhrase, client)
				if err != nil {
					return err
				}
				_, err = f.logins.CompleteWithTOTP(t.Context(), f.db, token, "000000", client)

				return err
			},
			succeed: func(t *testing.T, f *reauthFixture, client *auth.ClientInfo) error {
				t.Helper()
				token, _, err := f.logins.Password(t.Context(), f.db, loginName, loginPhrase, client)
				if err != nil {
					return err
				}
				_, err = f.logins.CompleteWithTOTP(t.Context(), f.db, token, f.totpCode(t, f.secret), client)

				return err
			},
		},
		{
			name: "reauthentication",
			fail: func(t *testing.T, f *reauthFixture, client *auth.ClientInfo) error {
				t.Helper()
				_, err := f.logins.Reauthenticate(t.Context(), f.db, f.principal, loginPhrase, auth.SecondFactorTOTP, "000000", client)

				return err
			},
			succeed: func(t *testing.T, f *reauthFixture, client *auth.ClientInfo) error {
				t.Helper()
				_, err := f.logins.Reauthenticate(t.Context(), f.db, f.principal, loginPhrase, auth.SecondFactorTOTP, f.totpCode(t, f.secret), client)

				return err
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newReauthFixture(t)
			client := func(i byte) *auth.ClientInfo {
				return &auth.ClientInfo{UserAgent: browserUA, SourceIP: netip.AddrFrom4([4]byte{192, 168, 2, i}), Host: testHost, Secure: true}
			}
			// 5 回までは、IP を変えながら失敗しても待たせない。6 回目の失敗で、どの IP からも待たせる。
			for i := range byte(6) {
				require.ErrorIs(t, tt.fail(t, f, client(i)), auth.ErrInvalidSecondFactor)
			}
			err := tt.succeed(t, f, client(100))
			throttled, ok := errors.AsType[*auth.ThrottledError](err)
			require.True(t, ok, "got %v", err)
			assert.Equal(t, time.Second, throttled.RetryAfter)

			// 待ち時間が過ぎれば確認でき、アカウント単位の第二要素の回数を数え直す。
			f.clock.Advance(throttled.RetryAfter)
			require.NoError(t, tt.succeed(t, f, client(100)))
			assert.Zero(t, f.count(t, "SELECT count(*) FROM login_throttles WHERE key LIKE '2fa:%'"))
		})
	}
}

// TestThrottleKeysUnmapIPv4 は、IPv4 射影の IPv6 アドレスからの試行を、元の IPv4 アドレスと同じキーで数えることを確認する。
// 1 台のホストが、アドレスの書き方を変えて、別の回数を得ないようにする。
func TestThrottleKeysUnmapIPv4(t *testing.T) {
	t.Parallel()

	f := newLoginFixture(t)
	mapped := &auth.ClientInfo{UserAgent: browserUA, SourceIP: netip.MustParseAddr("::ffff:192.168.1.10"), Host: testHost, Secure: true}
	for i := range 6 {
		client := f.client
		if i%2 == 0 {
			client = mapped
		}
		_, _, err := f.logins.Password(t.Context(), f.db, loginName, "wrong-password", client)
		require.ErrorIs(t, err, auth.ErrInvalidCredentials)
	}
	_, _, err := f.logins.Password(t.Context(), f.db, loginName, loginPhrase, mapped)
	require.ErrorIs(t, err, auth.ErrThrottled)
	assert.Equal(t, 6, f.count(t, "SELECT failures FROM login_throttles WHERE key = 'account-ip:192.168.1.10/kotatsu'"))
	assert.Equal(t, 6, f.count(t, "SELECT failures FROM login_throttles WHERE key = 'ip:192.168.1.10'"))
}

// TestPasskeyReauthentication は、パスキーだけで再認証できることを確認する。
func TestPasskeyReauthentication(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		prepare func(t *testing.T, f *passkeyFixture, a *webauthntest.Authenticator, principal *auth.Principal)
		wantErr error
	}{
		{name: "reauthenticated"},
		{
			name: caseNoUV, wantErr: auth.ErrInvalidPasskey,
			prepare: func(_ *testing.T, _ *passkeyFixture, a *webauthntest.Authenticator, _ *auth.Principal) {
				a.UserVerified = false
			},
		},
		{
			name: "ceremony of another user", wantErr: auth.ErrWebAuthnCeremonyInvalid,
			prepare: func(t *testing.T, f *passkeyFixture, _ *webauthntest.Authenticator, principal *auth.Principal) {
				t.Helper()
				other, err := auth.NewUsers(f.clock).Create(t.Context(), f.db, &auth.NewUser{
					Username: otherName, DisplayName: otherName, Role: domain.RoleMember, PasswordHash: nil,
				})
				require.NoError(t, err)
				principal.UserID = other.ID
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newPasskeyFixture(t)
			a := newAuthenticator(t)
			f.register(t, a)
			_, session, err := f.sessions.Create(t.Context(), f.db, f.user.ID, f.client)
			require.NoError(t, err)
			principal := &auth.Principal{UserID: f.user.ID, Role: f.user.Role, SessionID: session.ID, AuthenticatedAt: session.CreatedAt}
			f.clock.Advance(auth.RecentAuthenticationWindow + time.Second)

			assertion, err := f.logins.BeginPasskeyReauthentication(t.Context(), f.db, principal, f.client)
			require.NoError(t, err)
			require.Len(t, assertion.Options.AllowedCredentials, 1)
			if tt.prepare != nil {
				tt.prepare(t, f, a, principal)
			}
			response, err := a.Get(assertion.Options)
			require.NoError(t, err)

			at, err := f.logins.CompletePasskeyReauthentication(t.Context(), f.db, principal, assertion.Token, response, f.client)
			var stored time.Time
			require.NoError(t, f.db.QueryRow(t.Context(), "SELECT authenticated_at FROM sessions WHERE id = $1", session.ID).Scan(&stored))
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.True(t, stored.Equal(session.CreatedAt), "the session must not be reauthenticated")

				return
			}
			require.NoError(t, err)
			assert.Equal(t, f.clock.Now(), at)
			assert.True(t, stored.Equal(f.clock.Now()))
			assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM audit_events WHERE action = 'user.reauthenticated' AND summary->>'method' = 'passkey'"))
		})
	}
}

// TestPasskeyReauthenticationNeedsAPasskey は、パスキーのないユーザーには、パスキーでの再認証を始めさせないことを確認する。
func TestPasskeyReauthenticationNeedsAPasskey(t *testing.T) {
	t.Parallel()

	f := newPasskeyFixture(t)
	_, session, err := f.sessions.Create(t.Context(), f.db, f.user.ID, f.client)
	require.NoError(t, err)
	_, err = f.logins.BeginPasskeyReauthentication(t.Context(), f.db, &auth.Principal{
		UserID: f.user.ID, Role: f.user.Role, SessionID: session.ID, AuthenticatedAt: session.CreatedAt,
	}, f.client)
	require.ErrorIs(t, err, auth.ErrNoPasskey)
}

// TestReauthenticateHandler は、再認証の HTTP の応答を確認する。
func TestReauthenticateHandler(t *testing.T) {
	t.Parallel()

	f := newReauthFixture(t)
	client := func(*http.Request) *auth.ClientInfo { return f.client }
	handler := f.logins.ReauthenticateHandler(f.db, client)
	serve := func(principal *auth.Principal, body string) (int, string) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/internal/auth/reauth", strings.NewReader(body))
		req.Header.Set("Content-Type", jsonType)
		if principal != nil {
			req = req.WithContext(auth.WithPrincipal(req.Context(), principal))
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		return rec.Code, rec.Body.String()
	}
	body := func(phrase, method, code string) string {
		return `{"password":"` + phrase + `","method":"` + method + `","code":"` + code + `"}`
	}

	tests := []struct {
		name       string
		principal  *auth.Principal
		body       string
		wantStatus int
		want       string
	}{
		{name: "not logged in", body: body(loginPhrase, "totp", "000000"), wantStatus: http.StatusUnauthorized, want: `"code":"UNAUTHENTICATED"`},
		{name: "missing code", principal: f.principal, body: body(loginPhrase, "totp", ""), wantStatus: http.StatusBadRequest, want: `"code":"BAD_REQUEST"`},
		{name: "passkey with a password", principal: f.principal, body: body(loginPhrase, "passkey", "x"), wantStatus: http.StatusBadRequest, want: `"code":"BAD_REQUEST"`},
		{name: "wrong code", principal: f.principal, body: body(loginPhrase, "totp", "000000"), wantStatus: http.StatusUnauthorized, want: `"code":"INVALID_SECOND_FACTOR"`},
		{name: caseWrongPassword, principal: f.principal, body: body("wrong-password-2026", "totp", "000000"), wantStatus: http.StatusUnauthorized, want: `"code":"INVALID_CREDENTIALS"`},
		{
			name: "reauthenticated", principal: f.principal, body: body(loginPhrase, "totp", f.totpCode(t, f.secret)),
			wantStatus: http.StatusOK, want: `"authenticatedAt":"` + f.clock.Now().UTC().Format(time.RFC3339Nano) + `"`,
		},
	}
	for _, tt := range tests {
		code, got := serve(tt.principal, tt.body)
		assert.Equal(t, tt.wantStatus, code, tt.name)
		assert.Contains(t, got, tt.want, tt.name)
	}
}
