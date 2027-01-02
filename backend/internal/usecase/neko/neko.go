// Package neko は neko (scheduler) のロールを実装する。
//
// neko は全体を見て結果を一つに決める処理を担うので、アクティブにするのは 1 台だけにする (設計書 1.3)。
// 複数のインスタンスを起動しても、名前 neko のリースを取ったインスタンスだけがリーダーとして動く。
package neko

import (
	"context"
	"log/slog"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/lease"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
	"github.com/SlashNephy/kotatsu/internal/usecase/lineup"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
	"github.com/SlashNephy/kotatsu/internal/usecase/tunerstate"
)

const (
	// LeaseName は neko のリーダー選出に使うリースの名前。
	LeaseName = "neko"
	// LeaseTTL と RenewInterval は、設計書 付録 A の初期値。
	LeaseTTL      = 15 * time.Second
	RenewInterval = 5 * time.Second
)

// Options は neko の依存。
type Options struct {
	DB         *pgxpool.Pool
	Clock      clock.Clock
	InstanceID uuid.UUID
	// Tuner はチューナーサーバーのクライアント。EPGSource と TunerSource が nil のとき、代わりに使う。
	Tuner tunerserver.Client
	// EPGSource は、EPG の同期に使う上流。nil なら Tuner を使う。どちらも nil なら EPG を同期しない。
	// EDCB は、まだ EPG の同期とチューナーの把握にだけ使う (#1531、#1532)。
	EPGSource EPGSource
	// TunerSource は、チューナーの状態の把握に使う上流。nil なら Tuner を使う。どちらも nil なら、チューナーの状態を把握しない。
	TunerSource tunerstate.Upstream
	// NetworkTVSweeper は、持ち主の止まった EDCB の NetworkTV を閉じる (#1533)。nil なら動かさない。
	NetworkTVSweeper Runner
	// EPG は EPG の同期の設定。nil なら既定値を使う。
	EPG *epg.SyncerOptions
	// Archive は、放送が終わった番組のアーカイブの設定。nil なら既定値を使う。
	Archive *epg.ArchiverOptions
	// Tuners は、チューナーの状態の把握の設定。nil なら既定値を使う。
	Tuners *tunerstate.Options
	// Location は、ルールの曜日と時間帯を判定する、表示のタイムゾーン (設計書 8.1)。
	Location *time.Location
	// Rules は、ルールの照合の設定。nil なら既定値を使う。
	Rules *rule.RunnerOptions
	// RuleURL は、ルールの編集画面のパスを返す。止まったルールの通知を押したときに開く (#3276)。nil なら通知しない。
	RuleURL func(ruleID uuid.UUID) string
	// Assign は、チューナーの割り当ての設定。nil なら既定値を使う。
	Assign *assign.RunnerOptions
	// Follow は、番組の変更への追従の設定。nil なら既定値を使う。
	Follow *reserve.FollowerOptions
	// Recording は、録画の担当の設定。nil なら既定値を使う。
	Recording *recording.SchedulerOptions
	// Timeshift は、タイムシフトの担当の設定。nil なら既定値を使う。
	Timeshift *timeshift.SchedulerOptions
}

// Runner は、リーダーの間だけ動かす処理。
type Runner interface {
	Run(ctx context.Context) error
}

// EPGSource は、EPG の同期に使う上流。サービスと番組を返し、変化をイベントで通知する。
type EPGSource interface {
	epg.Upstream
	epg.EventSource
}

var _ EPGSource = tunerserver.Client(nil)

// Run は、ctx が終わるまでリースを取り合い、リーダーになっている間だけ neko の処理を動かす。
// リーダーの間は、EPG を同期し (設計書 3.3)、放送が終わった番組をアーカイブに移し (設計書 3.4)、
// チューナーの構成とチューナーサーバーの状態を把握し (設計書 3.6、3.7)、ルールから予約を作り (設計書 4.3)、
// 予約をチューナーに割り当て (設計書 4.5)、番組の変更に予約を追従させ (設計書 4.6)、録画の担当の行を書き (設計書 1.5)、タイムシフトの担当の行を書く (設計書 5.7)。DB への書き込みは、その世代のリースを持っている間だけ通す。
func Run(ctx context.Context, logger *slog.Logger, opts *Options) error {
	manager := lease.NewManager(opts.DB, opts.Clock, LeaseName, opts.InstanceID, LeaseTTL)
	elector, err := lease.NewElector(manager, logger, RenewInterval)
	if err != nil {
		return err
	}

	return elector.Run(ctx, func(ctx context.Context, generation int64) error {
		guard := func(ctx context.Context, tx pgx.Tx) error {
			return manager.Guard(ctx, tx, generation)
		}
		epgLogger := logger.With(slog.String("component", "epg"))

		eg, ctx := errgroup.WithContext(ctx)
		eg.Go(func() error {
			// 過去の番組の保持期間は、画面から変えられる (設計書 11.2) ので、消すたびに引く。
			archive := epg.ArchiverOptions{Grace: 0, Retention: 0, RetentionFunc: nil, Interval: 0, BatchSize: 0}
			if opts.Archive != nil {
				archive = *opts.Archive
			}
			if archive.RetentionFunc == nil {
				archive.RetentionFunc = func(ctx context.Context) (time.Duration, error) {
					system, err := settings.Load(ctx, opts.DB)
					if err != nil {
						return 0, err
					}

					return system.ArchiveRetention(), nil
				}
			}

			return epg.NewArchiver(opts.DB, opts.Clock, guard, epgLogger, &archive).Run(ctx)
		})
		eg.Go(func() error {
			reservations := reserve.NewReservations(opts.Clock, audit.NewRecorder(opts.Clock))
			engine := rule.NewEngine(opts.DB, opts.Clock, opts.Location, rule.Guard(guard), reservations)

			var stalled *rule.StalledNotifier
			if opts.RuleURL != nil {
				stalled = rule.NewStalledNotifier(opts.DB, opts.Clock, rule.Guard(guard), opts.RuleURL)
			}

			return rule.NewRunner(engine, stalled, opts.DB, logger.With(slog.String("component", "rules")), opts.Rules).Run(ctx)
		})
		eg.Go(func() error {
			reservations := reserve.NewReservations(opts.Clock, audit.NewRecorder(opts.Clock))

			return reserve.NewFollower(opts.DB, reserve.Guard(guard), logger.With(slog.String("component", "follow")), reservations, opts.Follow).Run(ctx)
		})
		eg.Go(func() error {
			// 録画設定の全体の既定値は、画面から変えられる (設計書 11.2) ので、割り当てのたびに引く。
			defaults := func(ctx context.Context, db sqlc.DBTX) (*domain.RecordingSettings, error) {
				system, err := settings.Load(ctx, db)
				if err != nil {
					return nil, err
				}

				return system.Recording, nil
			}
			runner := assign.NewRunner(opts.DB, opts.Clock, assign.Guard(guard), logger.With(slog.String("component", "assign")), defaults, opts.Assign)

			return runner.Run(ctx)
		})
		eg.Go(func() error {
			scheduler := recording.NewScheduler(opts.DB, opts.Clock, recording.Guard(guard), logger.With(slog.String("component", "recording")), opts.Recording)

			return scheduler.Run(ctx)
		})
		eg.Go(func() error {
			scheduler := timeshift.NewScheduler(opts.DB, opts.Clock, timeshift.Guard(guard), logger.With(slog.String("component", "timeshift")), timeshiftOptions(opts))

			return scheduler.Run(ctx)
		})
		goTunerServerTasks(ctx, eg, opts, guard, logger, epgLogger)

		return eg.Wait()
	})
}

// timeshiftOptions は、タイムシフトの担当の設定を返す。
// 録画の担当の行を書く時刻を設定で変えたときは、タイムシフトを外す時刻もそれに合わせる (timeshift.LeadFor)。
func timeshiftOptions(opts *Options) *timeshift.SchedulerOptions {
	options := timeshift.SchedulerOptions{Interval: 0, Lead: 0, PollOnly: false, PollInterval: 0, ShareByService: false, NoPriority: false, EPGCapture: nil}
	if opts.Timeshift != nil {
		options = *opts.Timeshift
	}
	if options.Lead == 0 && opts.Recording != nil && opts.Recording.Lead > 0 {
		interval := options.Interval
		if interval == 0 {
			interval = timeshift.DefaultInterval
		}
		options.Lead = timeshift.LeadFor(opts.Recording.Lead, interval)
	}

	return &options
}

// goTunerServerTasks は、チューナーサーバーを使う処理 (EPG の同期、チューナーの把握、NetworkTV の後片付け) を eg で動かす。
func goTunerServerTasks(ctx context.Context, eg *errgroup.Group, opts *Options, guard epg.Guard, logger, epgLogger *slog.Logger) {
	if opts.NetworkTVSweeper != nil {
		eg.Go(func() error {
			return opts.NetworkTVSweeper.Run(ctx)
		})
	}
	source := opts.EPGSource
	if source == nil && opts.Tuner != nil {
		source = opts.Tuner
	}
	if source == nil {
		logger.WarnContext(ctx, "tuner server is not configured; EPG sync and tuner monitoring are disabled")

		return
	}
	// 放送の衛星の構成を、チューナーサーバーのサービスの一覧と比較し、食い違いを管理者に通知する (#1519)。
	checker := lineup.NewChecker(opts.DB, source, opts.Clock, logger.With(slog.String("component", "lineup")), 0)
	eg.Go(func() error {
		return checker.Run(ctx)
	})
	var syncerOptions epg.SyncerOptions
	if opts.EPG != nil {
		syncerOptions = *opts.EPG
	}
	tunerSource := opts.TunerSource
	if tunerSource == nil && opts.Tuner != nil {
		tunerSource = opts.Tuner
	}
	if tunerSource == nil {
		logger.WarnContext(ctx, "tuner server is not configured; tuner monitoring is disabled")
	} else {
		monitor := tunerstate.NewMonitor(opts.DB, tunerSource, opts.Clock, tunerstate.Guard(guard), logger.With(slog.String("component", "tuners")), opts.Tuners)
		eg.Go(func() error {
			return monitor.Run(ctx)
		})
		syncerOptions.OnTunerEvent = monitor.Trigger
	}
	eg.Go(func() error {
		reconciler := epg.NewReconciler(opts.DB, source, opts.Clock, guard)

		return epg.NewSyncer(reconciler, source, opts.Clock, epgLogger, &syncerOptions).Run(ctx)
	})
}
