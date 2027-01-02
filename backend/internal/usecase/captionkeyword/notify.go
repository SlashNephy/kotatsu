package captionkeyword

import (
	"context"
	"fmt"
	"strings"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
)

const (
	// notifyWithin は、場面を通知する、放送からの時間の上限 (付録 A)。前の録画の字幕をまとめて生成したときに、通知が続かないようにする。
	// 番組表の番組は、放送が終わってから 24 時間でアーカイブへ移すので (設計書 3.4)、これより長くすると、放送していた番組を番組表から見つけられない場面が出る。
	notifyWithin = 24 * time.Hour
	// unknownBroadcastMargin は、番組が分からないときに同じ放送とみなす、場面の前後の長さ (付録 A)。
	unknownBroadcastMargin = time.Hour
	// maxNotifiedKeyword と maxNotifiedCaption は、通知に載せる語と字幕の文の文字数の上限 (付録 A)。Web Push の本文の上限に収める。
	maxNotifiedKeyword = 50
	maxNotifiedCaption = 100
)

// broadcast は、場面の時刻に放送していた番組。
type broadcast struct {
	from time.Time
	// until は、番組の終わり。決まっていなければ nil。
	until       *time.Time
	name        string
	serviceName string
}

// contains は、時刻 at がこの番組の範囲に入ると分かっているかどうか。終わりが決まっていない番組は、後の時刻には次の番組が始まっているかもしれないので、false を返す。
func (b *broadcast) contains(at time.Time) bool {
	return !at.Before(b.from) && b.until != nil && at.Before(*b.until)
}

// notify は、字幕 target で見つけた字幕キーワード keyword の場面 scenes を、登録したユーザーに通知する (設計書 6.6)。
// 通知するのは、字幕キーワードと放送の組ごとに 1 回だけ。照合のジョブは同時に 1 つしか動かないので、確認してから書くまでに、ほかの照合が同じ通知を書くことはない。
func (w *Worker) notify(ctx context.Context, tx pgx.Tx, keyword *sqlc.CaptionKeyword, target *captions, scenes []Scene) error {
	q := sqlc.New(tx)
	var current *broadcast
	for i := range scenes {
		at := target.startedAt.Add(scenes[i].Start)
		if w.clock.Now().Sub(at) > notifyWithin || (current != nil && current.contains(at)) {
			continue
		}
		var err error
		if current, err = findBroadcast(ctx, q, target, at); err != nil {
			return err
		}
		notified, err := q.HasCaptionKeywordNotification(ctx, sqlc.HasCaptionKeywordNotificationParams{
			KeywordID: keyword.ID.String(), ServiceID: target.serviceID, FromAt: current.from, UntilAt: current.until,
		})
		if err != nil {
			return fmt.Errorf("failed to check the caption keyword notification: %w", err)
		}
		if notified {
			continue
		}
		payload := map[string]any{
			"keywordId": keyword.ID.String(), "keyword": truncate(keyword.Text, maxNotifiedKeyword), "caption": truncate(scenes[i].Text, maxNotifiedCaption),
			"serviceId": target.serviceID, "serviceName": current.serviceName, "name": current.name,
			"broadcastAt": at.UTC().Format(time.RFC3339Nano), "url": w.playURL(target.serviceID, at),
		}
		if err := notification.EmitTo(ctx, tx, w.clock, domain.NotificationKindCaptionKeywordFound, payload,
			&notification.Audience{UserIDs: []uuid.UUID{keyword.UserID}, ByRule: false}); err != nil {
			return err
		}
	}

	return nil
}

// findBroadcast は、時刻 at に放送していた番組を返す。分からなければ、at の前後 unknownBroadcastMargin を、名前のない 1 つの放送とみなす。
func findBroadcast(ctx context.Context, q *sqlc.Queries, target *captions, at time.Time) (*broadcast, error) {
	row, err := q.GetCaptionSceneBroadcast(ctx, sqlc.GetCaptionSceneBroadcastParams{At: at, ServiceID: target.serviceID, RecordingID: target.recordingID})
	if err != nil {
		return nil, fmt.Errorf("failed to find the broadcast of the scene: %w", err)
	}
	if !row.Found {
		return &broadcast{from: at.Add(-unknownBroadcastMargin), until: new(at.Add(unknownBroadcastMargin)), name: "", serviceName: row.ServiceName}, nil
	}
	found := &broadcast{from: row.FromAt, until: nil, name: row.Name, serviceName: row.ServiceName}
	if !row.OpenEnded {
		found.until = &row.UntilAt
	}

	return found, nil
}

// truncate は、text の改行と続いた空白を 1 つの空白にし、limit 文字を超えた分を「…」にする。
func truncate(text string, limit int) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= limit {
		return string(runes)
	}

	return string(runes[:limit]) + "…"
}
