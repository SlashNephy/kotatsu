package dramarecord

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// session は、1 人のユーザーと 1 つの記録先の連携で、記録先に問い合わせる。アクセストークンが切れていれば更新する。
type session struct {
	service     *Service
	db          Database
	userID      uuid.UUID
	name        string
	destination Destination
	app         *App
	// access は、いま使うアクセストークン。
	access string
}

// open は、ユーザー userID の記録先 name の連携で問い合わせる session を返す。アクセストークンの期限が近ければ、更新してから返す。
// 連携が無効か、アプリがないか、連携していなければ、ErrPermanent を包んで返す。連携し直す必要があれば ErrReauthorizationRequired を返す。
func (s *Service) open(ctx context.Context, db Database, userID uuid.UUID, name string) (*session, error) {
	destination, err := s.destination(name)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrPermanent, err)
	}
	app, err := s.app(ctx, db, name)
	if errors.Is(err, ErrUnavailable) {
		return nil, fmt.Errorf("%w: %w", ErrPermanent, err)
	}
	if err != nil {
		return nil, err
	}
	row, err := sqlc.New(db).GetDramaRecordConnection(ctx, sqlc.GetDramaRecordConnectionParams{UserID: userID, Destination: name})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %w", ErrPermanent, ErrNotConnected)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get the drama record connection: %w", err)
	}
	if row.ReauthorizationRequired {
		return nil, ErrReauthorizationRequired
	}
	access, err := s.tokenBox.Open(row.AccessTokenEncrypted)
	if err != nil {
		return nil, err
	}
	c := &session{service: s, db: db, userID: userID, name: name, destination: destination, app: app, access: string(access)}
	if row.AccessTokenExpiresAt.Sub(s.clock.Now()) <= refreshMargin {
		if err := c.refresh(ctx, false); err != nil {
			return nil, err
		}
	}

	return c, nil
}

// refresh は、アクセストークンを更新する。Simkl は、更新すると前のアクセストークンをすぐに無効にするので、ほかのプロセスと同時に
// 更新しない。連携の行をロックして読み直し、更新を引き受けてからロックを放し、Simkl に問い合わせる (#2320)。ほかのプロセスが
// もう更新していれば、そのトークンを使い、更新している最中なら、終わるのを待つ。force でなければ、期限が近いときだけ更新する。
// 更新のトークンが拒否されたら、連携し直すまで問い合わせないよう、連携にマークを付けて ErrReauthorizationRequired を返す。
func (c *session) refresh(ctx context.Context, force bool) error {
	for {
		// 問い合わせの順番を待つ間は、更新を引き受けない。順番を待つ間に、引き受けた期限が切れないようにするため。
		claimed, err := c.claim(ctx, force, false)
		if err != nil {
			return err
		}
		switch claimed.state {
		case claimDone:
			return nil
		case claimReady:
			refreshed, err := c.refreshInTurn(ctx, force)
			if err != nil || refreshed {
				return err
			}
		case claimBusy, claimTaken:
		}
		// ほかのプロセスが更新している。
		timer := time.NewTimer(refreshPollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()

			return fmt.Errorf("failed to wait for the drama record token refresh: %w", ctx.Err())
		case <-timer.C:
		}
	}
}

// refreshInTurn は、問い合わせの順番を待ってから、更新を引き受けて、Simkl に問い合わせる。
// ほかのプロセスが先に引き受けていたら、false を返す。引き受けた後に連携し直されたか、ほかのプロセスに引き受け直されて、
// トークンを保存しなかったときも false を返す。
func (c *session) refreshInTurn(ctx context.Context, force bool) (bool, error) {
	s := c.service
	done, err := s.wait(ctx)
	if err != nil {
		return false, err
	}
	claimed, err := c.claim(ctx, force, true)
	if err != nil {
		done()

		return false, err
	}
	if claimed.state != claimTaken {
		done()

		return claimed.state == claimDone, nil
	}
	claimedUntil := claimed.until
	token, err := c.destination.Refresh(ctx, c.app, claimed.refreshToken)
	done()
	// Simkl は、前のアクセストークンをもう無効にしたかもしれないので、打ち切られても、保存するか手放すまでは続ける。
	ctx = context.WithoutCancel(ctx)
	var access, refresh []byte
	if err == nil {
		access, err = s.tokenBox.Seal([]byte(token.AccessToken))
	}
	if err == nil {
		refresh, err = s.tokenBox.Seal([]byte(token.RefreshToken))
	}
	if err != nil {
		if releaseErr := sqlc.New(c.db).ReleaseDramaRecordTokenRefresh(ctx, sqlc.ReleaseDramaRecordTokenRefreshParams{
			ReauthorizationRequired: errors.Is(err, ErrReauthorizationRequired), UserID: c.userID, Destination: c.name, ClaimedUntil: &claimedUntil,
		}); releaseErr != nil {
			return false, errors.Join(err, fmt.Errorf("failed to release the drama record token refresh: %w", releaseErr))
		}

		return false, err
	}
	saved, err := sqlc.New(c.db).UpdateDramaRecordTokens(ctx, sqlc.UpdateDramaRecordTokensParams{
		AccessTokenEncrypted: access, RefreshTokenEncrypted: refresh, AccessTokenExpiresAt: s.clock.Now().Add(token.ExpiresIn),
		UserID: c.userID, Destination: c.name, ClaimedUntil: &claimedUntil,
	})
	if err != nil {
		return false, fmt.Errorf("failed to save the drama record tokens: %w", err)
	}
	if saved == 0 {
		// 引き受けた後に、連携し直されたか、引き受けた期限が切れてほかのプロセスが引き受け直した。読み直して、
		// 連携し直されていればそのトークンを使い、ほかのプロセスが更新している最中なら、終わるのを待つ。
		return false, nil
	}
	c.access = token.AccessToken

	return true, nil
}

// claimResult は、claim の結果。
type claimResult struct {
	state claimState
	// until と refreshToken は、claimTaken のときだけ持つ。引き受けた期限と、更新のトークン。
	until        time.Time
	refreshToken string
}

// claimState は、claim が読み直した連携の様子。
type claimState int

const (
	// claimDone は、更新が要らないこと。期限が遠いか、ほかのプロセスがもう更新していた。
	claimDone claimState = iota
	// claimBusy は、ほかのプロセスが更新している最中であること。
	claimBusy
	// claimReady は、更新が要ること。inspect と、take でない claim が返す。
	claimReady
	// claimTaken は、更新を引き受けたこと。take のときに返す。
	claimTaken
)

// claim は、連携の行を読み直し、更新が要るかを返す。ほかのプロセスがもう更新していれば、そのトークンに替える。
// take なら、行をロックして読み直し、更新が要るときに期限を決めて更新を引き受け、更新のトークンを返す。
// take でなければ、ほかのプロセスの更新を待つ間に行をロックしないよう、ロックせずに読む。
func (c *session) claim(ctx context.Context, force, take bool) (*claimResult, error) {
	if !take {
		row, err := sqlc.New(c.db).GetDramaRecordConnection(ctx, sqlc.GetDramaRecordConnectionParams{UserID: c.userID, Destination: c.name})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: %w", ErrPermanent, ErrNotConnected)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to get the drama record connection: %w", err)
		}
		state, err := c.inspect(&row, force)
		if err != nil {
			return nil, err
		}

		return &claimResult{state: state, until: time.Time{}, refreshToken: ""}, nil
	}
	s := c.service
	result := &claimResult{state: claimDone, until: time.Time{}, refreshToken: ""}
	err := pgx.BeginFunc(ctx, c.db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		row, err := q.LockDramaRecordConnection(ctx, sqlc.LockDramaRecordConnectionParams{UserID: c.userID, Destination: c.name})
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: %w", ErrPermanent, ErrNotConnected)
		}
		if err != nil {
			return fmt.Errorf("failed to lock the drama record connection: %w", err)
		}
		if result.state, err = c.inspect(&row, force); err != nil || result.state != claimReady {
			return err
		}
		refresh, err := s.tokenBox.Open(row.RefreshTokenEncrypted)
		if err != nil {
			return err
		}
		// DB は、時刻をマイクロ秒までしか持たない。保存するときに同じ値と比較できるよう、そろえておく。
		claimedUntil := s.clock.Now().Add(refreshClaimTTL).Truncate(time.Microsecond)
		if err := q.ClaimDramaRecordTokenRefresh(ctx, sqlc.ClaimDramaRecordTokenRefreshParams{
			ClaimedUntil: &claimedUntil, UserID: c.userID, Destination: c.name,
		}); err != nil {
			return fmt.Errorf("failed to claim the drama record token refresh: %w", err)
		}
		result.state, result.until, result.refreshToken = claimTaken, claimedUntil, string(refresh)

		return nil
	})
	if err != nil {
		return nil, err
	}

	return result, nil
}

// inspect は、読み直した連携の行 row から、更新が要るかを返す。ほかのプロセスがもう更新していれば、そのトークンに替える。
func (c *session) inspect(row *sqlc.DramaRecordConnection, force bool) (claimState, error) {
	s := c.service
	if row.ReauthorizationRequired {
		return claimDone, ErrReauthorizationRequired
	}
	current, err := s.tokenBox.Open(row.AccessTokenEncrypted)
	if err != nil {
		return claimDone, err
	}
	// ほかのプロセスが先に更新していた。
	if string(current) != c.access {
		c.access = string(current)

		return claimDone, nil
	}
	now := s.clock.Now()
	if !force && row.AccessTokenExpiresAt.Sub(now) > refreshMargin {
		return claimDone, nil
	}
	if row.TokenRefreshClaimedUntil != nil && row.TokenRefreshClaimedUntil.After(now) {
		return claimBusy, nil
	}

	return claimReady, nil
}

// do は、アクセストークンで fn を呼ぶ。問い合わせは、このプロセスの中で 1 つずつ、間を空けて送る。
// 記録先がトークンを拒否したら (401)、更新して 1 回だけ送り直す。ほかのプロセスが先に更新していれば、更新せずにそのトークンを使う。
// 送り直しても拒否されたら、ErrPermanent を包んで返す。
func (c *session) do(ctx context.Context, fn func(ctx context.Context, access string) error) error {
	err := c.once(ctx, fn)
	if !errors.Is(err, ErrUnauthorized) {
		return err
	}
	if err := c.refresh(ctx, true); err != nil {
		return err
	}
	if err := c.once(ctx, fn); err != nil {
		if errors.Is(err, ErrUnauthorized) {
			return fmt.Errorf("%w: %w", ErrPermanent, err)
		}

		return err
	}

	return nil
}

func (c *session) once(ctx context.Context, fn func(ctx context.Context, access string) error) error {
	done, err := c.service.wait(ctx)
	if err != nil {
		return err
	}
	defer done()

	return fn(ctx, c.access)
}
