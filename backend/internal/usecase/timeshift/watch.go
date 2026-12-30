package timeshift

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"sync"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
)

const (
	// WatchNotifyChannel は、ライブ視聴が新しく始まったことを neko に通知する変更通知のチャンネル。
	WatchNotifyChannel = "timeshift_watches"
	// WatchLease は、視聴が続いているとみなす時間 (付録 A)。最後に配信を要求してからこの間は、録り続ける。
	// kyusu の経路では、一時停止するとセグメントを読まなくなるので、一時停止の間も録れるよう、見直しの間隔より長くする。
	WatchLease = 2 * time.Minute
	// WatchKeep は、視聴が終わってから、録ったバッファを残す時間 (付録 A)。同じサービスに戻ったら、続けて遡れる。
	WatchKeep = 5 * time.Minute
	// watchRefresh は、視聴が続いていることを DB に書く間隔。配信の要求が何度来ても、これより短い間隔では書かない。
	watchRefresh = 15 * time.Second
	// ViewLease は、tenban が配信を流しているとみなす期限の長さ (付録 A、#2664)。配信を流し終えたら tenban が自分で消すので、
	// 期限で消えるのは、tenban が落ちたときだけである。書き込みを 1 度逃しても期限が切れないよう、watchRefresh の 4 倍にする。
	// 期限が切れると、見ている最中に優先度が下がり、mikan がストリームを開き直して、バッファに穴が開く。
	ViewLease = time.Minute
	// StreamLinger は、TS の配信 (1 つのリクエストのまま続く) が終わってから、流し終えたとみなすまで待つ時間 (付録 A、#2664)。
	// ライブからバッファへシークすると、ライブの配信を閉じてからバッファの配信を開くので、その間に流し終えたとみなさないためである。
	// 長くすると、チャンネルを替えた後に、前のサービスのタイムシフトがチューナーを視聴の優先度で持つ時間が延びる。
	StreamLinger = 2 * time.Second
	// SegmentLinger は、HLS の配信 (セグメントごとの短いリクエスト) の最後のリクエストから、流し終えたとみなすまで待つ時間 (付録 A、#2664)。
	// kyusu がライブ視聴のセッションを止めるまでの時間 (kyusu.DefaultIdleTimeout) と同じにする。その間は kyusu がチューナーを持つので、
	// これより短くしても、チューナーは早く空かない。一時停止の間は、プレイヤーが 4 秒ごとに、1 分までセッションを残すよう求めるので、その間は流しているとみなす。
	SegmentLinger = 10 * time.Second
	// watchWriteLocks は、DB への書き込みを直列にするロックの数。サービスの ID をこの数で割った余りで選ぶ。
	watchWriteLocks = 64
	// watchSweepSize は、最後に書いた時刻の記録がこの数に達したら、古い記録を破棄する数。サービスの数より十分に大きくする。
	watchSweepSize = 1024
)

// WatchParser は、配信のパスの {id} から、サービス ID を返す。読めなければ false を返す。
type WatchParser func(id string) (int64, bool)

// Watches は、tenban で、ログインしたユーザーのライブ視聴が続いているサービスを記録する (設計書 5.7、#1408)。
// 記録するのはサービスと期限だけで、誰が見ているかは持たない。視聴している間だけ録る設定が切れていれば、何も書かない。
// 配信を今流しているサービスも記録し、流し終えたら消す (#2664)。視聴が続いているとみなす時間 (WatchLease) は、配信が終わっても残るので、
// 担当の優先度を視聴と同じにするのは、配信を流している間だけにする。
type Watches struct {
	pool    *pgxpool.Pool
	clock   clock.Clock
	logger  *slog.Logger
	refresh time.Duration
	// holder は、この tenban のプロセスの ID。配信を流している記録 (timeshift_viewers) を、ほかの tenban のものと分ける。
	holder uuid.UUID

	mu sync.Mutex
	// last は、サービスごとの、最後に DB に書いた時刻。
	last map[int64]time.Time
	// views は、この tenban が配信を流しているサービス。流し終えたとみなしたら消す。
	views map[int64]*view

	// writes は、サービスごとに、DB への書き込み (視聴の記録を書くのと、配信を流している記録を消すの) を直列にする。
	// 書くのは裏の goroutine なので、直列にしないと、流し終えて記録を消した後に、遅れた書き込みが届いて、誰も見ていない記録が残る。
	// 逆に、次の配信の書き込みが先に届いた後に、前の配信の分として記録を消してしまう。
	// ロックを取ってから views を見て、書くか消すかを決める。mu より先に取る。
	writes [watchWriteLocks]sync.Mutex
}

// view は、1 つのサービスの、この tenban が流している配信。
type view struct {
	// streams は、流している途中のリクエストの数。同じサービスを何人が見ていても、すべて終わるまで流し終えたとみなさない。
	streams int
	// lingerUntil は、流し終えたとみなしてよくなる時刻。終わったリクエストごとの、終わった時刻に待つ時間を足したもののうち、最も遅いもの。
	// HLS の配信が終わってから長く経っていれば、その後に終わる TS の配信は、TS の配信の待つ時間だけ待つ。
	lingerUntil time.Time
	// timer は、流し終えたとみなすまで待つタイマー。待っていなければ nil。
	timer *time.Timer
	// seq は、リクエストが始まるたびに進める番号。止めそこねたタイマーが、後から始まった配信を流し終えたとみなさないようにする。
	seq uint64
}

// NewWatches は Watches を返す。
func NewWatches(pool *pgxpool.Pool, clk clock.Clock, logger *slog.Logger) *Watches {
	return &Watches{
		pool: pool, clock: clk, logger: logger, refresh: watchRefresh, holder: id.New(),
		mu: sync.Mutex{}, last: map[int64]time.Time{}, views: map[int64]*view{}, writes: [watchWriteLocks]sync.Mutex{},
	}
}

// Track は、next の配信を流している間、サービスの視聴が続いていることを記録するハンドラーを返す。
// バッファへシークすると、ライブの配信は閉じてバッファの配信に替わるので、ライブとバッファの両方の配信に付ける。
// 署名付き URL の外部プレイヤーは遡れないので、数えない。
// linger は、このサービスのリクエストがすべて終わってから、流し終えたとみなすまで待つ時間 (StreamLinger、SegmentLinger)。
func (w *Watches) Track(parse WatchParser, linger time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		serviceID, ok := parse(r.PathValue("id"))
		if !ok || r.Method == http.MethodHead || auth.PrincipalFrom(r.Context()) == nil {
			next.ServeHTTP(rw, r)

			return
		}
		w.enter(serviceID)
		defer w.leave(context.WithoutCancel(r.Context()), serviceID, linger)
		w.touch(r.Context(), serviceID)
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		go w.keepTouching(ctx, serviceID)
		next.ServeHTTP(rw, r)
	})
}

// keepTouching は、ctx が終わるまで、視聴が続いていることを書き続ける。TS の配信は 1 つのリクエストのまま何時間も続く。
func (w *Watches) keepTouching(ctx context.Context, serviceID int64) {
	ticker := time.NewTicker(w.refresh)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.touch(ctx, serviceID)
		}
	}
}

// enter は、サービスのリクエストが始まったことを数える。流し終えたとみなすのを待っていたら、取りやめる。
func (w *Watches) enter(serviceID int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	v, ok := w.views[serviceID]
	if !ok {
		v = &view{streams: 0, lingerUntil: time.Time{}, timer: nil, seq: 0}
		w.views[serviceID] = v
	}
	v.streams++
	v.seq++
	if v.timer != nil {
		v.timer.Stop()
		v.timer = nil
	}
}

// leave は、サービスのリクエストが終わったことを数える。流している途中のリクエストがなくなったら、lingerUntil まで待ってから、流し終えたとみなす。
// linger は、このリクエストが終わってから待つ時間。ctx は、リクエストが終わった後も使うので、取り消しを引き継がないものを渡す。
func (w *Watches) leave(ctx context.Context, serviceID int64, linger time.Duration) {
	w.mu.Lock()
	defer w.mu.Unlock()
	v, ok := w.views[serviceID]
	if !ok {
		return
	}
	now := w.clock.Now()
	if until := now.Add(linger); until.After(v.lingerUntil) {
		v.lingerUntil = until
	}
	v.streams--
	if v.streams > 0 {
		return
	}
	seq := v.seq
	v.timer = time.AfterFunc(v.lingerUntil.Sub(now), func() { w.release(ctx, serviceID, seq) })
}

// release は、サービスの配信を流し終えたとみなし、配信を流している記録を消して、neko に通知する。
// neko は、ほかの tenban も流していなければ、担当の優先度を下げる。視聴が続いているとみなす期限 (WatchLease) は変えないので、録るのは続く。
// 待つ間に配信がまた始まっていたら (seq が進んでいたら)、何もしない。
func (w *Watches) release(ctx context.Context, serviceID int64, seq uint64) {
	w.mu.Lock()
	v, ok := w.views[serviceID]
	if !ok || v.streams > 0 || v.seq != seq {
		w.mu.Unlock()

		return
	}
	delete(w.views, serviceID)
	// 次に配信が始まったら、refresh を待たずに書く。
	delete(w.last, serviceID)
	w.mu.Unlock()

	// 遅れていた書き込みが終わるのを待ってから消す。待つ間に配信がまた始まっていたら、その配信の記録なので消さない。
	lock := w.writeLock(serviceID)
	lock.Lock()
	defer lock.Unlock()
	if w.viewing(serviceID) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, database.FallbackQueryTimeout)
	defer cancel()
	if err := w.unview(ctx, serviceID); err != nil {
		// 消せなかった行は、期限 (ViewLease) が過ぎたら neko が消す。
		w.logger.WarnContext(ctx, "failed to release the live viewing", slog.Int64("service_id", serviceID), slog.Any("error", err))
	}
}

// writeLock は、サービスの DB への書き込みを直列にするロックを返す。
func (w *Watches) writeLock(serviceID int64) *sync.Mutex {
	i := serviceID % watchWriteLocks
	if i < 0 {
		i += watchWriteLocks
	}

	return &w.writes[i]
}

// viewing は、この tenban がサービスの配信を流しているか、流し終えたとみなすのを待っているかを返す。
func (w *Watches) viewing(serviceID int64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.views[serviceID]

	return ok
}

// unview は、配信を流している記録を消し、消せたら neko に通知する。
func (w *Watches) unview(ctx context.Context, serviceID int64) error {
	n, err := sqlc.New(w.pool).DeleteTimeshiftViewer(ctx, sqlc.DeleteTimeshiftViewerParams{ServiceID: serviceID, Holder: w.holder})
	if err != nil {
		return fmt.Errorf("failed to delete the timeshift viewer: %w", err)
	}
	if n == 0 {
		return nil
	}
	if _, err := notify.Publish(ctx, w.pool, w.clock, WatchNotifyChannel); err != nil {
		return fmt.Errorf("failed to publish the timeshift watch: %w", err)
	}

	return nil
}

// touch は、前に書いてから refresh が過ぎていれば、視聴が続いていることを別の goroutine で書く。
// DB が詰まっても、配信を待たせないためである。書けなければ、次の要求で書き直す。
// HLS の要求はすぐ終わるので、要求が終わっても書き続けられるよう、ctx の取り消しは引き継がない。
func (w *Watches) touch(ctx context.Context, serviceID int64) {
	now := w.clock.Now()
	w.mu.Lock()
	if last, ok := w.last[serviceID]; ok && now.Sub(last) < w.refresh {
		w.mu.Unlock()

		return
	}
	// パスの ID は DB で確認する前のものなので、存在しない ID を並べられても増え続けないよう、間隔を過ぎた記録を破棄する。
	if len(w.last) >= watchSweepSize {
		maps.DeleteFunc(w.last, func(_ int64, at time.Time) bool { return now.Sub(at) >= w.refresh })
	}
	w.last[serviceID] = now
	w.mu.Unlock()

	go func() {
		// 流し終えたとみなして記録を消した後なら、書かない。書くと、誰も見ていない記録が、期限 (ViewLease) まで残る。
		lock := w.writeLock(serviceID)
		lock.Lock()
		defer lock.Unlock()
		if !w.viewing(serviceID) {
			return
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), database.FallbackQueryTimeout)
		defer cancel()
		if err := w.write(ctx, serviceID, now); err != nil {
			w.mu.Lock()
			delete(w.last, serviceID)
			w.mu.Unlock()
			w.logger.WarnContext(ctx, "failed to record the live viewing", slog.Int64("service_id", serviceID), slog.Any("error", err))
		}
	}()
}

// write は、視聴が続いていることと、配信を流していることを書く。視聴が新しく始まったか、どの tenban も流していなかったサービスを
// 流し始めたら、neko に通知する。
func (w *Watches) write(ctx context.Context, serviceID int64, now time.Time) error {
	started, err := sqlc.New(w.pool).TouchTimeshiftWatch(ctx, sqlc.TouchTimeshiftWatchParams{
		ServiceID: serviceID, WatchingUntil: now.Add(WatchLease), Now: now, Holder: w.holder, ActiveUntil: now.Add(ViewLease),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to touch the timeshift watch: %w", err)
	}
	if !started {
		return nil
	}
	if _, err := notify.Publish(ctx, w.pool, w.clock, WatchNotifyChannel); err != nil {
		return fmt.Errorf("failed to publish the timeshift watch: %w", err)
	}

	return nil
}

// ExtendWatch は、ライブ視聴を一時停止している間、サービスの視聴が続いているとみなす期限を、今から WatchLease まで延ばす (設計書 5.7、#3381)。
// 延ばしたかどうかを返す。視聴している間だけ録る設定が切れているか、視聴が続いていなければ、延ばさない。
// 配信は流していないので、担当の優先度は上げない。一時停止している間は、ほかの視聴にチューナーを譲る。
func ExtendWatch(ctx context.Context, db sqlc.DBTX, clk clock.Clock, serviceID int64) (bool, error) {
	now := clk.Now()
	n, err := sqlc.New(db).ExtendTimeshiftWatch(ctx, sqlc.ExtendTimeshiftWatchParams{ServiceID: serviceID, WatchingUntil: now.Add(WatchLease), Now: now})
	if err != nil {
		return false, fmt.Errorf("failed to extend the timeshift watch: %w", err)
	}

	return n > 0, nil
}

// syncWatched は、視聴の記録に合わせて、視聴している間だけ録るチャンネルを足し、消す。視聴が続いているサービスと、
// そのうち、どれかの tenban が配信を今流しているサービスの ID の集合を返す。
func syncWatched(ctx context.Context, q *sqlc.Queries, now time.Time) ([]*Channel, map[int64]bool, error) {
	if err := q.SyncWatchedTimeshiftChannels(ctx, now); err != nil {
		return nil, nil, fmt.Errorf("failed to sync the watched timeshift channels: %w", err)
	}
	keptAfter := now.Add(-WatchKeep)
	if err := q.DeleteUnwatchedTimeshiftChannels(ctx, keptAfter); err != nil {
		return nil, nil, fmt.Errorf("failed to delete the unwatched timeshift channels: %w", err)
	}
	if err := q.DeleteStaleTimeshiftWatches(ctx, keptAfter); err != nil {
		return nil, nil, fmt.Errorf("failed to delete the stale timeshift watches: %w", err)
	}
	if err := q.DeleteStaleTimeshiftViewers(ctx, now); err != nil {
		return nil, nil, fmt.Errorf("failed to delete the stale timeshift viewers: %w", err)
	}
	rows, err := q.ListWatchedTimeshiftChannels(ctx, now)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list the watched timeshift channels: %w", err)
	}
	watched := make([]*Channel, 0, len(rows))
	for _, row := range rows {
		watched = append(watched, &Channel{ServiceID: row.ServiceID, ChannelType: row.ChannelType, Channel: row.Channel})
	}
	viewedIDs, err := q.ListViewedTimeshiftServices(ctx, now)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list the viewed timeshift services: %w", err)
	}
	viewed := make(map[int64]bool, len(viewedIDs))
	for _, serviceID := range viewedIDs {
		viewed[serviceID] = true
	}

	return watched, viewed, nil
}
