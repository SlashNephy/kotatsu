package cli

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SlashNephy/kotatsu/internal/infra/jobs"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/aribcaption"
	"github.com/SlashNephy/kotatsu/internal/usecase/autocaption"
	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
	"github.com/SlashNephy/kotatsu/internal/usecase/segjoin"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/usecase/thumbnail"
	"github.com/SlashNephy/kotatsu/internal/usecase/transcode"
	"github.com/SlashNephy/kotatsu/internal/usecase/watch"
	"github.com/SlashNephy/kotatsu/internal/usecase/webhook"
	"github.com/SlashNephy/kotatsu/internal/usecase/webpush"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

// notificationParts は、nekonote で、通知するイベントを配信し、Webhook と Web Push で送るジョブの Worker (設計書 6.2)。
// 視聴予約を、放送の少し前に通知するジョブの Worker も持つ (設計書 4.8)。
type notificationParts struct {
	dispatch        *notification.DispatchWorker
	webhookDelivery *webhook.DeliverWorker
	webPushDelivery *webpush.DeliverWorker
	watchNotify     *watch.NotifyWorker
}

// locationOf は、表示のタイムゾーンを返す (設計書 8.1)。通知の本文の日時に使う。
func locationOf(deps *Deps) (*time.Location, error) {
	return deps.Config.Location()
}

// newWebhookDeliverWorker は、Webhook を配信する Worker を作る。
func newWebhookDeliverWorker(deps *Deps, pool *pgxpool.Pool, store *webhook.Store, clk clock.Clock, location *time.Location) *webhook.DeliverWorker {
	return webhook.NewDeliverWorker(pool, store, clk, location, deps.Network)
}

// newWebPushDeliverWorker は、Web Push を配信する Worker を作る。送り手の連絡先は、管理者が画面で変える (#1869) ので、送るたびに読む。
func newWebPushDeliverWorker(
	deps *Deps, pool *pgxpool.Pool, service *webpush.Service, clk clock.Clock, location *time.Location,
) *webpush.DeliverWorker {
	subject := func(ctx context.Context) (string, error) {
		system, err := settings.Load(ctx, pool)
		if err != nil {
			return "", err
		}

		return system.WebPushSubjectOrDefault(), nil
	}

	return webpush.NewDeliverWorker(pool, service, clk, subject, location, webpush.NewHTTPClient(deps.PublicNetwork, deps.Network))
}

// newWatchNotifyWorker は、視聴予約を、放送の少し前に、予約したユーザーに通知する Worker を作る (設計書 4.8)。
// 通知を押すと、そのサービスのライブ視聴を開く。
func newWatchNotifyWorker(pool *pgxpool.Pool, clk clock.Clock) *watch.NotifyWorker {
	return watch.NewNotifyWorker(watch.NewNotifier(pool, clk, graph.ServiceLiveURL))
}

// newDispatcher は、通知するイベントを、ユーザーごとの画面内の通知に配信する部品を作る。
// 配信するときに、Webhook と Web Push の配信、録画のファイルをつなぐジョブ、CM の区間を見分けるジョブ、字幕を自動生成するジョブ、
// ARIB 字幕の文を取り出すジョブ、変換のジョブ、
// 録画を始めたときの代表画像のジョブを inserter で入れる。
func newDispatcher(pool *pgxpool.Pool, clk clock.Clock, inserter *jobs.Client) *notification.Dispatcher {
	return notification.NewDispatcher(pool, clk,
		webhook.NewEnqueuer(inserter), webpush.NewEnqueuer(inserter), segjoin.NewEnqueuer(inserter),
		cmdetect.NewEnqueuer(inserter, clk), autocaption.NewEnqueuer(inserter, clk), aribcaption.NewEnqueuer(inserter), transcode.NewEnqueuer(inserter),
		thumbnail.NewStartEnqueuer(inserter, clk))
}
