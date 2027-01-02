package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/notify"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
)

const (
	// DispatchInterval は、配信していないイベントを配信する間隔 (付録 A)。
	DispatchInterval = 10 * time.Second
	// dispatchBatchSize は、1 つのトランザクションで配信するイベントの数の上限。
	dispatchBatchSize = 100
	// enrichStatementTimeout は、材料を探すクエリの 1 つごとの上限。遅いクエリで、通知を待たせないようにする。
	enrichStatementTimeout = "2s"
)

// Event は、通知するイベント。
type Event struct {
	ID         uuid.UUID
	Kind       domain.NotificationKind
	OccurredAt time.Time
	// Payload は、画面に出す文の材料 (番組名や理由など)。
	Payload map[string]any
	// Audience は、受け取るユーザーの絞り込み。
	Audience Audience
}

// RecordingKept は、録れた録画を残して終えたイベント (完了か中止) かどうかを返す。後処理 (つなぐ、画像、CM、字幕、変換) を始めるのに使う。
func (e *Event) RecordingKept() bool {
	return e.Kind == domain.NotificationKindRecordingCompleted || e.Kind == domain.NotificationKindRecordingStopped
}

// Hook は、イベントを配信するトランザクションの中で、イベントごとに呼ぶ処理。Webhook の配信のジョブの投入などに使う。
// 画面内の通知を受け取るユーザーがいなくても呼ぶ。外部への送信は、ここでは行わず、ジョブに任せる。
type Hook interface {
	OnEvent(ctx context.Context, tx pgx.Tx, event *Event) error
}

// Enricher は、イベントを配信する前に、payload に文の材料を足す処理。録画や割り当てのトランザクションでは探したくない、時間のかかる材料に使う。
type Enricher interface {
	// Enriches は、種類 kind のイベントに材料を足すことがあるかどうかを返す。
	Enriches(kind domain.NotificationKind) bool
	// Enrich は、イベントの payload に材料を足し、payload を変えたら true を返す。変えた後に失敗したら、true とエラーの両方を返す。
	// db は読むだけに使う。書き込んでも、呼び出し元が取り消す。
	Enrich(ctx context.Context, db sqlc.DBTX, event *Event) (bool, error)
}

// Dispatcher は、配信していないイベントを、受け取るユーザーごとの画面内の通知に配信する。
// 複数の nekonote が同時に動いても、行のロックを飛ばすので、同じイベントを二度配信しない。
type Dispatcher struct {
	pool  *pgxpool.Pool
	clock clock.Clock
	hooks []Hook
	// enricher は、payload に材料を足す処理。nil なら足さない。
	enricher Enricher
	logger   *slog.Logger
}

// NewDispatcher は Dispatcher を返す。hooks は、イベントごとに、配信するトランザクションの中で呼ぶ。
func NewDispatcher(pool *pgxpool.Pool, clk clock.Clock, hooks ...Hook) *Dispatcher {
	return &Dispatcher{pool: pool, clock: clk, hooks: hooks, enricher: nil, logger: slog.New(slog.DiscardHandler)}
}

// WithEnricher は、配信する前に enricher で payload に材料を足すようにする。足せなければ、logger に残して、足さずに配信する。
func (d *Dispatcher) WithEnricher(enricher Enricher, logger *slog.Logger) *Dispatcher {
	d.enricher, d.logger = enricher, logger

	return d
}

// DispatchOnce は、配信していないイベントがなくなるまで配信し、配信したイベントの数を返す。
func (d *Dispatcher) DispatchOnce(ctx context.Context) (int, error) {
	total := 0
	for {
		n, err := d.dispatchBatch(ctx)
		total += n
		if err != nil {
			return total, err
		}
		if n < dispatchBatchSize {
			return total, nil
		}
	}
}

func (d *Dispatcher) dispatchBatch(ctx context.Context) (int, error) {
	dispatched := 0
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		events, err := q.ListPendingNotificationEvents(ctx, dispatchBatchSize)
		if err != nil {
			return fmt.Errorf("failed to list pending notification events: %w", err)
		}
		now := d.clock.Now()
		for i := range events {
			if err := d.enrich(ctx, tx, &events[i]); err != nil {
				return err
			}
			if err := d.dispatchEvent(ctx, tx, &events[i], now); err != nil {
				return err
			}
		}
		// 画面内の通知が増えたことを、subscription を配信する tenban に通知する。
		if len(events) > 0 {
			if _, err := notify.Publish(ctx, tx, d.clock, NotifyChannel); err != nil {
				return fmt.Errorf("failed to publish the notification change: %w", err)
			}
		}
		dispatched = len(events)

		return nil
	})
	if err != nil {
		return 0, err
	}

	return dispatched, nil
}

// enrich は、イベントの payload に材料を足し、DB にも残す。材料は、通知に要るものではないので、足せなくても、足さずに配信する。
func (d *Dispatcher) enrich(ctx context.Context, tx pgx.Tx, row *sqlc.NotificationEvent) error {
	if d.enricher == nil || !d.enricher.Enriches(row.Kind) {
		return nil
	}
	event, err := eventOf(row)
	if err != nil {
		return err
	}
	enriched, err := d.lookUp(ctx, tx, event)
	if err != nil {
		return err
	}
	if !enriched {
		return nil
	}
	payload, err := json.Marshal(event.Payload)
	if err != nil {
		return fmt.Errorf("failed to encode the notification payload: %w", err)
	}
	if err := sqlc.New(tx).UpdateNotificationEventPayload(ctx, sqlc.UpdateNotificationEventPayloadParams{Payload: payload, ID: row.ID}); err != nil {
		return fmt.Errorf("failed to save the notification payload: %w", err)
	}
	row.Payload = payload

	return nil
}

// lookUp は、材料を探して event の payload に足す。payload を変えたら true を返す。探すのに失敗したら、ログに残すだけにする。
// 探すのに失敗しても配信のトランザクションを続けられるよう、セーブポイントの中で読み、読み終えたら取り消す。クエリの上限も、そのときに元に戻る。
// 別の接続では読まない。トランザクションの中でプールから接続を借りると、接続が足りないときに詰まるためである。
func (d *Dispatcher) lookUp(ctx context.Context, tx pgx.Tx, event *Event) (bool, error) {
	savepoint, err := tx.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("failed to begin a savepoint: %w", err)
	}
	if _, err := savepoint.Exec(ctx, "SET LOCAL statement_timeout = '"+enrichStatementTimeout+"'"); err != nil {
		return false, fmt.Errorf("failed to limit the time of the statements: %w", err)
	}
	enriched, err := d.enricher.Enrich(ctx, savepoint, event)
	if err != nil {
		d.logger.WarnContext(ctx, "failed to enrich a notification; sending it as is",
			slog.String("event_id", event.ID.String()), slog.String("kind", string(event.Kind)), slog.Any("error", err))
	}
	if err := savepoint.Rollback(ctx); err != nil {
		return false, fmt.Errorf("failed to roll back to the savepoint: %w", err)
	}

	return enriched, nil
}

// dispatchEvent は、1 つのイベントを、受け取るユーザーの通知にし、フックを呼び、配信したことを記録する。
// 受け取るユーザーは、種類ごとの設定と、イベントの絞り込み (Audience) で決まる。
func (d *Dispatcher) dispatchEvent(ctx context.Context, tx pgx.Tx, row *sqlc.NotificationEvent, now time.Time) error {
	q := sqlc.New(tx)
	recipients := []uuid.UUID{}
	if slices.Contains(domain.UserNotificationKinds(), row.Kind) {
		var err error
		recipients, err = q.ListNotificationRecipients(ctx, sqlc.ListNotificationRecipientsParams{
			Kind: row.Kind, Audience: row.Audience, ByRule: row.ByRule,
		})
		if err != nil {
			return fmt.Errorf("failed to list notification recipients: %w", err)
		}
	}
	if len(recipients) > 0 {
		ids := make([]uuid.UUID, 0, len(recipients))
		for range recipients {
			ids = append(ids, id.New())
		}
		err := q.InsertNotifications(ctx, sqlc.InsertNotificationsParams{Ids: ids, UserIds: recipients, EventID: row.ID, Now: now})
		if err != nil {
			return fmt.Errorf("failed to save notifications: %w", err)
		}
	}
	if len(d.hooks) > 0 {
		event, err := eventOf(row)
		if err != nil {
			return err
		}
		for _, hook := range d.hooks {
			if err := hook.OnEvent(ctx, tx, event); err != nil {
				return err
			}
		}
	}
	if err := q.MarkNotificationEventDispatched(ctx, sqlc.MarkNotificationEventDispatchedParams{ID: row.ID, Now: &now}); err != nil {
		return fmt.Errorf("failed to mark the notification event dispatched: %w", err)
	}

	return nil
}

func eventOf(row *sqlc.NotificationEvent) (*Event, error) {
	payload := map[string]any{}
	if err := json.Unmarshal(row.Payload, &payload); err != nil {
		return nil, fmt.Errorf("failed to decode the notification payload: %w", err)
	}

	return &Event{
		ID: row.ID, Kind: row.Kind, OccurredAt: row.OccurredAt, Payload: payload,
		Audience: Audience{UserIDs: row.Audience, ByRule: row.ByRule},
	}, nil
}

// DispatchArgs は、配信していないイベントを配信するジョブの引数。
type DispatchArgs struct{}

var _ river.JobArgs = new(DispatchArgs)

func (DispatchArgs) Kind() string { return "notification_dispatch" }

// DispatchWorker は、配信していないイベントを配信するジョブを実行する。
type DispatchWorker struct {
	river.WorkerDefaults[DispatchArgs]

	dispatcher *Dispatcher
}

var _ river.Worker[DispatchArgs] = new(DispatchWorker)

// NewDispatchWorker は DispatchWorker を返す。
func NewDispatchWorker(dispatcher *Dispatcher) *DispatchWorker {
	return &DispatchWorker{WorkerDefaults: river.WorkerDefaults[DispatchArgs]{}, dispatcher: dispatcher}
}

func (w *DispatchWorker) Work(ctx context.Context, _ *river.Job[DispatchArgs]) error {
	dispatched, err := w.dispatcher.DispatchOnce(ctx)
	if err != nil {
		return err
	}
	if err := river.RecordOutput(ctx, map[string]int{"dispatched": dispatched}); err != nil {
		return fmt.Errorf("failed to record the job output: %w", err)
	}

	return nil
}

// DispatchPeriodicJob は、配信していないイベントを DispatchInterval ごとに配信する定期ジョブを返す。
func DispatchPeriodicJob() *river.PeriodicJob {
	return river.NewPeriodicJob(
		river.PeriodicInterval(DispatchInterval),
		func() (river.JobArgs, *river.InsertOpts) {
			return DispatchArgs{}, nil
		},
		&river.PeriodicJobOpts{ID: "notification_dispatch", RunOnStart: true},
	)
}
