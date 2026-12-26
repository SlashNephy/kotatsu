package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"runtime"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/lib/password"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
)

const (
	// ChallengeCookieName は、第二要素の確認を待つログインのトークンを入れる Cookie の名前。
	ChallengeCookieName = "kotatsu_login"
	// challengeCookiePath は、第二要素の確認を待つログインの Cookie を送るパス。/internal/auth/* にだけ送る。
	challengeCookiePath = "/internal/auth/"
	// DefaultChallengeTTL は、パスワードの確認から第二要素の確認までに許す時間 (付録 A)。
	DefaultChallengeTTL = 5 * time.Minute

	// ログインの試行回数の制限 (設計書 9.5、付録 A)。
	// 失敗が free 回を超えると、throttleBase から倍々に待たせ、throttleMax で頭打ちにする。永久にはロックしない。
	// アカウント単位ではなく、アカウントと IP の組で数える。アカウント単位で数えると、ユーザー名を知っているだけで、
	// ほかの IP から失敗を重ねて、本人のログインを待たせ続けられるからである (#2365)。
	// IP 単位は、家族が同じ回線から入力を間違えることもあるので、組より多く許す。
	pairFreeFailures = 5
	ipFreeFailures   = 20
	// secondFactorFreeFailures は、第二要素の失敗を、IP を問わずアカウント単位で数えたときに、待たせずに許す回数。
	// 第二要素の確認はパスワードを通った後にしか届かないので、アカウント単位で数えても、
	// ユーザー名を知っているだけの人は本人を締め出せない。パスワードを知った人に、多くの IP からコードを総当たりさせない。
	secondFactorFreeFailures = 5
	throttleBase             = time.Second
	// concurrentAttemptWait は、同じアカウントと IP の組か、同じ IP の試行を確認している間に来た試行を、待たせる時間。
	concurrentAttemptWait = time.Second
	throttleMax           = 15 * time.Minute
	// throttleReset は、最後の失敗からこれだけ経つと、失敗の回数を数え直す時間。
	throttleReset = 24 * time.Hour
	// ipv6ThrottlePrefix は、IPv6 アドレスをまとめて数えるプレフィックスの長さ (#2377)。
	ipv6ThrottlePrefix = 64

	// loginAuditTarget は、ログインの監査ログの対象の種類。
	loginAuditTarget = "user"
	// summaryMethod は、ログインの監査ログの要約で、認証に使った方式を入れる項目。
	summaryMethod = "method"
	// summarySessionID は、監査ログの要約で、セッションの ID を入れる項目の名前。
	summarySessionID = "sessionId"
	// summaryUsername は、監査ログの要約で、ユーザー名を入れる項目。
	summaryUsername = "username"
	// summaryRole は、監査ログの要約で、ロールを入れる項目。
	summaryRole = "role"
	// actionLoginFailed は、ログインに失敗したことを表す監査ログの操作。
	actionLoginFailed = "user.login_failed"
)

var (
	// ErrInvalidCredentials は、ユーザー名かパスワードが違うことを表す。
	// ユーザーがいない、無効になった、パスワードを持たない、パスワードが違う、のどれかを区別しない。
	ErrInvalidCredentials = errors.New("invalid username or password")
	// ErrThrottled は、試行回数の制限で、ログインを受け付けないことを表す。errors.As で *ThrottledError を取り出せる。
	ErrThrottled = errors.New("too many login attempts")
)

var _ error = new(ThrottledError)

// ThrottledError は、次に試せるまでの時間を持つ、試行回数の制限のエラー。
type ThrottledError struct {
	RetryAfter time.Duration
}

func (e *ThrottledError) Error() string {
	return fmt.Sprintf("%s: retry after %s", ErrThrottled, e.RetryAfter)
}

func (e *ThrottledError) Unwrap() error {
	return ErrThrottled
}

// throttleDelay は、失敗を failures 回重ねたときの待ち時間を返す。free 回までは待たせない。
func throttleDelay(failures, free int) time.Duration {
	if failures <= free {
		return 0
	}
	delay := throttleBase
	for range failures - free - 1 {
		delay *= 2
		if delay >= throttleMax {
			return throttleMax
		}
	}

	return delay
}

// Challenge は、パスワードの確認を終え、第二要素の確認を待っているログイン。
type Challenge struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	ExpiresAt time.Time
}

// LoginsOptions は Logins の設定。
type LoginsOptions struct {
	Clock    clock.Clock
	Recorder audit.Recorder
	Logger   *slog.Logger
	// Sessions は、第二要素まで確認したログインのセッションを作る。
	Sessions *Sessions
	// SecondFactors は、第二要素を確認する。
	SecondFactors *SecondFactors
	// ChallengeTTL は、パスワードの確認から第二要素の確認までに許す時間。0 なら DefaultChallengeTTL にする。
	ChallengeTTL time.Duration
	// MaxConcurrentVerifications は、パスワードを同時に確認する数の上限。0 なら CPU の数にする。
	// 本番では DefaultVerificationLimit で、DB の接続の上限から決める。
	MaxConcurrentVerifications int
	// VerificationWait は、確認する順番を待つ時間の上限。過ぎたら試行を待たせる。0 なら DefaultVerificationWait にする。
	VerificationWait time.Duration
}

// DefaultVerificationLimit は、パスワードを同時に確認する数の上限の既定値を、CPU の数 cpus と、DB の接続の上限 maxConns から返す。
// CPU の数と、DB の接続の上限の半分の小さいほうにし、少なくとも 1 にする (#2377)。
// 確認している間はトランザクションの接続を持つので、同時の試行で DB の接続を使い切らず、ほかの処理に半分を残す。
func DefaultVerificationLimit(cpus int, maxConns int32) int {
	return max(1, min(cpus, int(maxConns)/2))
}

// DefaultVerificationWait は、パスワードを確認する順番を待つ時間の上限の既定値。
const DefaultVerificationWait = 3 * time.Second

// Logins は、パスワードでのログインを扱う (設計書 9.3、9.5)。
type Logins struct {
	clock        clock.Clock
	recorder     audit.Recorder
	logger       *slog.Logger
	sessions     *Sessions
	factors      *SecondFactors
	challengeTTL time.Duration
	// verifications は、パスワードを確認している数。Argon2id は 1 回で約 19 MiB のメモリと CPU を使うので、上限を設ける (#542)。
	verifications    chan struct{}
	verificationWait time.Duration
}

// NewLogins は Logins を返す。
func NewLogins(opts *LoginsOptions) *Logins {
	limit := opts.MaxConcurrentVerifications
	if limit <= 0 {
		limit = runtime.NumCPU()
	}
	l := &Logins{
		clock: opts.Clock, recorder: opts.Recorder, logger: opts.Logger,
		sessions: opts.Sessions, factors: opts.SecondFactors, challengeTTL: opts.ChallengeTTL,
		verifications: make(chan struct{}, limit), verificationWait: opts.VerificationWait,
	}
	if l.challengeTTL <= 0 {
		l.challengeTTL = DefaultChallengeTTL
	}
	if l.verificationWait <= 0 {
		l.verificationWait = DefaultVerificationWait
	}

	return l
}

// Beginner はトランザクションを始められるもの。*pgxpool.Pool が満たす。
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// throttleKey は、試行回数を数える単位と、待たせずに許す失敗の回数。
type throttleKey struct {
	key          string
	freeFailures int
}

// pairThrottleKey は、アカウントと IP の組の、試行回数を数えるキーを返す。
// ユーザー名は試行する人が自由に決められるので、文字の決まった IP を先に置き、IP に現れない / で区切る。
// 名前をどう付けても、ほかの IP の組のキーと同じにはならない。
// 送信元の IP が分からない試行は、IP を空にして、まとめて 1 つの組として数える。
func pairThrottleKey(username string, sourceIP netip.Addr) string {
	ip := ""
	if sourceIP.IsValid() {
		ip = throttleSource(sourceIP)
	}

	return "account-ip:" + ip + "/" + strings.ToLower(username)
}

// throttleSource は、試行回数を数えるときの送信元の IP の書き方を返す。sourceIP は有効なアドレスに限る。
// IPv4 射影の IPv6 アドレスは IPv4 アドレスに直す。1 台のホストが、アドレスの書き方を変えて別の回数を得ないようにする。
// IPv6 アドレスは、/64 のネットワークアドレスにまとめる (#2377)。1 つの /64 を持つホストは、その中でアドレスを変えられるので、
// アドレスごとに数えると、変えるたびに別の回数を得られる。ゾーン ID は外し、ネットワークアドレスは / を含まない書き方にする。
func throttleSource(sourceIP netip.Addr) string {
	ip := sourceIP.Unmap()
	if ip.Is4() {
		return ip.String()
	}
	prefix, err := ip.WithZone("").Prefix(ipv6ThrottlePrefix)
	if err != nil {
		return ip.String()
	}

	return prefix.Addr().String()
}

// throttleKeys は、試行回数を数える単位を返す。アカウントと IP の組と、IP の 2 つで数える。
// 存在しないユーザー名も名前と IP の組ごとに数える。IP の書き方は throttleSource で決める。
func throttleKeys(username string, sourceIP netip.Addr) []throttleKey {
	keys := []throttleKey{{key: pairThrottleKey(username, sourceIP), freeFailures: pairFreeFailures}}
	if sourceIP.IsValid() {
		keys = append(keys, throttleKey{key: "ip:" + throttleSource(sourceIP), freeFailures: ipFreeFailures})
	}

	return keys
}

// secondFactorThrottleKey は、ユーザー userID の第二要素の失敗を、IP を問わずに数えるキーを返す。
func secondFactorThrottleKey(userID uuid.UUID) throttleKey {
	return throttleKey{key: "2fa:" + userID.String(), freeFailures: secondFactorFreeFailures}
}

// Password は、ユーザー名とパスワードを確認する。
//
// 確認できても、セッションは作らない。パスワードでのログインには第二要素が必須なので (設計書 9.3)、
// 第二要素の確認を待つ Challenge を作り、そのトークンを返す。第二要素を確認するとセッションになる。
//
// 失敗は、アカウントと IP の組と、IP 単位で数え、続くと待ち時間を指数的に延ばす。
// ユーザーがいなくても、パスワードの検証と同じだけ時間をかけ、ユーザー名が存在するかを推測させない。
func (l *Logins) Password(ctx context.Context, db Database, username, secret string, client *ClientInfo) (string, *Challenge, error) {
	keys := throttleKeys(username, client.SourceIP)
	var (
		token     string
		challenge *Challenge
		invalid   bool
	)
	// 確認する順番は、トランザクションを始める前に取る (#2377)。順番を待つ間に DB の接続を持つと、同時の試行で DB のプールが埋まる。
	release, err := l.acquireVerification(ctx)
	if err != nil {
		return "", nil, err
	}
	defer release()
	// 時刻は、順番を待った後に取る。待つ前の時刻で判定すると、明けた待ち時間で待たせ、記録する待ち時間も短くなる。
	now := l.clock.Now()
	// 制限のキーのロック、待ち時間の確認、パスワードの検証、失敗の記録を、1 つのトランザクションで行う (#542)。
	// 検証の間はロックを持つので、同じ組か IP の次の試行は、この試行の失敗を見てから判定される。
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if err := lockThrottleKeys(ctx, tx, keys); err != nil {
			return err
		}
		if err := checkThrottleIn(ctx, tx, keys, now); err != nil {
			return err
		}

		q := sqlc.New(tx)
		user, err := q.GetUserByUsername(ctx, username)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("failed to get the user: %w", err)
		}
		// ユーザーがいなければ、user は空で、ハッシュも nil になる。
		hash := loginPasswordHash(&user)
		verification, err := verifyPassword(secret, hash)
		if err != nil {
			return err
		}
		if verification.OK {
			verification, err = reverifyPassword(ctx, tx, &user, secret, verification)
			if err != nil {
				return err
			}
			hash = loginPasswordHash(&user)
		}

		if !verification.OK {
			var userID *uuid.UUID
			if hash != nil {
				userID = &user.ID
			}
			invalid = true

			// 失敗は、ロールバックせずに数えて残す。
			return l.recordFailure(ctx, tx, keys, userID, username, client, now, actionLoginFailed, "password")
		}

		var rehashed *string
		if verification.NeedsRehash {
			encoded, err := password.Hash(secret)
			if err != nil {
				return err
			}
			rehashed = &encoded
		}
		token, challenge, err = l.succeed(ctx, tx, &user, rehashed, client, now)

		return err
	})
	if err != nil {
		return "", nil, err
	}
	if invalid {
		return "", nil, ErrInvalidCredentials
	}

	return token, challenge, nil
}

// reverifyPassword は、verification で確認できたユーザーの行をロックして user に読み直し、今も同じ結果になるかを確認する。
//
// 検証には時間がかかるので、ユーザーの行は検証した後にロックする。検証している間にパスワードを設定されたか、
// ユーザーを無効にされていれば、パスワードを間違えたときと同じく扱う。
// ロックした後に始まった設定と無効化は、Challenge がコミットされるのを待ってから、Challenge を消す。
//
// ハッシュだけが変わっていれば、変わった後のハッシュで検証し直す。ほかの端末からのログインが、同じパスワードのハッシュを
// 作り直しただけのときに、正しいパスワードを拒まないためである。ロックしたまま検証するのは、このときだけである。
func reverifyPassword(
	ctx context.Context, tx pgx.Tx, user *sqlc.User, secret string, verification *password.Verification,
) (*password.Verification, error) {
	verified := *user.PasswordHash
	locked, err := sqlc.New(tx).GetUserForUpdate(ctx, user.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("failed to lock the user: %w", err)
	}
	*user = locked
	current := loginPasswordHash(user)
	if current == nil {
		return &password.Verification{OK: false, NeedsRehash: false}, nil
	}
	if *current == verified {
		return verification, nil
	}

	return verifyPassword(secret, current)
}

// loginPasswordHash は、ログインで確認するパスワードのハッシュを返す。ユーザーが無効か、パスワードを持たなければ nil を返す。
func loginPasswordHash(user *sqlc.User) *string {
	if user.DisabledAt != nil {
		return nil
	}

	return user.PasswordHash
}

// acquireVerification は、パスワードを確認する順番を取り、空ける関数を返す。
// 同時に確認する数を抑え、順番を待ちきれなければ ThrottledError を返す (#542)。
func (l *Logins) acquireVerification(ctx context.Context) (func(), error) {
	// 空きがあると、select は取り消した要求でも順番を取りうるので、先に確認する。
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("failed to wait for a password verification: %w", err)
	}
	timer := time.NewTimer(l.verificationWait)
	defer timer.Stop()
	select {
	case l.verifications <- struct{}{}:
		return func() { <-l.verifications }, nil
	case <-timer.C:
		return nil, &ThrottledError{RetryAfter: concurrentAttemptWait}
	case <-ctx.Done():
		return nil, fmt.Errorf("failed to wait for a password verification: %w", ctx.Err())
	}
}

// verifyPassword は、パスワードがハッシュに一致するかを確認する。encoded が nil なら、同じだけ時間をかけて一致しないとする。
// 呼ぶ前に、acquireVerification で順番を取る。
func verifyPassword(secret string, encoded *string) (*password.Verification, error) {
	if encoded == nil {
		if err := password.VerifyDummy(secret); err != nil {
			return nil, err
		}

		return &password.Verification{OK: false, NeedsRehash: false}, nil
	}

	return password.Verify(secret, *encoded)
}

// lockThrottleKeys は、試行回数の制限のキーを、トランザクションの終わりまでロックする。
// ほかの試行がロックしていれば、待たずに ThrottledError を返す。待たせると、同時の試行が DB の接続を抱えたまま並ぶからである。
func lockThrottleKeys(ctx context.Context, tx pgx.Tx, keys []throttleKey) error {
	for _, key := range keys {
		locked, err := sqlc.New(tx).TryLockLoginKey(ctx, key.key)
		if err != nil {
			return fmt.Errorf("failed to lock the login throttle: %w", err)
		}
		if !locked {
			return &ThrottledError{RetryAfter: concurrentAttemptWait}
		}
	}

	return nil
}

// checkThrottleIn は、トランザクション tx の中で、待ち時間の中なら ThrottledError を返す。
func checkThrottleIn(ctx context.Context, tx pgx.Tx, keys []throttleKey, now time.Time) error {
	names := make([]string, 0, len(keys))
	for _, key := range keys {
		names = append(names, key.key)
	}
	throttles, err := sqlc.New(tx).GetLoginThrottles(ctx, names)
	if err != nil {
		return fmt.Errorf("failed to get the login throttles: %w", err)
	}
	var wait time.Duration
	for _, throttle := range throttles {
		wait = max(wait, throttle.LockedUntil.Sub(now))
	}
	if wait > 0 {
		return &ThrottledError{RetryAfter: wait}
	}

	return nil
}

// recordFailure は、失敗を数えて待ち時間を決め、action と、試した方式 method を監査ログに残す。
func (l *Logins) recordFailure(
	ctx context.Context,
	tx pgx.Tx,
	keys []throttleKey,
	userID *uuid.UUID,
	username string,
	client *ClientInfo,
	now time.Time,
	action, method string,
) error {
	q := sqlc.New(tx)
	if _, err := q.DeleteStaleLoginThrottles(ctx, sqlc.DeleteStaleLoginThrottlesParams{ResetBefore: now.Add(-throttleReset), Now: now}); err != nil {
		return fmt.Errorf("failed to delete stale login throttles: %w", err)
	}
	for _, key := range keys {
		failures, err := q.RecordLoginFailure(ctx, sqlc.RecordLoginFailureParams{Key: key.key, Now: now, ResetBefore: now.Add(-throttleReset)})
		if err != nil {
			return fmt.Errorf("failed to record the login failure: %w", err)
		}
		delay := throttleDelay(int(failures), key.freeFailures)
		if err := q.SetLoginLockedUntil(ctx, sqlc.SetLoginLockedUntilParams{Key: key.key, LockedUntil: now.Add(delay)}); err != nil {
			return fmt.Errorf("failed to throttle logins: %w", err)
		}
	}

	// ユーザーがいなければ、操作者は tenban にし、試したユーザー名を要約に残す。
	actor, targetID := audit.System("tenban"), ""
	if userID != nil {
		actor, targetID = audit.User(*userID), userID.String()
	}

	return l.recorder.Record(ctx, tx, &audit.Event{
		Actor:      actor,
		Action:     action,
		TargetType: loginAuditTarget,
		TargetID:   targetID,
		Summary:    map[string]any{summaryUsername: username, summaryMethod: method},
		SourceIP:   client.SourceIP,
		UserAgent:  client.UserAgent,
	})
}

// succeed は、第二要素の確認を待つ Challenge を作る。user の行をロックしてから呼ぶ。
// アカウントと IP の組の失敗の回数は、第二要素まで確認し終えてから消す (finish)。ここで消すと、パスワードの確認から
// やり直すたびに、第二要素を試せる回数が戻り、第二要素のコードを総当たりできてしまう。
// rehashed が nil でなければ、今のパラメーターで作り直したハッシュに置き換える。
func (l *Logins) succeed(
	ctx context.Context,
	tx pgx.Tx,
	user *sqlc.User,
	rehashed *string,
	client *ClientInfo,
	now time.Time,
) (string, *Challenge, error) {
	q := sqlc.New(tx)
	if rehashed != nil {
		if _, err := q.SetUserPassword(ctx, sqlc.SetUserPasswordParams{ID: user.ID, PasswordHash: rehashed, Now: now}); err != nil {
			return "", nil, fmt.Errorf("failed to rehash the password: %w", err)
		}
	}
	if _, err := q.DeleteExpiredLoginChallenges(ctx, now); err != nil {
		return "", nil, fmt.Errorf("failed to delete expired login challenges: %w", err)
	}

	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, fmt.Errorf("failed to generate a login token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	challenge := &Challenge{ID: id.New(), UserID: user.ID, ExpiresAt: now.Add(l.challengeTTL)}
	var sourceIP *netip.Addr
	if client.SourceIP.IsValid() {
		sourceIP = &client.SourceIP
	}
	err := q.InsertLoginChallenge(ctx, sqlc.InsertLoginChallengeParams{
		ID:        challenge.ID,
		TokenHash: hashToken(token),
		UserID:    user.ID,
		CreatedAt: now,
		ExpiresAt: challenge.ExpiresAt,
		UserAgent: client.UserAgent,
		SourceIP:  sourceIP,
	})
	if err != nil {
		return "", nil, fmt.Errorf("failed to create a login challenge: %w", err)
	}

	err = l.recorder.Record(ctx, tx, &audit.Event{
		Actor:      audit.User(user.ID),
		Action:     "user.password_verified",
		TargetType: loginAuditTarget,
		TargetID:   user.ID.String(),
		Summary:    map[string]any{"rehashed": rehashed != nil},
		SourceIP:   client.SourceIP,
		UserAgent:  client.UserAgent,
	})
	if err != nil {
		return "", nil, err
	}

	return token, challenge, nil
}
