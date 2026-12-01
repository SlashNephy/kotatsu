package streamapi

import (
	"context"
	"errors"
	"net/http"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
	"github.com/SlashNephy/kotatsu/internal/web/httpserver"
)

// Authorizer は、映像と画像のリクエストを、セッションか署名付き URL のどちらか一方で認可する (設計書 9.1、9.6、#1605)。
// 画面が Cookie で使う経路はセッションだけで、外部プレイヤーに渡す /api/streams/* は署名付き URL だけで認可する。
// 1 つの経路で両方を受けると、前段の認証のプロキシから、署名付き URL だけを外せないため。
type Authorizer struct {
	signer *stream.Signer
	users  *auth.URLUsers
	gate   URLGate
	// sessionRole は、セッションの Cookie で配信している間に、セッションが今も使えるかを確認し、ユーザーの今のロールを返す。
	sessionRole SessionRoleFunc
	clock       clock.Clock
	// recheck は、署名付き URL かセッションの Cookie で配信している間に、続けてよいかを確認し直す間隔。
	recheck time.Duration
}

// SessionRoleFunc は、セッションが今も使えれば、ユーザーの今のロールを返す。使えなければ auth.ErrSessionInvalid を返す。
// *auth.Sessions の CurrentRole に DB を渡して作る。
type SessionRoleFunc func(ctx context.Context, sessionID uuid.UUID) (domain.Role, error)

// URLGate は、管理者が外部プレイヤー用の署名付き URL を有効にしているかを返す (#1755)。*settings.URLGate が満たす。
type URLGate interface {
	ExternalPlayerURLsEnabled(ctx context.Context) (bool, error)
}

var _ URLGate = new(settings.URLGate)

// NewAuthorizer は Authorizer を返す。
// sessionRole は、SessionStream で配信している間に、セッションを確認し直すのに使う。
func NewAuthorizer(signer *stream.Signer, users *auth.URLUsers, gate URLGate, sessionRole SessionRoleFunc, clk clock.Clock) *Authorizer {
	return &Authorizer{signer: signer, users: users, gate: gate, sessionRole: sessionRole, clock: clk, recheck: httpserver.RevocationInterval}
}

// Session は、ログイン中のセッション (Sessions.Middleware が context に持たせる) のユーザーが視聴を許されていれば、
// リクエストを next に渡すミドルウェアを返す。署名付き URL は受け付けない。
func (a *Authorizer) Session(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal := auth.PrincipalFrom(r.Context())
		if principal == nil {
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)

			return
		}
		if !principal.Role.Can(domain.PermissionWatch) {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)

			return
		}
		next.ServeHTTP(w, r)
	})
}

// SessionStream は、Session と同じく認可し、配信している間も、セッションを確認し直すミドルウェアを返す (設計書 9.5、#2375)。
// 映像の配信 (/internal/streams/*) に使う。開いた後に、セッションを失効させたり、ユーザーを無効にしたり、
// 視聴を許さないロールにしたりしたら、開いたままの配信も止める。確認できないとき (DB に届かないなど) は、流し続ける。
func (a *Authorizer) SessionStream(next http.Handler) http.Handler {
	return a.Session(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessionID := auth.PrincipalFrom(r.Context()).SessionID
		httpserver.StopWhenRevoked(w, r, next, a.recheck, func(ctx context.Context) bool {
			role, err := a.sessionRole(ctx, sessionID)
			if errors.Is(err, auth.ErrSessionInvalid) {
				return false
			}

			return err != nil || role.Can(domain.PermissionWatch)
		})
	}))
}

// Signed は、リクエストのパスに対する署名を確認し、URL を発行したユーザーが視聴を許されていれば、
// リクエストを next に渡すミドルウェアを返す。セッションは見ない。
// 発行した後に無効にしたユーザーの URL は、期限の前でも使えない。
// 管理者が外部プレイヤー用の URL を無効にしている間は、期限の前の URL も拒否する (#1755)。
// 取り消した URL (記録を消した URL。#1757) も、期限の前に拒否する。
// 開いた後に、管理者が無効にしたり、URL を取り消したり、ユーザーを無効にしたりしたら、開いたままの配信も止める。期限は開くときにだけ確認する。
// DB に届かない間は、DB が止まる前に取得できたユーザーと設定に限って、キャッシュした結果で認可する (#1084)。
func (a *Authorizer) Signed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		verified, err := a.signer.Verify(r.URL.Path, r.URL.Query(), a.clock.Now())
		if err != nil {
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)

			return
		}
		enabled, err := a.gate.ExternalPlayerURLsEnabled(r.Context())
		if errors.Is(err, settings.ErrDatabaseUnavailable) {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)

			return
		}
		if err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)

			return
		}
		if !enabled {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)

			return
		}
		role, err := a.users.Role(r.Context(), verified.URLID, verified.UserID)
		if errors.Is(err, auth.ErrUserUnusable) {
			http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)

			return
		}
		if errors.Is(err, auth.ErrDatabaseUnavailable) {
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)

			return
		}
		if err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)

			return
		}
		if !role.Can(domain.PermissionWatch) {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)

			return
		}
		httpserver.StopWhenRevoked(w, r, next, a.recheck, func(ctx context.Context) bool {
			return a.stillAllowed(ctx, verified)
		})
	})
}

// stillAllowed は、署名付き URL で配信している間に、配信を続けてよいかを返す。管理者が外部プレイヤー用の URL を無効にしたか、
// URL を取り消したか (#1757)、URL を発行したユーザーを無効にしたか、視聴を許さないロールにしたら false を返す。
// 確認できないときは、配信を続けさせる。
func (a *Authorizer) stillAllowed(ctx context.Context, verified *stream.Verified) bool {
	enabled, err := a.gate.ExternalPlayerURLsEnabled(ctx)
	if err == nil && !enabled {
		return false
	}
	role, err := a.users.Role(ctx, verified.URLID, verified.UserID)
	if errors.Is(err, auth.ErrUserUnusable) {
		return false
	}

	return err != nil || role.Can(domain.PermissionWatch)
}
