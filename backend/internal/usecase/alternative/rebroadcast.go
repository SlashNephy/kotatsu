package alternative

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
)

const (
	// RebroadcastInterval は、失敗した録画の再放送を探す間隔 (付録 A)。
	RebroadcastInterval = time.Hour
	// RebroadcastWindow は、録画に失敗してから、再放送を探し続ける長さ (付録 A)。
	RebroadcastWindow = 30 * 24 * time.Hour
	// rebroadcastTimeout は、1 回のジョブの時間の上限。
	rebroadcastTimeout = 10 * time.Minute
)

// RebroadcastNotifier は、失敗した録画の再放送が後から番組表に載ったことを、録画ごとに 1 回だけ通知する (設計書 6.2、#3275)。
type RebroadcastNotifier struct {
	pool *pgxpool.Pool
	opts *EnricherOptions
}

// NewRebroadcastNotifier は RebroadcastNotifier を返す。
func NewRebroadcastNotifier(pool *pgxpool.Pool, opts *EnricherOptions) *RebroadcastNotifier {
	return &RebroadcastNotifier{pool: pool, opts: opts}
}

// NotifyOnce は、失敗を通知したときに別の放送が見つからなかった録画の再放送を探し、見つかれば通知する。通知した数を返す。
func (n *RebroadcastNotifier) NotifyOnce(ctx context.Context) (int, error) {
	now := n.opts.Clock.Now()
	events, err := sqlc.New(n.pool).ListFailuresWithoutAlternative(ctx, now.Add(-RebroadcastWindow))
	if err != nil {
		return 0, fmt.Errorf("failed to list the failed recordings without alternatives: %w", err)
	}
	notified := 0
	for i := range events {
		sent, err := n.notify(ctx, &events[i], now)
		if err != nil {
			return notified, err
		}
		if sent {
			notified++
		}
	}

	return notified, nil
}

// notify は、失敗の通知 row の録画の再放送を探し、見つかれば通知する。通知したら true を返す。
// 再放送がもう予約されていれば、することがないので通知しない。
func (n *RebroadcastNotifier) notify(ctx context.Context, row *sqlc.NotificationEvent, now time.Time) (bool, error) {
	payload := map[string]any{}
	if err := json.Unmarshal(row.Payload, &payload); err != nil {
		return false, fmt.Errorf("failed to decode the notification payload: %w", err)
	}
	text, _ := payload["recordingId"].(string)
	recordingID, err := uuid.Parse(text)
	if err != nil {
		return false, fmt.Errorf("failed to parse the recording ID of the notification %s: %w", row.ID, err)
	}
	broadcasts, err := FindForRecording(ctx, n.pool, n.opts.Defaults, recordingID, now, n.opts.ShareByService)
	if err != nil {
		return false, err
	}
	broadcast := Recommend(broadcasts)
	if broadcast == nil {
		return false, nil
	}

	found := alternativePayload(broadcast, n.opts.RecordingURL(recordingID))
	encoded, err := json.Marshal(found)
	if err != nil {
		return false, fmt.Errorf("failed to encode the alternative: %w", err)
	}
	sent := false
	err = pgx.BeginFunc(ctx, n.pool, func(tx pgx.Tx) error {
		// 見つかった放送を失敗の通知にも書き添え、2 回目からは探さないようにする。ほかの nekonote が先に書いていれば、何もしない。
		claimed, err := sqlc.New(tx).AttachAlternativeToFailure(ctx, sqlc.AttachAlternativeToFailureParams{ID: row.ID, Alternative: encoded})
		if err != nil {
			return fmt.Errorf("failed to attach the alternative: %w", err)
		}
		if claimed == 0 || broadcast.Reserved {
			return nil
		}
		// 失敗の通知と同じ材料を載せ、同じユーザーに届ける。
		for _, key := range []string{"recordingId", "name", "serviceName", "startAt", "endAt", "reservationKind", "rules"} {
			if value, ok := payload[key]; ok {
				found[key] = value
			}
		}
		var audience *notification.Audience
		if row.Audience != nil || row.ByRule {
			audience = &notification.Audience{UserIDs: row.Audience, ByRule: row.ByRule}
		}
		if err := notification.EmitTo(ctx, tx, n.opts.Clock, domain.NotificationKindRerecordingAvailable, found, audience); err != nil {
			return fmt.Errorf("failed to notify the rebroadcast of the recording %s: %w", recordingID, err)
		}
		sent = true

		return nil
	})
	if err != nil {
		return false, fmt.Errorf("failed to save the rebroadcast: %w", err)
	}

	return sent, nil
}

// RebroadcastArgs は、失敗した録画の再放送を探すジョブの引数。
type RebroadcastArgs struct{}

var _ river.JobArgs = new(RebroadcastArgs)

// Kind はジョブの種類の名前を返す。
func (RebroadcastArgs) Kind() string { return "rebroadcast_notify" }

// RebroadcastWorker は、失敗した録画の再放送を探すジョブを実行する。
type RebroadcastWorker struct {
	river.WorkerDefaults[RebroadcastArgs]

	notifier *RebroadcastNotifier
}

var _ river.Worker[RebroadcastArgs] = new(RebroadcastWorker)

// NewRebroadcastWorker は RebroadcastWorker を返す。
func NewRebroadcastWorker(notifier *RebroadcastNotifier) *RebroadcastWorker {
	return &RebroadcastWorker{WorkerDefaults: river.WorkerDefaults[RebroadcastArgs]{}, notifier: notifier}
}

// Timeout は、1 回のジョブの時間の上限を返す。
func (w *RebroadcastWorker) Timeout(*river.Job[RebroadcastArgs]) time.Duration {
	return rebroadcastTimeout
}

func (w *RebroadcastWorker) Work(ctx context.Context, _ *river.Job[RebroadcastArgs]) error {
	notified, err := w.notifier.NotifyOnce(ctx)
	if err != nil {
		return err
	}
	if err := river.RecordOutput(ctx, map[string]int{"notified": notified}); err != nil {
		return fmt.Errorf("failed to record the job output: %w", err)
	}

	return nil
}

// RebroadcastPeriodicJob は、失敗した録画の再放送を RebroadcastInterval ごとに探す定期ジョブを返す。
func RebroadcastPeriodicJob() *river.PeriodicJob {
	return river.NewPeriodicJob(
		river.PeriodicInterval(RebroadcastInterval),
		func() (river.JobArgs, *river.InsertOpts) {
			return RebroadcastArgs{}, nil
		},
		&river.PeriodicJobOpts{ID: "rebroadcast_notify", RunOnStart: true},
	)
}
