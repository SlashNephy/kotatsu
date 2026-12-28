package recording

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/infra/registry"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
)

const (
	// DefaultLeaseTTL と DefaultRenewInterval は、mikan の担当のリースの有効期間と延長の間隔 (付録 A)。
	DefaultLeaseTTL      = 10 * time.Second
	DefaultRenewInterval = 3 * time.Second
	// DefaultAcquireInterval は、変更の通知がなくても、取れる担当を探す間隔。リースの切れた担当に気づくのに使う。
	DefaultAcquireInterval = 5 * time.Second
	// DefaultHandoverTimeout は、止まる mikan が、ほかの mikan がストリームを開くのを待つ時間の上限 (設計書 5.4)。
	// Kubernetes の既定の猶予 (30 秒) に収まるようにする。
	DefaultHandoverTimeout = 20 * time.Second
	// DefaultReleaseCooldown は、録画できずに担当を手放した mikan が、担当を取らずに待つ時間 (付録 A、#524)。
	// 待たないと、手放した担当を、自分ですぐに取得し直してしまう。
	DefaultReleaseCooldown = time.Minute
	// mikanRole は、録画のロールの名前。引き継ぐ mikan がいるかを、インスタンスの登録簿で検索するのに使う。
	mikanRole = "mikan"
)

var (
	// ErrLeaseLost は、担当のリースを失ったことを表す。ほかの mikan が録画を引き継いだので、書き込みをやめる。
	ErrLeaseLost = errors.New("the recording assignment lease was lost")
	// ErrHandedOver は、止まる mikan が、ほかの mikan にストリームを開いてもらい、録画を引き継いだことを表す (設計書 5.4)。
	ErrHandedOver = errors.New("the recording was handed over to another mikan")
	// ErrStopped は、mikan を止めるので、録画をやめたことを表す。引き継ぐ mikan がいなかったか、引き継ぎを待ちきれなかった。
	ErrStopped = errors.New("the mikan is stopping")
	// ErrResumeLater は、Session が予定の終わりの前に録画をやめたか、録画を終えられなかったので、担当を終わったことにせず、
	// 続きを録らせるか、録画を終えさせることを表す (#2195)。
	ErrResumeLater = errors.New("the recording stopped before it was finished; resume it later")
)

// Assignment は、mikan が取った担当。
type Assignment struct {
	ID            uuid.UUID
	ReservationID uuid.UUID
	// ServiceID は、タイムシフトの担当のサービス。録画の担当では 0。
	ServiceID int64
	// Priority は、チューナーサーバーに渡す優先度。
	Priority int
	// Generation は、取ったときの世代番号。
	Generation int64
	// HandedOver は、止まる mikan から引き継いだかどうか。引き継いだなら、古い mikan がまだ書いているので、録画は途切れていない。
	HandedOver bool
	// PreviousLeaseExpiresAt は、前の mikan のリースの期限。落ちた mikan の代わりに取ったとき、途切れた区間の始まりを見積もるのに使う。
	PreviousLeaseExpiresAt *time.Time
	// opening は、Session がこの担当のストリームを開き始めたかどうか。引き継ぐストリームがあるかの判断に使う (設計書 5.4)。
	opening atomic.Bool
}

// MarkOpening は、Session がこの担当のサービスストリームを開く前に呼ぶ。呼んだ後に止まる mikan は、ほかの mikan がストリームを開くまで待つ。
// 呼ぶ前 (予定の開始の前で待っている間) に止まる mikan は、引き継ぐストリームがないので、ほかの mikan が担当を取った時点で止まる。
func (a *Assignment) MarkOpening() {
	a.opening.Store(true)
}

// Session は、1 つの担当の録画を行い、録画を終えたら返る。
// ctx は、リースを失ったとき (原因は ErrLeaseLost) と、mikan を止めるときに終わる。そのときは、書き込みをやめてすぐに返す。
type Session func(ctx context.Context, assignment *Assignment) error

// WorkerOptions は Worker の設定。0 の項目は既定値にする。
type WorkerOptions struct {
	LeaseTTL        time.Duration
	RenewInterval   time.Duration
	AcquireInterval time.Duration
	HandoverTimeout time.Duration
	// ReleaseCooldown は、録画できずに担当を手放した後、担当を取らずに待つ時間。
	ReleaseCooldown time.Duration
	// DatabaseTimeout は、担当の行などを読み書きするときに、1 回に DB を待つ上限。リースの延長は、RenewInterval で打ち切る。
	DatabaseTimeout time.Duration
	// DatabaseClock は、リースの期限を、mikan の時計ではなく DB の時刻で決めるかどうか (#526)。
	// mikan を複数のマシンで動かすと、時計がずれる。テストで時計を動かすときは false にする。
	DatabaseClock bool
	// PollOnly は、変更の通知を LISTEN で受けずに、ポーリングだけで知るかどうか。
	PollOnly     bool
	PollInterval time.Duration
	// DeferAcquire は、担当を取らずに、ほかの mikan に任せるかどうかを返す (#2195)。nil なら、いつも取る。
	DeferAcquire DeferFunc
	// OnCooldown は、録画できずに担当を手放し、until まで担当を取らずにいるときに呼ぶ (#2200)。nil なら呼ばない。
	// ほかの mikan が、取らずにいる mikan を、担当を任せる先に数えないよう、登録簿に書くのに使う。
	OnCooldown func(ctx context.Context, until time.Time) error
}

// DeferFunc は、担当を取らずに、ほかの mikan に任せるかどうかを返す。
type DeferFunc func(ctx context.Context) (bool, error)

// Worker は、mikan で、担当を取り、リースを延長しながら Session で録画する (設計書 1.5)。
// 複数の mikan が動いていても、1 つの担当を取れるのは 1 台だけである。
type Worker struct {
	pool    *pgxpool.Pool
	leases  LeaseStore
	clock   clock.Clock
	holder  uuid.UUID
	logger  *slog.Logger
	session Session
	opts    WorkerOptions

	mu     sync.Mutex
	active map[uuid.UUID]*activeSession
	// cooldownUntil は、録画できずに担当を手放したので、担当を取らない期限 (#524)。
	cooldownUntil atomic.Pointer[time.Time]
	// cooldownMu は、期限を確認して担当を取る間と、期限を決めて担当を手放す間を、互いに待たせる。
	// 取る側が期限を確認した後に手放されると、手放したばかりの担当を、期限の前に取得し直してしまう。
	cooldownMu sync.Mutex
	// deferring は、DeferAcquire で、担当を取らずにいるかどうか。変わったときだけログに出す。
	deferring atomic.Bool
}

// NewWorker は Worker を返す。holder は、この mikan のインスタンスの ID。opts は nil でもよい。
func NewWorker(pool *pgxpool.Pool, clk clock.Clock, holder uuid.UUID, logger *slog.Logger, session Session, leases LeaseStore, opts *WorkerOptions) *Worker {
	o := WorkerOptions{
		LeaseTTL: DefaultLeaseTTL, RenewInterval: DefaultRenewInterval, AcquireInterval: DefaultAcquireInterval,
		HandoverTimeout: DefaultHandoverTimeout, ReleaseCooldown: DefaultReleaseCooldown, DatabaseTimeout: DefaultDatabaseTimeout, DatabaseClock: false, PollOnly: false, PollInterval: notify.DefaultPollInterval,
		DeferAcquire: nil, OnCooldown: nil,
	}
	if opts != nil {
		o = WorkerOptions{
			LeaseTTL:        orDefault(opts.LeaseTTL, o.LeaseTTL),
			RenewInterval:   orDefault(opts.RenewInterval, o.RenewInterval),
			AcquireInterval: orDefault(opts.AcquireInterval, o.AcquireInterval),
			HandoverTimeout: orDefault(opts.HandoverTimeout, o.HandoverTimeout),
			ReleaseCooldown: orDefault(opts.ReleaseCooldown, o.ReleaseCooldown),
			DatabaseTimeout: orDefault(opts.DatabaseTimeout, o.DatabaseTimeout),
			DatabaseClock:   opts.DatabaseClock,
			PollOnly:        opts.PollOnly,
			PollInterval:    orDefault(opts.PollInterval, o.PollInterval),
			DeferAcquire:    opts.DeferAcquire,
			OnCooldown:      opts.OnCooldown,
		}
	}

	return &Worker{
		pool: pool, leases: &timeoutLeases{LeaseStore: leases, timeout: o.DatabaseTimeout}, clock: clk, holder: holder, logger: logger, session: session, opts: o,
		mu: sync.Mutex{}, active: map[uuid.UUID]*activeSession{}, cooldownUntil: atomic.Pointer[time.Time]{}, cooldownMu: sync.Mutex{},
		deferring: atomic.Bool{},
	}
}

// activeSession は、録画している担当と、その Session を止める関数。
type activeSession struct {
	assignment *Assignment
	cancel     context.CancelCauseFunc
	// handingOver は、引き継ぎ待ちかどうか。引き継ぎ待ちの間は、世代が進んでリースを延長できなくても、ストリームを閉じない。
	handingOver atomic.Bool
	// done は、Session が返ったら閉じる。引き継ぎを待つ間に録画を終えたら、待つのをやめる。
	done chan struct{}
	// unreachableSince は、リースの延長が DB に届かなくなった時刻。届いている間は nil (#1073)。
	unreachableSince atomic.Pointer[time.Time]
}

// Run は、ctx が終わるまで、担当の行が変わったときと AcquireInterval ごとに、取れる担当をすべて取って録画する。
//
// ctx が終わったら、録画を引き継ぐ (設計書 5.4)。ほかの mikan が動いていれば、担当に引き継ぎ待ちのフラグを立て、
// ほかの mikan がストリームを開くまで録り続けてから止める。いなければ、担当を手放してすぐに止め、再起動した mikan に続きを任せる。
// どちらも、担当は終わったことにしない。Session がすべて返るまで待つ。
func (w *Worker) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	// Session は、ctx が終わっても、引き継ぎを終えるまで録り続けるので、ctx とは別に止める。
	sessionsCtx, stopSessions := context.WithCancel(context.WithoutCancel(ctx))
	defer stopSessions()

	err := notify.Loop(ctx, w.pool, w.logger, &notify.LoopOptions{
		Channels: []string{w.leases.Channel()},
		Debounce: 0,
		Interval: w.opts.AcquireInterval,
		Watcher:  notify.WatcherOptions{UseListen: !w.opts.PollOnly, PollInterval: w.opts.PollInterval},
	}, func(ctx context.Context) {
		for {
			assignment, ok, err := w.acquireUnlessCoolingDown(ctx)
			if err != nil {
				if ctx.Err() == nil {
					w.logger.WarnContext(ctx, "failed to acquire an assignment", slog.Any("error", err))
				}

				return
			}
			if !ok {
				return
			}
			// 止めるときに引き継ぎから漏れないよう、Session を始める前に、録画している担当に載せる。
			active, sessionCtx := w.register(sessionsCtx, assignment)
			wg.Go(func() {
				w.record(sessionCtx, active)
			})
		}
	})
	w.handOverAll(sessionsCtx, &wg)
	wg.Wait()

	return err
}

// DatabaseUnreachableFor は、録っている担当のうち、リースの延長がいちばん長く DB に届いていないものの、届かなくなってからの時間を返す。
// どれも届いていれば 0 を返す (#1073)。
func (w *Worker) DatabaseUnreachableFor() time.Duration {
	now := w.clock.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	var longest time.Duration
	for _, active := range w.active {
		if since := active.unreachableSince.Load(); since != nil {
			longest = max(longest, now.Sub(*since))
		}
	}

	return longest
}

// acquireUnlessCoolingDown は、録画できずに担当を手放した後のしばらくの間でなければ、担当を取る (#524)。
// 手放している途中に取らないよう、期限を確認してから取り終えるまで、手放す側を待たせる。
func (w *Worker) acquireUnlessCoolingDown(ctx context.Context) (*Assignment, bool, error) {
	w.cooldownMu.Lock()
	defer w.cooldownMu.Unlock()
	if until := w.cooldownUntil.Load(); until != nil && w.clock.Now().Before(*until) {
		return nil, false, nil
	}
	if w.deferAcquire(ctx) {
		return nil, false, nil
	}

	return w.acquire(ctx)
}

// deferAcquire は、DeferAcquire で、担当を取らずにほかの mikan に任せるかを決める (#2195)。
// 決められなければ、取る。取らないと、どの mikan も録らないことがある。録っている担当は手放さない。
func (w *Worker) deferAcquire(ctx context.Context) bool {
	if w.opts.DeferAcquire == nil {
		return false
	}
	checkCtx, cancel := context.WithTimeout(ctx, w.opts.DatabaseTimeout)
	defer cancel()
	deferring, err := w.opts.DeferAcquire(checkCtx)
	switch {
	case err != nil && ctx.Err() != nil:
		// 止めるときは、取らない。取りに行っても、ctx が終わっているので取れない。
		return true
	case err != nil:
		w.logger.WarnContext(ctx, "failed to check whether to leave the assignments to another mikan; acquiring them", slog.Any("error", err))
		deferring = false
	}
	if w.deferring.Swap(deferring) != deferring {
		if deferring {
			w.logger.WarnContext(ctx, "the database schema is newer than this binary supports; leaving new assignments to an up-to-date mikan")
		} else {
			w.logger.InfoContext(ctx, "acquiring assignments again")
		}
	}

	return deferring
}

// handOverAll は、録画しているすべての担当を、ほかの mikan に引き継ぐか、手放す。
func (w *Worker) handOverAll(ctx context.Context, wg *sync.WaitGroup) {
	w.mu.Lock()
	sessions := make([]*activeSession, 0, len(w.active))
	for _, active := range w.active {
		sessions = append(sessions, active)
	}
	w.mu.Unlock()
	if len(sessions) == 0 {
		return
	}
	peers, err := w.peers(ctx)
	if err != nil {
		w.logger.WarnContext(ctx, "failed to find another mikan; stopping without handover", slog.Any("error", err))
	}
	for _, active := range sessions {
		wg.Go(func() {
			w.handOver(ctx, active, peers > 0)
		})
	}
}

// peers は、動いているほかの mikan の数を返す。
func (w *Worker) peers(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, w.opts.DatabaseTimeout)
	defer cancel()

	return AlivePeers(w.pool, w.clock, w.holder)(ctx)
}

// DeferToCompatiblePeers は、このバイナリが知る最新のマイグレーションのバージョン latest が、DB に記録した動かしてよいバイナリの下限より古く、
// 下限を満たすバイナリの mikan がほかに動いていれば、担当を取らずに任せる DeferFunc を返す (#2195、設計書 11.4)。
// ローリング更新で、古いバイナリが新しいスキーマで録画を引き継ぐと、消えたカラムを読んで失敗することがある。
// 下限を満たす mikan がいなければ、取る。任せる先がなければ、古いバイナリでも録るほうがよい。
// 録画できずに担当を手放し、担当を取らずにいる mikan も、任せる先に数えない (#2200)。
func DeferToCompatiblePeers(pool *pgxpool.Pool, clk clock.Clock, holder uuid.UUID, latest int64) DeferFunc {
	return func(ctx context.Context) (bool, error) {
		now := clk.Now()
		row, err := sqlc.New(pool).GetAcquireCompatibility(ctx, sqlc.GetAcquireCompatibilityParams{
			Role: mikanRole, AliveSince: now.Add(-registry.AliveTTL), Holder: holder, Now: now,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("failed to get the schema compatibility: %w", err)
		}

		return latest < row.MinBinaryVersion && row.CompatiblePeers > 0, nil
	}
}

// PauseAcquiring は、mikan holder が until まで担当を取らずにいることを、登録簿に書く関数を返す (#2200)。
// WorkerOptions.OnCooldown に渡す。
func PauseAcquiring(pool *pgxpool.Pool, holder uuid.UUID) func(ctx context.Context, until time.Time) error {
	return func(ctx context.Context, until time.Time) error {
		if err := sqlc.New(pool).SetInstanceAcquirePausedUntil(ctx, sqlc.SetInstanceAcquirePausedUntilParams{
			PausedUntil: &until, ID: holder, Role: mikanRole,
		}); err != nil {
			return fmt.Errorf("failed to record the acquire pause: %w", err)
		}

		return nil
	}
}

// AlivePeers は、インスタンスの登録簿から、holder のほかに動いている mikan の数を返す PeersFunc を返す。
func AlivePeers(pool *pgxpool.Pool, clk clock.Clock, holder uuid.UUID) PeersFunc {
	return func(ctx context.Context) (int, error) {
		instances, err := sqlc.New(pool).ListAliveInstances(ctx, sqlc.ListAliveInstancesParams{
			Role: mikanRole, AliveSince: clk.Now().Add(-registry.AliveTTL),
		})
		if err != nil {
			return 0, fmt.Errorf("failed to list alive mikan instances: %w", err)
		}
		n := 0
		for i := range instances {
			if instances[i].ID != holder {
				n++
			}
		}

		return n, nil
	}
}

// handOver は、1 つの担当を、ほかの mikan に引き継ぐ。引き継げなければ、担当を手放して止める。
func (w *Worker) handOver(ctx context.Context, active *activeSession, hasPeers bool) {
	a := active.assignment
	logger := w.logger.With(slog.String("assignment_id", a.ID.String()), slog.Int64("generation", a.Generation))
	if hasPeers {
		// フラグを立てたら、ほかの mikan はすぐに担当を取り、世代を進める。フラグを立ててから引き継ぎ待ちにすると、その間のリースの延長が
		// 世代が進んだのを見て、リースを失ったものとして録画を止めてしまうので、先に引き継ぎ待ちにする (#1673)。
		active.handingOver.Store(true)
		marked, err := w.markHandover(ctx, a)
		if err != nil {
			logger.WarnContext(ctx, "failed to mark the recording for handover", slog.Any("error", err))
		}
		active.handingOver.Store(marked)
		if marked {
			logger.InfoContext(ctx, "waiting for another mikan to take over the recording")
			if w.waitForSuccessor(ctx, active) {
				logger.InfoContext(ctx, "another mikan took over the recording")
				active.cancel(ErrHandedOver)

				return
			}
			logger.WarnContext(ctx, "no mikan took over the recording in time")
		}
	}
	// 引き継ぐ mikan がいなければ、録画を止め、再起動した mikan がすぐに取れるよう、担当を手放す。
	// 先に手放すと、止めるまでの間にリースの延長に失敗し、リースを失ったものとして止まるので、止めてから手放す。
	active.cancel(ErrStopped)
	<-active.done
	err := w.leases.Release(ctx, w.clock.Now(), a, w.holder)
	if err != nil {
		logger.WarnContext(ctx, "failed to release the assignment", slog.Any("error", err))
	}
}

// markHandover は、担当に引き継ぎ待ちのフラグを立て、ほかの mikan に通知する。
func (w *Worker) markHandover(ctx context.Context, a *Assignment) (bool, error) {
	return w.leases.MarkHandover(ctx, w.clock, a, w.holder)
}

// waitForSuccessor は、ほかの mikan が担当を取ってストリームを開くまで、HandoverTimeout の間待つ。開いたら true を返す。
// 待つ間に録画を終えたら、引き継ぐものがないので true を返す。
// この mikan がストリームを開き始めていなければ (予定の開始の前で待っている)、ほかの mikan が担当を取った時点で true を返す。
// 引き継ぐストリームがないので、待っても欠けは防げない。ほかの mikan も予定の開始まで開かないので、待つと上限まで止まれない。
func (w *Worker) waitForSuccessor(ctx context.Context, active *activeSession) bool {
	a := active.assignment
	// 確認する問い合わせが返らなくても、上限で待つのをやめる。
	ctx, cancel := context.WithTimeout(ctx, w.opts.HandoverTimeout)
	defer cancel()
	ticker := time.NewTicker(w.opts.RenewInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-active.done:
			return true
		case <-ticker.C:
		}
		stream, err := w.leases.Stream(ctx, a.ID)
		if err != nil {
			w.logger.WarnContext(ctx, "failed to check the handover", slog.Any("error", err))

			continue
		}
		if stream.StreamGeneration > a.Generation {
			return true
		}
		if stream.Generation > a.Generation && !a.opening.Load() {
			return true
		}
	}
}

// leaseNow は、担当のリースの期限を決める時刻を返す。DatabaseClock なら DB の時刻、そうでなければこの mikan の時計 (#526)。
func (w *Worker) leaseNow(ctx context.Context) (time.Time, error) {
	if !w.opts.DatabaseClock {
		return w.clock.Now(), nil
	}
	now, err := sqlc.New(w.pool).GetDatabaseNow(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("failed to get the database time: %w", err)
	}

	return now, nil
}

// renewLease は、担当のリースを、leaseNow から LeaseTTL 後まで延ばす。延ばせた行の数を返す。
// DB への接続が応答のないまま詰まっても、延長のループが止まらないよう、RenewInterval で打ち切る。
func (w *Worker) renewLease(ctx context.Context, assignment *Assignment) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, w.opts.RenewInterval)
	defer cancel()
	now, err := w.leaseNow(ctx)
	if err != nil {
		return 0, err
	}

	return w.leases.Renew(ctx, assignment, w.holder, now, now.Add(w.opts.LeaseTTL))
}

// acquire は、取れる担当を 1 つ取る。なければ false を返す。
func (w *Worker) acquire(ctx context.Context) (*Assignment, bool, error) {
	nowCtx, cancel := context.WithTimeout(ctx, w.opts.DatabaseTimeout)
	defer cancel()
	now, err := w.leaseNow(nowCtx)
	if err != nil {
		return nil, false, err
	}

	return w.leases.Acquire(ctx, w.holder, now, now.Add(w.opts.LeaseTTL), w.activeIDs())
}

// activeIDs は、この mikan が録っている担当の ID を返す。
func (w *Worker) activeIDs() []uuid.UUID {
	w.mu.Lock()
	defer w.mu.Unlock()
	ids := make([]uuid.UUID, 0, len(w.active))
	for id := range w.active {
		ids = append(ids, id)
	}

	return ids
}

// register は、担当を、録画している担当に載せ、その Session の context を返す。
func (w *Worker) register(ctx context.Context, assignment *Assignment) (*activeSession, context.Context) {
	sessionCtx, cancel := context.WithCancelCause(ctx)
	active := &activeSession{
		assignment: assignment, cancel: cancel, handingOver: atomic.Bool{}, done: make(chan struct{}), unreachableSince: atomic.Pointer[time.Time]{},
	}
	w.mu.Lock()
	w.active[assignment.ID] = active
	w.mu.Unlock()

	return active, sessionCtx
}

// record は、リースを延長しながら Session で録画し、録画を終えたら担当を終わったことにする。
// sessionCtx は、register が返した Session の context。
func (w *Worker) record(sessionCtx context.Context, active *activeSession) {
	assignment, cancel := active.assignment, active.cancel
	// Session を止めた後も、担当を終わったことにするため、止まらない context を使う。
	ctx := context.WithoutCancel(sessionCtx)
	logger := w.logger.With(slog.String("assignment_id", assignment.ID.String()), slog.Int64("generation", assignment.Generation))
	// 同じ Worker で、録画の担当でも、タイムシフトの担当でも録る。録画は予約、タイムシフトはサービスに紐づく。
	if assignment.ServiceID != 0 {
		logger = logger.With(slog.Int64("service_id", assignment.ServiceID))
	} else {
		logger = logger.With(slog.String("reservation_id", assignment.ReservationID.String()))
	}
	defer cancel(nil)
	defer func() {
		w.mu.Lock()
		delete(w.active, assignment.ID)
		w.mu.Unlock()
		close(active.done)
	}()
	renewDone := make(chan struct{})
	go func() {
		defer close(renewDone)
		w.renew(sessionCtx, active, logger)
	}()

	err := w.session(sessionCtx, assignment)
	cancel(nil)
	<-renewDone
	switch cause := context.Cause(sessionCtx); {
	case errors.Is(cause, ErrLeaseLost):
		logger.WarnContext(ctx, "stopped recording; another mikan took over the assignment", domain.InvariantStaleGenerationRejected.Attr())

		return
	case errors.Is(cause, ErrHandedOver), errors.Is(cause, ErrStopped):
		// 止めるときは、担当の行を残し、ほかの mikan か、再起動した mikan に続きを任せる (設計書 5.4)。
		return
	case errors.Is(err, ErrRecorderUnavailable):
		w.release(ctx, assignment, logger, err)

		return
	case errors.Is(err, ErrResumeLater):
		// 録画をやめたか、終えられなかったので、終わったことにせず、担当を手放して、ほかの mikan か、この mikan が続きを録るか、
		// 録画を終える (#2195)。終わったことにすると、録画は録画中のまま残り、neko が失敗にする。
		logger.WarnContext(ctx, "recording session failed before the recording was finished; releasing the assignment to resume", slog.Any("error", err))
		if err := w.leases.Release(ctx, w.clock.Now(), assignment, w.holder); err != nil {
			logger.WarnContext(ctx, "failed to release the assignment", slog.Any("error", err))
		}

		return
	case err != nil:
		logger.WarnContext(ctx, "recording session failed", slog.Any("error", err))
	}
	deleted, err := w.leases.DeleteUnrecorded(ctx, assignment, w.holder)
	if err != nil {
		// 終わったことにすると、予約を有効に戻しても書き直せないので、そのままにする。リースが切れれば、ほかの mikan が取得し直す。
		logger.WarnContext(ctx, "failed to delete the unrecorded assignment", slog.Any("error", err))

		return
	}
	if deleted > 0 {
		// 録画を始めずに終えた。有効に戻せば、次の見直しで書き直せるよう、消す (#523)。
		return
	}
	n, err := w.leases.Finish(ctx, w.clock.Now(), assignment, w.holder)
	if err != nil {
		logger.WarnContext(ctx, "failed to finish the assignment", slog.Any("error", err))

		return
	}
	if n == 0 && !w.assignmentDeleted(ctx, assignment.ID, logger) {
		logger.WarnContext(ctx, "the assignment was taken over before it finished", domain.InvariantStaleGenerationRejected.Attr())
	}
}

// release は、録画できない理由がこの mikan にあるので、担当を手放し、しばらく担当を取らない (#524)。
// ほかの mikan が取って録画する。ほかの mikan がいなければ、待った後に自分で取得し直す。
func (w *Worker) release(ctx context.Context, assignment *Assignment, logger *slog.Logger, cause error) {
	logger.WarnContext(ctx, "released the assignment; this mikan is unable to record", slog.Any("error", cause))
	w.cooldownMu.Lock()
	defer w.cooldownMu.Unlock()
	until := w.clock.Now().Add(w.opts.ReleaseCooldown)
	w.cooldownUntil.Store(&until)
	// 手放す前に、取らずにいる期限を書く。手放した担当を、古いバイナリの mikan がこの mikan に任せて取らずにいないようにする (#2200)。
	if w.opts.OnCooldown != nil {
		pauseCtx, cancel := context.WithTimeout(ctx, w.opts.DatabaseTimeout)
		if err := w.opts.OnCooldown(pauseCtx, until); err != nil {
			logger.WarnContext(ctx, "failed to record that this mikan is not acquiring assignments", slog.Any("error", err))
		}
		cancel()
	}
	err := w.leases.ReleaseUnrecordable(ctx, w.clock.Now(), assignment, w.holder)
	if err != nil {
		logger.WarnContext(ctx, "failed to release the assignment", slog.Any("error", err))
	}
}

// renew は、ctx が終わるまで、RenewInterval ごとにリースを延長する。
// ほかの mikan が取ったと分かったら、ErrLeaseLost で録画を止める。
// 延長できない間は、リースの期限が過ぎても録画を止めない。ほかの mikan が担当を取れば世代番号が進むので、
// 延長できるようになってから、取られたかどうかが分かる (設計書 1.5、#1073)。DB に届いた後のエラー (ロックの待ちの打ち切り、
// ローリング更新で古いバイナリと新しいスキーマが重なったときのエラーなど) でも同じにする (#2195)。期限で止めると、
// ほかの mikan が取るまでの間が欠け、どの mikan も延長できなければ、録画を失う。
func (w *Worker) renew(ctx context.Context, active *activeSession, logger *slog.Logger) {
	assignment, cancel := active.assignment, active.cancel
	ticker := time.NewTicker(w.opts.RenewInterval)
	defer ticker.Stop()
	// unreachableSince は、延長できなくなった時刻。延長できている間はゼロ値。
	var unreachableSince time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		// 書き続けてよいかは、この mikan の時計で決める。DB の期限は、DB の時刻で決める (#526)。
		now := w.clock.Now()
		n, err := w.renewLease(ctx, assignment)
		switch {
		case err != nil && ctx.Err() != nil:
			return
		case err != nil:
			if unreachableSince.IsZero() {
				unreachableSince = now
				since := unreachableSince
				active.unreachableSince.Store(&since)
				logger.WarnContext(ctx, "failed to renew the assignment lease; keep recording until it can be renewed", slog.Any("error", err),
					slog.Bool("database_unreachable", database.IsUnavailable(err)))
			} else {
				logger.DebugContext(ctx, "failed to renew the assignment lease", slog.Any("error", err))
			}

			continue
		}
		recovered := !unreachableSince.IsZero()
		if recovered {
			logger.InfoContext(ctx, "renewed the assignment lease again", slog.Duration("unreachable", now.Sub(unreachableSince)))
			unreachableSince = time.Time{}
			active.unreachableSince.Store(nil)
		}
		switch {
		case n == 0 && active.handingOver.Load():
			// 引き継ぎ待ちの間に世代が進んだのは、ほかの mikan が取ったからである。ストリームを開くまで録り続ける。
			return
		case n == 0 && w.assignmentDeleted(ctx, assignment.ID, logger):
			// 録画中に予約が消され、担当の行も一緒に消えた。録画は、予約を読み直したときに中止として終える。
			// タイムシフトでは、neko が担当の行を消した。Session が、担当の行を確認して止まる。
			logger.InfoContext(ctx, "the assignment was deleted")

			return
		case n == 0 && recovered:
			// 延長できない間に期限が切れ、延長できるようになった直後に、ほかの mikan が先に取った。この mikan は落ちていないので、
			// 引き継ぎと同じく、新しい mikan がストリームを開くまで録り続けてから止め、欠けないようにする。
			logger.InfoContext(ctx, "another mikan took the assignment while the database was unreachable; recording until it opens the stream")
			w.waitForSuccessor(ctx, active)
			cancel(ErrLeaseLost)

			return
		case n == 0:
			cancel(ErrLeaseLost)

			return
		}
	}
}

// assignmentDeleted は、担当の行が DB から消えたかどうかを返す。確認できなければ、消えていないとみなす。
func (w *Worker) assignmentDeleted(ctx context.Context, id uuid.UUID, logger *slog.Logger) bool {
	exists, err := w.leases.Exists(ctx, id)
	if err != nil {
		logger.WarnContext(ctx, "failed to check the assignment", slog.Any("error", err))

		return false
	}

	return !exists
}

// orDefault は、v が 0 以下なら d を返す。
func orDefault(v, d time.Duration) time.Duration {
	if v > 0 {
		return v
	}

	return d
}
