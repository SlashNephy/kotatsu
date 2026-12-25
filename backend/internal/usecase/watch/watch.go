// Package watch は、視聴予約を扱う (設計書 4.8)。
//
// 視聴予約は、録画はせず、放送の少し前に、予約したユーザーだけに通知するためのもの。
// 録画予約と違ってチューナーを使わない個人のものなので、予約エンジン (reserve) とは分けて持つ。
package watch

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/epg"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
	"github.com/SlashNephy/kotatsu/internal/usecase/usersettings"
)

const (
	// NotifyInterval は、通知を送る時刻を過ぎた視聴予約を探す間隔。
	NotifyInterval = 30 * time.Second
	// DefaultReminderMinutes は、視聴予約の通知を、放送の何分前に送るかの既定値。
	DefaultReminderMinutes = 5
	// MaxReminderMinutes は、視聴予約の通知を、放送の何分前に送るかの上限。
	MaxReminderMinutes = 60
)

var (
	// ErrProgramUnavailable は、番組が EPG にないか、放送が始まっていて、視聴予約を付けられないことを表す。
	ErrProgramUnavailable = errors.New("the program is not found or has already started")
	// ErrInvalidReminderMinutes は、通知を送る時刻の設定が範囲の外であることを表す。
	ErrInvalidReminderMinutes = errors.New("the reminder minutes are out of range")
)

// Reserve は、ユーザー userID の、番組 key の視聴予約を手で付ける。付けてあれば、手で付けたものにする。
// 手で外した記録 (Cancel) は消すので、視聴ルールも、また付けられるようになる。
// 番組が EPG にないか、放送が始まっていれば ErrProgramUnavailable を返す。
func Reserve(ctx context.Context, db sqlc.DBTX, clk clock.Clock, userID uuid.UUID, key domain.ProgramKey) error {
	q := sqlc.New(db)
	inserted, err := q.InsertWatchReservation(ctx, sqlc.InsertWatchReservationParams{
		UserID: userID, ServiceID: key.ServiceID, EventID: key.EventID, Now: clk.Now(),
	})
	if err != nil {
		return fmt.Errorf("failed to insert the watch reservation: %w", err)
	}
	if inserted > 0 {
		if err := q.DeleteWatchRuleDismissal(ctx, sqlc.DeleteWatchRuleDismissalParams{
			UserID: userID, ServiceID: key.ServiceID, EventID: key.EventID,
		}); err != nil {
			return fmt.Errorf("failed to delete the watch rule dismissal: %w", err)
		}

		return nil
	}
	// 付けられなかったのは、付けてあったからか、番組がないか始まっていたからかを見分ける。
	reserved, err := q.ListWatchReservedPrograms(ctx, sqlc.ListWatchReservedProgramsParams{
		UserID: userID, ServiceIds: []int64{key.ServiceID}, EventIds: []int64{key.EventID},
	})
	if err != nil {
		return fmt.Errorf("failed to get the watch reservation: %w", err)
	}
	if len(reserved) == 0 {
		return ErrProgramUnavailable
	}

	return nil
}

// Cancel は、ユーザー userID の、番組 key の視聴予約を手で外す。付けていなければ何もしない。
// 外した番組は記録しておき、視聴ルールに一致しても付け直さない (設計書 4.8)。
func Cancel(ctx context.Context, db sqlc.DBTX, clk clock.Clock, userID uuid.UUID, key domain.ProgramKey) error {
	q := sqlc.New(db)
	deleted, err := q.DeleteWatchReservation(ctx, sqlc.DeleteWatchReservationParams{
		UserID: userID, ServiceID: key.ServiceID, EventID: key.EventID,
	})
	if err != nil {
		return fmt.Errorf("failed to delete the watch reservation: %w", err)
	}
	// 付けていなかった番組 (ほかの端末で外した後の古い画面からの操作など) は、外したことにしない。
	if deleted == 0 {
		return nil
	}
	if err := q.InsertWatchRuleDismissal(ctx, sqlc.InsertWatchRuleDismissalParams{
		UserID: userID, ServiceID: key.ServiceID, EventID: key.EventID, Now: clk.Now(),
	}); err != nil {
		return fmt.Errorf("failed to remember the dismissed watch reservation: %w", err)
	}

	return nil
}

// SetReserved は、ユーザー userID の、番組 key の視聴予約を付けるか外し、同じユーザーのほかの端末に通知する。
// 付けるときに、番組が EPG にないか、放送が始まっていれば ErrProgramUnavailable を返す。
func SetReserved(ctx context.Context, db usersettings.Beginner, clk clock.Clock, userID uuid.UUID, key domain.ProgramKey, reserved bool) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if reserved {
			if err := Reserve(ctx, tx, clk, userID, key); err != nil {
				return err
			}
		} else if err := Cancel(ctx, tx, clk, userID, key); err != nil {
			return err
		}

		return usersettings.Touch(ctx, tx, clk, userID)
	})
}

// UpdateReminderMinutes は、ユーザー userID の、視聴予約の通知を放送の何分前に送るかを変え、同じユーザーのほかの端末に通知する。
// 変えた後の分を返す。0 から MaxReminderMinutes の外なら ErrInvalidReminderMinutes を返す。
func UpdateReminderMinutes(ctx context.Context, db usersettings.Beginner, clk clock.Clock, userID uuid.UUID, minutes int) (int, error) {
	var updated int
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		var err error
		updated, err = SetReminderMinutes(ctx, tx, clk, userID, minutes)
		if err != nil {
			return err
		}

		return usersettings.Touch(ctx, tx, clk, userID)
	})
	if err != nil {
		return 0, err
	}

	return updated, nil
}

// SetReminderMinutes は、ユーザー userID の、視聴予約の通知を放送の何分前に送るかを変える。
// 0 から MaxReminderMinutes の外なら ErrInvalidReminderMinutes を返す。
func SetReminderMinutes(ctx context.Context, db sqlc.DBTX, clk clock.Clock, userID uuid.UUID, minutes int) (int, error) {
	if minutes < 0 || minutes > MaxReminderMinutes {
		return 0, fmt.Errorf("%w: %d", ErrInvalidReminderMinutes, minutes)
	}
	updated, err := sqlc.New(db).UpsertWatchReminderMinutes(ctx, sqlc.UpsertWatchReminderMinutesParams{
		UserID: userID, WatchReminderMinutes: int32(minutes), Now: clk.Now(),
	})
	if err != nil {
		return 0, fmt.Errorf("failed to update the watch reminder minutes: %w", err)
	}

	return int(updated), nil
}

// Notifier は、通知を送る時刻を過ぎた視聴予約を、予約したユーザーに通知する。
type Notifier struct {
	pool  *pgxpool.Pool
	clock clock.Clock
	// liveURL は、サービスのライブ視聴の画面のパスを返す。通知を押したときに開く。
	liveURL func(serviceID int64) string
}

// NewNotifier は Notifier を作る。liveURL は、サービスのライブ視聴の画面のパスを返す。
func NewNotifier(pool *pgxpool.Pool, clk clock.Clock, liveURL func(serviceID int64) string) *Notifier {
	return &Notifier{pool: pool, clock: clk, liveURL: liveURL}
}

// Notify は、通知を送る時刻を過ぎた視聴予約を消し、それぞれ予約したユーザーだけに届く通知を記録する。
// あわせて、放送が終わった番組と、EPG から消えた番組の視聴予約を消す。バックアップから戻した後、番組表に戻るのを待つ番組のものは残す。
// 通知した数と、片付けた数を返す。
// 消すのと通知を記録するのを 1 つのトランザクションで行うので、nekonote が何台あっても二度は通知しない。
func (n *Notifier) Notify(ctx context.Context) (int, int64, error) {
	notified := 0
	var pruned int64
	err := pgx.BeginFunc(ctx, n.pool, func(tx pgx.Tx) error {
		now := n.clock.Now()
		q := sqlc.New(tx)
		due, err := q.TakeDueWatchReservations(ctx, now)
		if err != nil {
			return fmt.Errorf("failed to take the due watch reservations: %w", err)
		}
		for _, row := range due {
			payload := map[string]any{
				"name": row.Name, "serviceName": row.ServiceName, "startAt": row.StartAt.UTC().Format(time.RFC3339Nano),
				"serviceId": row.ServiceID, "eventId": row.EventID, "url": n.liveURL(row.ServiceID),
			}
			if err := notification.EmitTo(ctx, tx, n.clock, domain.NotificationKindWatchReminder, payload,
				&notification.Audience{UserIDs: []uuid.UUID{row.UserID}, ByRule: false}); err != nil {
				return err
			}
		}
		notified = len(due)
		// バックアップから戻した後に待っている番組 (設計書 11.4) も、番組表に戻らないまま放送が終われば、待つのをやめて片付ける。
		if _, err := q.DeleteExpiredAwaitedPrograms(ctx, sqlc.DeleteExpiredAwaitedProgramsParams{
			UndecidedBefore: now.Add(-epg.DefaultArchiveGrace), Now: now,
		}); err != nil {
			return fmt.Errorf("failed to delete the expired awaited programs: %w", err)
		}
		pruned, err = q.PruneWatchReservations(ctx, now)
		if err != nil {
			return fmt.Errorf("failed to prune the watch reservations: %w", err)
		}

		return nil
	})
	if err != nil {
		return 0, 0, err
	}

	return notified, pruned, nil
}

// NotifyArgs は、視聴予約を通知するジョブの引数。
type NotifyArgs struct{}

var _ river.JobArgs = new(NotifyArgs)

func (NotifyArgs) Kind() string { return "watch_notify" }

// NotifyWorker は、視聴予約を通知するジョブを実行する。
type NotifyWorker struct {
	river.WorkerDefaults[NotifyArgs]

	notifier *Notifier
}

var _ river.Worker[NotifyArgs] = new(NotifyWorker)

// NewNotifyWorker は NotifyWorker を作る。
func NewNotifyWorker(notifier *Notifier) *NotifyWorker {
	return &NotifyWorker{WorkerDefaults: river.WorkerDefaults[NotifyArgs]{}, notifier: notifier}
}

func (w *NotifyWorker) Work(ctx context.Context, _ *river.Job[NotifyArgs]) error {
	notified, pruned, err := w.notifier.Notify(ctx)
	if err != nil {
		return err
	}
	if err := river.RecordOutput(ctx, map[string]int64{"notified": int64(notified), "pruned": pruned}); err != nil {
		return fmt.Errorf("failed to record the job output: %w", err)
	}

	return nil
}

// NotifyPeriodicJob は、視聴予約を NotifyInterval ごとに通知する定期ジョブを返す。
func NotifyPeriodicJob() *river.PeriodicJob {
	return river.NewPeriodicJob(
		river.PeriodicInterval(NotifyInterval),
		func() (river.JobArgs, *river.InsertOpts) {
			return NotifyArgs{}, nil
		},
		&river.PeriodicJobOpts{ID: "watch_notify", RunOnStart: true},
	)
}
