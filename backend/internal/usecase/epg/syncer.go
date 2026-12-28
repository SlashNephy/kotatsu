// Package epg は、チューナーサーバーの EPG を DB に同期する (設計書 3.3)。
package epg

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
)

const (
	// DefaultFullSyncInterval は、全量を照合する間隔 (設計書 付録 A の初期値)。
	DefaultFullSyncInterval = 30 * time.Minute
	// 以下は、設計書 3.3 の「下限」「バックオフ」「1〜2 秒分をまとめる」を具体化した値で、付録 A には無い。
	// DefaultMinFullSyncInterval は、全量の照合の間隔の下限。再接続が続いても、これより短い間隔では照合しない。
	DefaultMinFullSyncInterval = time.Minute
	// DefaultBatchWindow は、イベントをまとめて反映するまでに待つ時間。
	DefaultBatchWindow = 1500 * time.Millisecond
	// DefaultBackoffInitial と DefaultBackoffMax は、失敗したときに待つ時間の最初と上限。失敗が続くと倍にしていく。
	DefaultBackoffInitial = time.Second
	DefaultBackoffMax     = 5 * time.Minute
	// DefaultStableAfter は、イベントストリームがこの時間より長く続いたら、接続が安定したとみなしてバックオフを戻す時間。
	DefaultStableAfter = time.Minute
)

// EventSource は、イベントストリームを開くチューナーサーバーの API。tunerserver.Client が満たす。
type EventSource interface {
	OpenEvents(ctx context.Context) (tunerserver.EventStream, error)
}

var _ EventSource = tunerserver.Client(nil)

// SyncerOptions は Syncer の設定。0 の項目は既定値にする。
type SyncerOptions struct {
	FullSyncInterval    time.Duration
	MinFullSyncInterval time.Duration
	BatchWindow         time.Duration
	BackoffInitial      time.Duration
	BackoffMax          time.Duration
	StableAfter         time.Duration
	// OnTunerEvent は、チューナーのイベントが届いたときに呼ぶ。チューナーの構成を取得し直させるのに使う。nil なら呼ばない。
	OnTunerEvent func()
	// OnFullSync は、全量の照合を終えたときに、終えた時刻を渡して呼ぶ。/metrics で同期の遅れを示すのに使う。nil なら呼ばない。
	OnFullSync func(at time.Time)
}

// Syncer は、全量の照合とイベントの購読を組み合わせて、EPG を同期し続ける (設計書 3.3)。
//
// イベントは「変化があった」という合図として扱い、変化のあったサービスの番組を取得し直して照合する。
// Mirakurun のイベントは取りこぼしや遅れがあり、番組の削除も届かないことがあるので、
// データの正しさは、接続したときと定期的に行う全量の照合で保証する。
type Syncer struct {
	reconciler *Reconciler
	events     EventSource
	clock      clock.Clock
	logger     *slog.Logger
	opts       SyncerOptions

	lastFullSync time.Time
}

// NewSyncer は Syncer を作る。opts は nil でもよい。
func NewSyncer(reconciler *Reconciler, events EventSource, clk clock.Clock, logger *slog.Logger, opts *SyncerOptions) *Syncer {
	o := SyncerOptions{
		FullSyncInterval:    DefaultFullSyncInterval,
		MinFullSyncInterval: DefaultMinFullSyncInterval,
		BatchWindow:         DefaultBatchWindow,
		BackoffInitial:      DefaultBackoffInitial,
		BackoffMax:          DefaultBackoffMax,
		StableAfter:         DefaultStableAfter,
		OnTunerEvent:        nil,
		OnFullSync:          nil,
	}
	if opts != nil {
		o.OnTunerEvent = opts.OnTunerEvent
		o.OnFullSync = opts.OnFullSync
		o.FullSyncInterval = cmpOr(opts.FullSyncInterval, o.FullSyncInterval)
		o.MinFullSyncInterval = cmpOr(opts.MinFullSyncInterval, o.MinFullSyncInterval)
		o.BatchWindow = cmpOr(opts.BatchWindow, o.BatchWindow)
		o.BackoffInitial = cmpOr(opts.BackoffInitial, o.BackoffInitial)
		o.BackoffMax = cmpOr(opts.BackoffMax, o.BackoffMax)
		o.StableAfter = cmpOr(opts.StableAfter, o.StableAfter)
	}

	return &Syncer{reconciler: reconciler, events: events, clock: clk, logger: logger, opts: o, lastFullSync: time.Time{}}
}

func cmpOr(v, fallback time.Duration) time.Duration {
	if v == 0 {
		return fallback
	}

	return v
}

// Run は、ctx が終わるまで同期を続ける。
// イベントを購読してから全量を照合し、その後はイベントを反映しつつ、定期的に全量を照合する。
// 失敗したら待ってから接続し直し、失敗が続くと待つ時間を延ばす。
func (s *Syncer) Run(ctx context.Context) error {
	backoff := s.opts.BackoffInitial
	for {
		stable, err := s.connect(ctx)
		// 止められて切れたのなら、失敗ではない。
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		if stable {
			backoff = s.opts.BackoffInitial
		}
		s.logger.WarnContext(ctx, "EPG sync is interrupted; reconnecting", slog.Any("error", err), slog.Duration("backoff", backoff))

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, s.opts.BackoffMax)
	}
}

// connect は、イベントの購読を始めてから全量を照合し、ストリームが切れるまで反映する。
// 照合してから購読すると、その間の変化がイベントで届かず、次の定期の照合まで反映されない。
// ストリームが StableAfter より長く続いたら stable を true にして返す。
func (s *Syncer) connect(ctx context.Context) (bool, error) {
	stream, err := s.events.OpenEvents(ctx)
	if err != nil {
		// イベントを購読できなくても、番組表は取得できることがある。
		_, syncErr := s.syncAllIfDue(ctx)

		return false, errors.Join(err, syncErr)
	}
	defer func() {
		_ = stream.Close()
	}()
	next, err := s.syncAllIfDue(ctx)
	if err != nil {
		return false, err
	}
	opened := s.clock.Now()
	err = s.consume(ctx, stream, next)

	return s.clock.Now().Sub(opened) >= s.opts.StableAfter, err
}

// syncAllIfDue は、前回から MinFullSyncInterval 以上たっていれば全量を照合し、次に照合するまでの時間を返す。
// たっていなければ、購読が切れていた間の変化を取りこぼさないよう、MinFullSyncInterval が過ぎるまでの残りを返す。
func (s *Syncer) syncAllIfDue(ctx context.Context) (time.Duration, error) {
	if !s.lastFullSync.IsZero() {
		if elapsed := s.clock.Now().Sub(s.lastFullSync); elapsed < s.opts.MinFullSyncInterval {
			return min(s.opts.MinFullSyncInterval-elapsed, s.opts.FullSyncInterval), nil
		}
	}

	return s.opts.FullSyncInterval, s.syncAll(ctx)
}

func (s *Syncer) syncAll(ctx context.Context) error {
	result, err := s.reconciler.SyncAll(ctx)
	if err != nil {
		return err
	}
	s.lastFullSync = s.clock.Now()
	s.logResult(ctx, "synced the whole EPG", result)
	if s.opts.OnFullSync != nil {
		s.opts.OnFullSync(s.lastFullSync)
	}

	return nil
}

// consume は、ストリームのイベントを BatchWindow ごとにまとめて反映する。全量の照合も、next の後と、その後は定期的に行う。
func (s *Syncer) consume(ctx context.Context, stream tunerserver.EventStream, next time.Duration) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	events := make(chan *tunerserver.Event)
	readErr := make(chan error, 1)
	go func() {
		readErr <- readEvents(ctx, stream, events)
	}()

	fullSync := time.NewTimer(next)
	defer fullSync.Stop()
	var flush <-chan time.Time
	batch := newEventBatch()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-readErr:
			// 切れる前に届いていたイベントは反映しておく。
			return errors.Join(err, s.apply(ctx, batch))
		case event := <-events:
			batch.add(event)
			if flush == nil {
				flush = time.After(s.opts.BatchWindow)
			}
		case <-flush:
			flush = nil
			if err := s.apply(ctx, batch); err != nil {
				return err
			}
			batch = newEventBatch()
		case <-fullSync.C:
			if err := s.syncAll(ctx); err != nil {
				// 溜まっていたイベントは反映されずに失われるので、つなぎ直したときに全量を照合させる (#2718)。
				s.lastFullSync = time.Time{}

				return err
			}
			fullSync.Reset(s.opts.FullSyncInterval)
			// 溜まっていたイベントの変化は、今の全量の照合で反映済みなので破棄する。
			// チューナーの構成は全量の照合の対象ではないので、チューナーのイベントだけは通知する。
			if batch.tuners && s.opts.OnTunerEvent != nil {
				s.opts.OnTunerEvent()
			}
			flush = nil
			batch = newEventBatch()
		}
	}
}

// apply は、まとめたイベントを反映する。番組表の全体が変わったかもしれないときは全量を、サービスが変わったときはサービスの一覧を、
// 番組が変わったときはそのサービスを照合する。サービスの一覧で、増えたか変わったサービスがあれば、そのサービスの番組も照合する。
// サービスのイベントでは、全量を照合しない (#2035)。番組の正しさは、定期的な全量の照合で保つ。
func (s *Syncer) apply(ctx context.Context, batch *eventBatch) error {
	if err := s.applyBatch(ctx, batch); err != nil {
		// 反映できなかったイベントは失われ、つなぎ直してもチューナーサーバーは送り直さない。
		// 全量の照合から下限の間隔が経っていなくても、つなぎ直したときに全量を照合させる (#2718)。
		s.lastFullSync = time.Time{}

		return err
	}

	return nil
}

// applyBatch は、apply の本体。
func (s *Syncer) applyBatch(ctx context.Context, batch *eventBatch) error {
	if batch.tuners && s.opts.OnTunerEvent != nil {
		s.opts.OnTunerEvent()
	}
	if batch.all {
		return s.syncAll(ctx)
	}
	if batch.services {
		result, changed, err := s.reconciler.SyncServiceList(ctx)
		if err != nil {
			return err
		}
		if result.changed() {
			s.logResult(ctx, "applied EPG service events", result)
		}
		for _, id := range changed {
			batch.serviceIDs[id] = struct{}{}
		}
	}
	if len(batch.serviceIDs) == 0 {
		return nil
	}

	result, err := s.reconciler.SyncServices(ctx, slices.Sorted(maps.Keys(batch.serviceIDs)))
	if err != nil {
		return err
	}
	s.logResult(ctx, "applied EPG events", result)

	return nil
}

func (s *Syncer) logResult(ctx context.Context, msg string, result *Result) {
	s.logger.InfoContext(ctx, msg,
		slog.Int("services_upserted", result.ServicesUpserted),
		slog.Int("services_presence_changed", result.ServicesPresenceChanged),
		slog.Int("programs_upserted", result.ProgramsUpserted),
		slog.Int("programs_deleted", result.ProgramsDeleted),
		slog.Int("programs_ended", result.ProgramsEnded),
		slog.Int64("version", result.Version))
}

// readEvents は、ストリームのイベントを events に送る。ストリームが終わったら、その理由を返す。
func readEvents(ctx context.Context, stream tunerserver.EventStream, events chan<- *tunerserver.Event) error {
	for {
		event, err := stream.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return errors.New("the event stream is closed")
			}

			return err
		}
		select {
		case events <- event:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// eventBatch は、反映を待つイベントをまとめたもの。
type eventBatch struct {
	// serviceIDs は、番組が変わったサービス。
	serviceIDs map[int64]struct{}
	// services は、サービスが変わったかどうか。サービスの一覧を照合する。
	services bool
	// all は、番組表の全体が変わったかもしれないかどうか。全量を照合する。
	all bool
	// tuners は、チューナーのイベントが届いたかどうか。
	tuners bool
}

func newEventBatch() *eventBatch {
	return &eventBatch{serviceIDs: map[int64]struct{}{}, services: false, all: false, tuners: false}
}

// add は、イベントから変化のあったものを読み取る。
func (b *eventBatch) add(event *tunerserver.Event) {
	switch event.Type {
	case tunerserver.EventTypeProgramCreated, tunerserver.EventTypeProgramUpdated, tunerserver.EventTypeProgramRemoved:
		b.serviceIDs[event.ServiceID] = struct{}{}
	case tunerserver.EventTypeServiceChanged:
		b.services = true
	case tunerserver.EventTypeEPGChanged:
		b.all = true
	case tunerserver.EventTypeTunerChanged:
		b.tuners = true
	}
}
