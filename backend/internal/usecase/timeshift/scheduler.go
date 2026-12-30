package timeshift

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/tunerserver"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
	"github.com/SlashNephy/kotatsu/internal/usecase/recording"
	"github.com/SlashNephy/kotatsu/internal/usecase/reserve"
)

const (
	// NotifyChannel は、タイムシフトの担当の行が変わったことを mikan に通知する変更通知のチャンネル。
	NotifyChannel = "timeshift_assignments"
	// DefaultInterval は、変化がなくても担当の行を見直す間隔。チャンネルの設定の変更や、予約が先回りの時間に入ったことに気づくのに使う (付録 A)。
	DefaultInterval = 10 * time.Second
	// Priority は、チューナーサーバーに渡す、常に録るタイムシフトの優先度 (設計書 1.6)。予約の録画にもライブ視聴にも譲る。
	Priority = -1
	// WatchPriority は、チューナーサーバーに渡す、視聴している間だけ録るタイムシフトの、配信を流している間の優先度 (設計書 1.6、#2664)。
	// ライブ視聴と同じ値にする。バッファを再生している間は、このストリームだけがチューナーを持つので、ほかの視聴に奪わせない。
	// 配信を流し終えたら Priority に戻す。視聴が続いているとみなす時間 (WatchLease) の間は録り続けるので、戻さないと、
	// チャンネルを替えた後も、前のサービスのタイムシフトが、次のサービスの視聴にチューナーを譲らない。
	WatchPriority = 0
)

// Guard は、書き込みのトランザクションの中で、まだ neko のリーダーであることを確認する。
type Guard func(ctx context.Context, tx pgx.Tx) error

// SchedulerOptions は Scheduler の設定。0 の項目は既定値にする。
type SchedulerOptions struct {
	Interval time.Duration
	// Lead は、予約の録画がチューナーを使い始める何分前から、そのチューナーのタイムシフトを外すか。
	// 0 なら、録画の担当の行を書く時刻の前 (recording.DefaultLead) に、この見直しの間隔の分だけ余裕を持たせる (LeadFor)。
	Lead time.Duration
	// PollOnly は、変更の通知を LISTEN で受けずに、ポーリングだけで知るかどうか。
	PollOnly     bool
	PollInterval time.Duration
	// ShareByService は、相乗りの単位をチャンネルでなくサービスにするかどうか。EDCB で使う (#1856、PlanOptions)。
	ShareByService bool
	// NoPriority は、チューナーサーバーが優先度を持たないかどうか。EDCB で使う。担当の優先度を Priority のままにする (#2664)。
	// 優先度を変えると、mikan がストリームを開き直す。優先度を持たないサーバーでは、開き直しても何も変わらず、バッファに穴が開くだけである。
	NoPriority bool
	// EPGCapture は、チューナーサーバー自身の EPG の取得 (EDCB) のために空けておくチューナーを決める設定を返す。EDCB で使う (#1856)。
	// nil なら、Mirakurun 互換のサーバーと同じく、チューナーサーバーの番組表の取得に、録られないチャンネルの種別ごとに 1 本を残す。
	EPGCapture tunerserver.EPGCaptureReporter
}

// epgCaptureTimeout は、EPG の取得の設定を読むのを打ち切る時間。読めなければ、前に読んだものを使う。
const epgCaptureTimeout = 5 * time.Second

// Scheduler は、タイムシフトで録るチャンネルのうち、チューナーを使えるものの担当の行を書き、使えなくなったものの担当の行を消す (設計書 5.7)。
type Scheduler struct {
	pool   *pgxpool.Pool
	clock  clock.Clock
	guard  Guard
	logger *slog.Logger
	opts   SchedulerOptions
}

// NewScheduler は Scheduler を返す。opts は nil でもよい。
func NewScheduler(pool *pgxpool.Pool, clk clock.Clock, guard Guard, logger *slog.Logger, opts *SchedulerOptions) *Scheduler {
	o := SchedulerOptions{
		Interval: DefaultInterval, Lead: 0, PollOnly: false, PollInterval: notify.DefaultPollInterval, ShareByService: false, NoPriority: false,
		EPGCapture: nil,
	}
	if opts != nil {
		o.PollOnly = opts.PollOnly
		o.ShareByService = opts.ShareByService
		o.NoPriority = opts.NoPriority
		o.EPGCapture = opts.EPGCapture
		if opts.Interval > 0 {
			o.Interval = opts.Interval
		}
		if opts.Lead > 0 {
			o.Lead = opts.Lead
		}
		if opts.PollInterval > 0 {
			o.PollInterval = opts.PollInterval
		}
	}

	if o.Lead == 0 {
		o.Lead = LeadFor(recording.DefaultLead, o.Interval)
	}

	return &Scheduler{pool: pool, clock: clk, guard: guard, logger: logger, opts: o}
}

// LeadFor は、録画の担当の行を書く時刻の前 (recordingLead) から、タイムシフトの担当を外し始める時間を返す。
// 録画の担当の行を書くより前にタイムシフトを外す必要がある (設計書 5.7)。
// 二つの見直しは独立に動き、タイムシフトの見直しは interval ごとなので、recordingLead と同じにすると、
// 外すのが最大で interval 遅れ、録画のストリームがタイムシフトのストリームと重なりうる。interval の分だけ早めに外す。
func LeadFor(recordingLead, interval time.Duration) time.Duration {
	return recordingLead + interval
}

// Run は、ctx が終わるまで、始めたとき、予約か割り当てが変わったとき、Interval ごとに担当の行を見直す。
func (s *Scheduler) Run(ctx context.Context) error {
	return notify.Loop(ctx, s.pool, s.logger, &notify.LoopOptions{
		Channels: []string{reserve.NotifyChannel, assign.NotifyChannel, WatchNotifyChannel},
		Debounce: time.Second,
		Interval: s.opts.Interval,
		Watcher:  notify.WatcherOptions{UseListen: !s.opts.PollOnly, PollInterval: s.opts.PollInterval},
	}, func(ctx context.Context) {
		if _, err := s.RunOnce(ctx); err != nil && ctx.Err() == nil {
			s.logger.WarnContext(ctx, "failed to schedule timeshift", slog.Any("error", err))
		}
	})
}

// ScheduleResult は、1 回の見直しの結果。
type ScheduleResult struct {
	// Created と Deleted は、書いた担当の行と消した担当の行の数。
	Created int
	Deleted int
	// Reprioritized は、優先度を変えた担当の数。
	Reprioritized int
}

// RunOnce は、担当の行を 1 回見直す。担当の行が変わったら、mikan に通知する。
func (s *Scheduler) RunOnce(ctx context.Context) (*ScheduleResult, error) {
	var result *ScheduleResult
	now := s.clock.Now()
	// チューナーサーバーに問い合わせるのは、トランザクションを始める前にする。
	capture := s.epgCapture(ctx, now)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.guard(ctx, tx); err != nil {
			return err
		}
		q := sqlc.New(tx)

		want, targets, err := s.plan(ctx, q, now, capture)
		if err != nil {
			return err
		}
		if result, err = apply(ctx, q, now, targets, want); err != nil {
			return err
		}

		// 優先度を変えただけなら、通知しない。録っている mikan は、担当の行を確認するときに気づく。
		if result.Created == 0 && result.Deleted == 0 {
			return nil
		}
		if _, err := notify.Publish(ctx, tx, s.clock, NotifyChannel); err != nil {
			return fmt.Errorf("failed to publish the timeshift assignment change: %w", err)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	return result, nil
}

// epgCapture は、now に EPG の取得のために空けておくチューナーを決める設定を返す。EPGCapture がなければ nil。
// 読めなければ、取得の時刻も数も分からないもの (Known が偽) とする。EDCB は、一度読めた設定を、読み直せないときも使い続けるので
// (edcb.TunerServer の timerSettings)、読めないのは、起動してから一度も EDCB に届いていないときである。
func (s *Scheduler) epgCapture(ctx context.Context, now time.Time) *tunerserver.EPGCapture {
	if s.opts.EPGCapture == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, epgCaptureTimeout)
	defer cancel()
	capture, err := s.opts.EPGCapture.EPGCapture(ctx, now)
	if err == nil {
		return capture
	}
	s.logger.WarnContext(ctx, "failed to read the EPG capture settings of the tuner server", slog.Any("error", err))

	return &tunerserver.EPGCapture{
		Known: false, Near: false, AnyBonDriver: false, BonDrivers: map[string]tunerserver.EPGCaptureBonDriver{},
		DefaultBonDriver: tunerserver.EPGCaptureBonDriver{Disabled: false, Tuners: 0},
	}
}

// target は、担当の行を書く候補のサービスと、その担当の優先度。
type target struct {
	serviceID int64
	priority  int32
}

// plan は、今の設定とチューナーと予約から、タイムシフトで録るサービスの ID の集合と、担当の行を書く候補を返す。
// 候補は、管理者が選んだチャンネル (チャンネル種別の並び順、サービス ID の順)、視聴している間だけ録るサービスの順に並べる。
// capture は、EPG の取得のために空けておくチューナーを決める設定 (EDCB)。nil なら Mirakurun 互換のサーバーの数え方にする。
func (s *Scheduler) plan(ctx context.Context, q *sqlc.Queries, now time.Time, capture *tunerserver.EPGCapture) (map[int64]bool, []*target, error) {
	watched, viewed, err := syncWatched(ctx, q, now)
	if err != nil {
		return nil, nil, err
	}
	channelRows, err := q.ListTimeshiftChannels(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list timeshift channels: %w", err)
	}
	channels := make([]*Channel, 0, len(channelRows)+len(watched))
	for _, row := range channelRows {
		channels = append(channels, &Channel{ServiceID: row.ServiceID, ChannelType: row.ChannelType, Channel: row.Channel})
	}
	multiplexRows, err := q.ListServiceChannels(ctx, domain.ServiceGoneBefore(now))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list service channels: %w", err)
	}
	multiplexes := make([]*Multiplex, 0, len(multiplexRows))
	for _, row := range multiplexRows {
		multiplexes = append(multiplexes, &Multiplex{ChannelType: row.ChannelType, Channel: row.Channel})
	}
	tuners, err := s.tuners(ctx, q, now)
	if err != nil {
		return nil, nil, err
	}
	busyRows, err := q.ListReservationsUsingTunersBetween(ctx, sqlc.ListReservationsUsingTunersBetweenParams{
		FromAt: now, ToAt: now.Add(s.opts.Lead), HeldAfter: now.Add(-assign.HoldGrace),
	})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list reservations using tuners: %w", err)
	}
	busy := make([]*Busy, 0, len(busyRows))
	for _, row := range busyRows {
		// assigned_tuner が NULL の行は、クエリで除いている。
		busy = append(busy, &Busy{Tuner: int(*row.AssignedTuner), ServiceID: row.ServiceID, ChannelType: row.ChannelType, Channel: row.Channel})
	}

	want := map[int64]bool{}
	planOptions := &PlanOptions{ShareByService: s.opts.ShareByService, IdleNeeds: nil, TunerNames: tuners.names, OtherIdleTuners: tuners.otherIdle}
	if capture != nil {
		planOptions.IdleNeeds = capture.Needs(tuners.allNames)
	}
	for _, serviceID := range Plan(channels, watched, multiplexes, tuners.usable, busy, planOptions) {
		want[serviceID] = true
	}
	targets := make([]*target, 0, len(channels)+len(watched))
	for _, c := range channels {
		targets = append(targets, &target{serviceID: c.ServiceID, priority: Priority})
	}
	// 視聴しているサービスの担当の行も書く。管理者が選んだチャンネルを視聴しているなら、担当の行を 2 度書かず、優先度も上げない。
	// 優先度を上げるのは、どれかの tenban が配信を今流している間だけにする。
	for _, c := range watched {
		if slices.ContainsFunc(channels, func(channel *Channel) bool { return channel.ServiceID == c.ServiceID }) {
			continue
		}
		priority := int32(Priority)
		if viewed[c.ServiceID] && !s.opts.NoPriority {
			priority = WatchPriority
		}
		targets = append(targets, &target{serviceID: c.ServiceID, priority: priority})
	}

	return want, targets, nil
}

// plannedTuners は、タイムシフトで録るサービスを選ぶのに使うチューナー。
type plannedTuners struct {
	// usable は、Kotatsu が使えて、故障しておらず、チューナーサーバー自身の予約が今から Lead の間に使わないチューナー。
	usable []*assign.Tuner
	// names は、usable の番号から、チューナーの名前 (EDCB では BonDriver) への対応。allNames は、すべてのチューナーの名前。
	names    map[int]string
	allNames []string
	// otherIdle は、Kotatsu が使わないチューナー (EDCB では [TVTEST] に並べていない BonDriver のもの) のうち、
	// チューナーサーバー自身の予約が今から Lead の間に使わないものの名前。EDCB の EPG の取得は、これらも使う (#1856)。
	otherIdle []string
}

// tuners は、タイムシフトで録るサービスを選ぶのに使うチューナーを読む。チューナーサーバー自身の予約 (EDCB の予約) が、今から Lead の間に使うチューナーは使わない (#1536)。
func (s *Scheduler) tuners(ctx context.Context, q *sqlc.Queries, now time.Time) (*plannedTuners, error) {
	tunerRows, err := q.ListTuners(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list tuners: %w", err)
	}
	occupancies, err := q.ListTunerOccupancies(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list tuner occupancies: %w", err)
	}
	occupied := map[int64]bool{}
	for _, o := range occupancies {
		if o.StartAt.Before(now.Add(s.opts.Lead)) && o.EndAt.After(now) {
			occupied[o.TunerIndex] = true
		}
	}
	planned := &plannedTuners{
		usable: make([]*assign.Tuner, 0, len(tunerRows)), names: map[int]string{}, allNames: make([]string, 0, len(tunerRows)), otherIdle: []string{},
	}
	for _, row := range tunerRows {
		planned.allNames = append(planned.allNames, row.Name)
		if occupied[row.TunerIndex] || row.IsFault {
			continue
		}
		if !row.IsAvailable {
			planned.otherIdle = append(planned.otherIdle, row.Name)

			continue
		}
		planned.usable = append(planned.usable, &assign.Tuner{Index: int(row.TunerIndex), Types: row.Types, Blocks: []assign.Block{}, Overtimes: []*assign.Overtime{}})
		planned.names[int(row.TunerIndex)] = row.Name
	}

	return planned, nil
}

// apply は、担当の行を want に合わせる。書いた数、消した数、優先度を変えた数を返す。
// 新しい担当の行は、targets の順に書く。
// 終わったことになった担当の行は、どの mikan も取らず、残すとそのチャンネルを録れなくなるので、ないものとして消し、要れば書き直す。
// 残す担当の優先度が targets と違えば、優先度だけを変える。視聴している間だけ録るサービスの配信を流し終えたときと、
// また流し始めたとき、そのサービスを管理者が選んだときと、管理者が外したサービスの視聴が続いているときである (#2664)。消して書き直すと、録っている mikan が番組の記録を閉じ、
// バッファの番組が 2 つに分かれるので、行は残す。録っている mikan は、優先度が変わったことを見て、ストリームを開き直す。
func apply(ctx context.Context, q *sqlc.Queries, now time.Time, targets []*target, want map[int64]bool) (*ScheduleResult, error) {
	assignments, err := q.ListTimeshiftAssignments(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list timeshift assignments: %w", err)
	}
	priorities := make(map[int64]int32, len(targets))
	for _, t := range targets {
		priorities[t.serviceID] = t.priority
	}
	result := &ScheduleResult{Created: 0, Deleted: 0, Reprioritized: 0}
	have := map[int64]bool{}
	for _, a := range assignments {
		finished := a.State == domain.RecordingAssignmentStateFinished
		if !finished {
			have[a.ServiceID] = true
		}
		if !want[a.ServiceID] || finished {
			if _, err := q.DeleteTimeshiftAssignment(ctx, a.ServiceID); err != nil {
				return nil, fmt.Errorf("failed to delete the timeshift assignment of %d: %w", a.ServiceID, err)
			}
			result.Deleted++

			continue
		}
		priority, ok := priorities[a.ServiceID]
		if !ok || priority == a.Priority {
			continue
		}
		n, err := q.UpdateTimeshiftAssignmentPriority(ctx, sqlc.UpdateTimeshiftAssignmentPriorityParams{Priority: priority, Now: now, ServiceID: a.ServiceID})
		if err != nil {
			return nil, fmt.Errorf("failed to update the priority of the timeshift assignment of %d: %w", a.ServiceID, err)
		}
		result.Reprioritized += int(n)
	}
	for _, t := range targets {
		if !want[t.serviceID] || have[t.serviceID] {
			continue
		}
		if err := q.InsertTimeshiftAssignment(ctx, sqlc.InsertTimeshiftAssignmentParams{ID: id.New(), ServiceID: t.serviceID, Priority: t.priority, Now: now}); err != nil {
			return nil, fmt.Errorf("failed to save the timeshift assignment of %d: %w", t.serviceID, err)
		}
		result.Created++
	}

	return result, nil
}
