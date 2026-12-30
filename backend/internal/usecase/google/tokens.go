package google

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/googledrive"
	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
)

const (
	// connectionTTL は、DB から読んだ接続を使い回す長さ。接続し直したり外したりしたら、この間に気づく。
	connectionTTL = 30 * time.Second
	// expiryMargin は、アクセストークンの期限のどれだけ前に作り直すか。
	expiryMargin = time.Minute
)

// DriveTokens は、Google Drive のアクセストークンを、DB に置いたリフレッシュトークンから作り、手元で使い回す。
// tenban、kyusu、nekonote のそれぞれが持ち、アクセストークンは DB に置かない。
type DriveTokens struct {
	service *Service
	db      sqlc.DBTX

	// mu は、下の値を守る。Google へ問い合わせる間は持たない。持つと、トークンを使わない Connected や Folders まで応答を待つためである。
	mu sync.Mutex
	// row は、最後に DB から読んだ接続。接続していなければ nil。folders は、同じときに読んだ、見せるフォルダ。
	// checkedAt は、読んだ日時。
	row       *sqlc.GoogleDriveConnection
	folders   []*medialib.DriveFolder
	checkedAt time.Time
	// token は、手元のアクセストークン。tokenFor は、それを作ったリフレッシュトークン (暗号化したもの)。expiry は、その期限。
	token    *oauth2.Token
	tokenFor []byte
	expiry   time.Time
	// refreshing は、進めているアクセストークンの作り直し。なければ nil。
	refreshing *tokenRefresh
	// generation は、Invalidate を呼ばれた回数。
	generation uint64
}

// tokenRefresh は、アクセストークンの 1 回の作り直し。同時に頼まれた分は、同じ作り直しの結果を待つ。
type tokenRefresh struct {
	// tokenFor は、作り直しに使うリフレッシュトークン (暗号化したもの)。
	tokenFor []byte
	// generation は、始めたときの DriveTokens の generation。
	generation uint64
	// retry は、失敗した後に、待っていた呼び出しがまとめて頼んだ次の作り直し。なければ nil。DriveTokens の mu で守る。
	retry *tokenRefresh
	// done は、作り直しを終えたら閉じる。accessToken と err は、閉じた後にだけ読む。
	done        chan struct{}
	accessToken string
	err         error
}

var (
	_ googledrive.TokenSource = new(DriveTokens)
	_ medialib.DriveScope     = new(DriveTokens)
)

// DriveTokens は、DB db の接続から、Google Drive のアクセストークンを作る DriveTokens を返す。
func (s *Service) DriveTokens(db sqlc.DBTX) *DriveTokens {
	tokens := &DriveTokens{
		service: s, db: db, mu: sync.Mutex{}, row: nil, folders: []*medialib.DriveFolder{}, checkedAt: time.Time{},
		token: nil, tokenFor: nil, expiry: time.Time{}, refreshing: nil, generation: 0,
	}
	s.tokensMu.Lock()
	defer s.tokensMu.Unlock()
	s.tokens = append(s.tokens, tokens)

	return tokens
}

// DriveClient は、接続した Google Drive を読む Drive API のクライアントを返す。
func (s *Service) DriveClient(tokens *DriveTokens) *googledrive.Client {
	return googledrive.NewClient(s.http, s.apiURL, tokens)
}

// Connected は、Google Drive を接続していて、リフレッシュトークンが使えなくなっていないかどうかを返す。
func (t *DriveTokens) Connected(ctx context.Context) (bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, err := t.connection(ctx)
	if err != nil {
		return false, err
	}

	return row != nil && row.RevokedAt == nil, nil
}

// Folders は、管理者がライブラリとして見せると選んだフォルダを、選んだ順に返す。
func (t *DriveTokens) Folders(ctx context.Context) ([]*medialib.DriveFolder, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, err := t.connection(ctx); err != nil {
		return nil, err
	}

	return slices.Clone(t.folders), nil
}

// Token は、アクセストークンを返す。期限が近ければ、リフレッシュトークンで作り直す。リフレッシュトークンが使えなくなっていれば
// (取り消された、同意の画面が「テスト中」で 7 日たったなど)、接続にマークを付け、ErrNotConnected を返す。管理者は接続し直す。
//
// 作り直しは同時に 1 つだけにし、ほかの呼び出しはその結果を待つ。待つのは ctx が終わるまでである。ほかの呼び出しが始めた作り直しが
// 失敗したら、待っていた呼び出しは 1 回だけ、まとめて作り直す。
func (t *DriveTokens) Token(ctx context.Context) (string, error) {
	generation := t.currentGeneration()
	// failed は、待っていて失敗した作り直し。
	var failed *tokenRefresh
	for {
		accessToken, refresh, started, err := t.cachedOrRefresh(ctx, failed)
		if err != nil || refresh == nil {
			return accessToken, err
		}
		select {
		case <-refresh.done:
		case <-ctx.Done():
			return "", fmt.Errorf("failed to wait for the Google Drive token: %w", ctx.Err())
		}
		// Invalidate の後に頼んだ呼び出しは、その前に始まった作り直しの結果を使わない。待つのは、作り直しを同時に 1 つだけにするためである。
		if refresh.generation < generation {
			continue
		}
		current, err := t.isCurrent(ctx, refresh)
		if err != nil {
			return "", err
		}
		// 待つ間に接続を外したか接続し直したら、前の接続の結果は使わず、今の接続で判断し直す。
		if !current {
			continue
		}
		if !started && failed == nil && retryableRefresh(refresh.err) {
			failed = refresh

			continue
		}

		return refresh.accessToken, refresh.err
	}
}

// retryableRefresh は、作り直しの失敗 err が、待っていた呼び出しがもう 1 回試すものかどうかを返す。
// 接続が切れたときは試しても同じで、時間切れのときは待つ時間が倍になるので、試さない。
func retryableRefresh(err error) bool {
	if err == nil || errors.Is(err, ErrNotConnected) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	netErr, ok := errors.AsType[net.Error](err)

	return !ok || !netErr.Timeout()
}

// Invalidate は、手元のアクセストークンを破棄する。Drive API が 401 を返したときに呼ばれる。
func (t *DriveTokens) Invalidate() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.token, t.tokenFor = nil, nil
	t.generation++
}

func (t *DriveTokens) currentGeneration() uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.generation
}

// cachedOrRefresh は、手元のアクセストークンが使えればそれを返す。使えなければ、進めている作り直しを返す。なければ始める。
// 3 つ目の戻り値は、この呼び出しが始めたかどうか。
// failed は、呼び出しが待っていて失敗した作り直し。同じ作り直しを待っていた呼び出しには、同じ次の作り直しを返す。
func (t *DriveTokens) cachedOrRefresh(ctx context.Context, failed *tokenRefresh) (string, *tokenRefresh, bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, err := t.connection(ctx)
	if err != nil {
		return "", nil, false, err
	}
	if row == nil || row.RevokedAt != nil {
		return "", nil, false, ErrNotConnected
	}
	if t.token != nil && slices.Equal(t.tokenFor, row.RefreshTokenEncrypted) && t.expiry.Add(-expiryMargin).After(t.service.clock.Now()) {
		return t.token.AccessToken, nil, false, nil
	}
	// 次の作り直しがもう終わっていても、その結果を使う。始め直すと、失敗が続くときに、待っていた呼び出しの数だけ問い合わせる。
	if failed != nil && failed.retry != nil && slices.Equal(failed.retry.tokenFor, row.RefreshTokenEncrypted) {
		return "", failed.retry, false, nil
	}
	// 接続し直す前のリフレッシュトークンでの作り直しは待たない。
	started := t.refreshing == nil || !slices.Equal(t.refreshing.tokenFor, row.RefreshTokenEncrypted)
	if started {
		t.refreshing = &tokenRefresh{
			tokenFor: row.RefreshTokenEncrypted, generation: t.generation, retry: nil, done: make(chan struct{}), accessToken: "", err: nil,
		}
		// 始めた呼び出しが取りやめても、待っているほかの呼び出しには結果を返す。
		go t.runRefresh(context.WithoutCancel(ctx), t.refreshing)
	}

	if failed != nil {
		failed.retry = t.refreshing
	}

	return "", t.refreshing, started, nil
}

// isCurrent は、作り直し refresh に使ったリフレッシュトークンが、今の接続のものかどうかを返す。DB を読めなければ、最後に読めた接続で判断する。
func (t *DriveTokens) isCurrent(ctx context.Context, refresh *tokenRefresh) (bool, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	row, err := t.connection(ctx)
	if err != nil {
		// 読み直しを頼まれた後は、このプロセスが接続を変えているので、前に読んだ接続では判断しない。
		if t.checkedAt.IsZero() {
			return false, err
		}
		row = t.row
	}

	return row != nil && slices.Equal(row.RefreshTokenEncrypted, refresh.tokenFor), nil
}

// runRefresh は、アクセストークンを作り直し、結果を refresh に入れて、refresh.done を閉じる。
func (t *DriveTokens) runRefresh(ctx context.Context, refresh *tokenRefresh) {
	defer close(refresh.done)
	now := t.service.clock.Now()
	token, err := t.requestToken(ctx, refresh.tokenFor)

	t.mu.Lock()
	defer t.mu.Unlock()
	// 作り直す間に接続し直して、次の作り直しが始まっていたら、手元のアクセストークンには触らない。始まる前に入れた分は、
	// tokenFor が今の接続と違うので使わない。
	current := t.refreshing == refresh
	if current {
		t.refreshing = nil
	}
	if err != nil {
		refresh.err = err

		return
	}
	refresh.accessToken = token.AccessToken
	// 作り直す間に Invalidate されたら、手元には残さない。
	if !current || refresh.generation != t.generation {
		return
	}
	// 期限は、時計をそろえるため、Google が返した残りの長さから、この部品の時計で決める。
	expiry := token.Expiry
	if token.ExpiresIn > 0 {
		expiry = now.Add(time.Duration(token.ExpiresIn) * time.Second)
	}
	t.token, t.tokenFor, t.expiry = token, refresh.tokenFor, expiry
}

// requestToken は、リフレッシュトークン encrypted (暗号化したもの) で、アクセストークンを Google に求める。拒まれたら、接続にマークを付ける。
func (t *DriveTokens) requestToken(ctx context.Context, encrypted []byte) (*oauth2.Token, error) {
	requestCtx, cancel := t.service.tokenContext(ctx)
	defer cancel()
	refresh, err := t.service.driveBox.Open(encrypted)
	if err != nil {
		return nil, err
	}
	config, err := t.service.oauthConfig(requestCtx, t.db, "")
	if errors.Is(err, ErrUnavailable) {
		return nil, ErrNotConnected
	}
	if err != nil {
		return nil, err
	}
	token, err := config.TokenSource(requestCtx, &oauth2.Token{RefreshToken: string(refresh)}).Token()
	if err != nil {
		if retrieve, ok := errors.AsType[*oauth2.RetrieveError](err); ok && needsReconnect(retrieve.ErrorCode) {
			t.markRevoked(ctx, encrypted, retrieve.ErrorCode)

			return nil, fmt.Errorf("%w: Google rejected the refresh token or the OAuth client (%s)", ErrNotConnected, retrieve.ErrorCode)
		}

		return nil, fmt.Errorf("failed to refresh the Google Drive token: %w", tokenError(err))
	}

	return token, nil
}

// needsReconnect は、アクセストークンの作り直しで Google が返したエラーコード code が、再試行しても同じで、
// 接続し直すまで使えないものかどうかを返す。クライアント ID を変えると、前のクライアントに発行されたリフレッシュトークンは使えず、
// ID とシークレットの組が合わないときは invalid_client が返る (#3245)。
func needsReconnect(code string) bool {
	switch code {
	case "invalid_grant", "invalid_client", "unauthorized_client":
		return true
	default:
		return false
	}
}

// forget は、キャッシュした接続を破棄し、次に DB から読み直させる。
func (t *DriveTokens) forget() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.checkedAt = time.Time{}
}

// connection は、接続を返す。少し前に読んだものがあれば、DB を読まずに返す。接続していなければ nil を返す。t.mu を持って呼ぶ。
func (t *DriveTokens) connection(ctx context.Context) (*sqlc.GoogleDriveConnection, error) {
	now := t.service.clock.Now()
	if !t.checkedAt.IsZero() && now.Sub(t.checkedAt) < connectionTTL {
		return t.row, nil
	}

	return t.readConnection(ctx)
}

// readConnection は、接続を DB から読み直す。接続していなければ nil を返す。t.mu を持って呼ぶ。
func (t *DriveTokens) readConnection(ctx context.Context) (*sqlc.GoogleDriveConnection, error) {
	now := t.service.clock.Now()
	q := sqlc.New(t.db)
	row, err := q.GetGoogleDriveConnection(ctx)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		t.row = nil
	case err != nil:
		return nil, fmt.Errorf("failed to get the Google Drive connection: %w", err)
	default:
		t.row = &row
	}
	rows, err := q.ListGoogleDriveFolders(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list the Google Drive folders: %w", err)
	}
	t.folders = make([]*medialib.DriveFolder, 0, len(rows))
	for _, folder := range rows {
		t.folders = append(t.folders, &medialib.DriveFolder{ID: folder.FolderID, DriveID: folder.DriveID, Library: folder.LibraryName})
	}
	t.checkedAt = now

	return t.row, nil
}

// markRevoked は、リフレッシュトークン encrypted (暗号化したもの) が使えなくなったことを、接続に記録する。接続し直した後の行には付けない。
// code は、Google が返したエラーコード。
func (t *DriveTokens) markRevoked(ctx context.Context, encrypted []byte, code string) {
	ctx, cancel := context.WithTimeout(ctx, t.service.tokenTimeout)
	defer cancel()
	now := t.service.clock.Now()
	marked, err := sqlc.New(t.db).MarkGoogleDriveConnectionRevoked(ctx, sqlc.MarkGoogleDriveConnectionRevokedParams{
		Now: &now, RefreshTokenEncrypted: encrypted,
	})
	if err != nil {
		t.service.logger.WarnContext(ctx, "failed to mark the Google Drive connection as revoked", slog.Any("error", err))
	}
	if !t.forgetRejected(ctx, encrypted, now, err == nil && marked == 0) {
		return
	}
	t.service.logger.WarnContext(ctx, "Google rejected the Google Drive connection; check the OAuth client and reconnect Google Drive on the integrations page",
		slog.String("code", code))
}

// forgetRejected は、拒まれたリフレッシュトークン encrypted を手元で使わないようにし、今の接続のものだったかどうかを返す。
// 作り直す間に、接続を外したか接続し直したら、今の接続には付けない。reread は、接続を DB から読み直すかどうか。
// マークを付ける行がなかったときは、接続が変わったか、ほかのロールが先に付けたかを、読み直して見分ける。
func (t *DriveTokens) forgetRejected(ctx context.Context, encrypted []byte, now time.Time, reread bool) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if slices.Equal(t.tokenFor, encrypted) {
		t.token, t.tokenFor = nil, nil
	}
	if reread {
		if _, err := t.readConnection(ctx); err != nil {
			t.service.logger.WarnContext(ctx, "failed to read the Google Drive connection again", slog.Any("error", err))
		}
	}
	row := t.row
	if row == nil || !slices.Equal(row.RefreshTokenEncrypted, encrypted) {
		return false
	}
	t.row = &sqlc.GoogleDriveConnection{
		ID: row.ID, RefreshTokenEncrypted: row.RefreshTokenEncrypted, AccountName: row.AccountName, ConnectedAt: row.ConnectedAt, RevokedAt: &now,
	}

	return true
}
