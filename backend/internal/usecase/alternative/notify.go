package alternative

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
	"github.com/SlashNephy/kotatsu/internal/usecase/notification"
)

// payloadAlternative は、通知の payload の、別の放送の項目。
const payloadAlternative = "alternative"

// EnricherOptions は、NewEnricher に渡すもの。
type EnricherOptions struct {
	Clock clock.Clock
	// Defaults と ShareByService は、assign.Load に渡すもの。
	Defaults       assign.DefaultsFunc
	ShareByService bool
	// ConflictURL と RecordingURL は、通知を押したときに開く、競合の比較と録画の詳細のパスを返す。どちらにも、別の放送が並ぶ。
	ConflictURL  func(reservationID uuid.UUID) string
	RecordingURL func(recordingID uuid.UUID) string
}

// Enricher は、競合と録画の失敗の通知に、同じエピソードを録れる別の放送を書き添える (設計書 6.2、#3275)。
type Enricher struct {
	opts *EnricherOptions
}

var _ notification.Enricher = new(Enricher)

// NewEnricher は Enricher を返す。
func NewEnricher(opts *EnricherOptions) *Enricher {
	return &Enricher{opts: opts}
}

// Enriches は、競合と録画の失敗のときに true を返す。
func (e *Enricher) Enriches(kind domain.NotificationKind) bool {
	return kind == domain.NotificationKindReservationConflict || kind == domain.NotificationKindRecordingFailed
}

// Enrich は、イベントの payload に、別の放送 (alternative) と、それを選べる画面のパス (url) を足す。
// 録画の失敗では、別の放送が見つからないか、探せなければ、alternative を null にする。後から番組表に載った放送を、RebroadcastNotifier が探す。
func (e *Enricher) Enrich(ctx context.Context, db sqlc.DBTX, event *notification.Event) (bool, error) {
	if event.Kind == domain.NotificationKindReservationConflict {
		return e.enrichConflict(ctx, db, event)
	}

	return e.enrichFailure(ctx, db, event)
}

func (e *Enricher) enrichConflict(ctx context.Context, db sqlc.DBTX, event *notification.Event) (bool, error) {
	reservationID, ok := payloadID(event, "reservationId")
	if !ok {
		return false, nil
	}
	broadcasts, err := e.forReservation(ctx, db, reservationID, e.opts.Clock.Now())
	if err != nil {
		return false, err
	}
	broadcast := Recommend(broadcasts)
	if broadcast == nil {
		return false, nil
	}
	maps.Copy(event.Payload, alternativePayload(broadcast, e.opts.ConflictURL(reservationID)))

	return true, nil
}

func (e *Enricher) enrichFailure(ctx context.Context, db sqlc.DBTX, event *notification.Event) (bool, error) {
	recordingID, ok := payloadID(event, "recordingId")
	if !ok {
		return false, nil
	}
	event.Payload[payloadAlternative] = nil
	broadcasts, err := FindForRecording(ctx, db, e.opts.Defaults, recordingID, e.opts.Clock.Now(), e.opts.ShareByService)
	if err != nil {
		return true, err
	}
	if broadcast := Recommend(broadcasts); broadcast != nil {
		maps.Copy(event.Payload, alternativePayload(broadcast, e.opts.RecordingURL(recordingID)))
	}

	return true, nil
}

// alternativePayload は、通知の payload に足す、別の放送 broadcast と、それを選べる画面のパス url を返す。
func alternativePayload(broadcast *Broadcast, url string) map[string]any {
	return map[string]any{
		payloadAlternative: map[string]any{
			"name": broadcast.Name, "serviceName": broadcast.ServiceName, "startAt": broadcast.StartAt, "reserved": broadcast.Reserved,
		},
		"url": url,
	}
}

// forReservation は、予約した番組の別の放送を返す。番組と対応しない時刻予約では、空を返す。
func (e *Enricher) forReservation(ctx context.Context, db sqlc.DBTX, reservationID uuid.UUID, now time.Time) ([]*Broadcast, error) {
	reservation, err := sqlc.New(db).GetReservation(ctx, reservationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return []*Broadcast{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get the reservation: %w", err)
	}
	if reservation.EventID == nil {
		return []*Broadcast{}, nil
	}

	return Find(ctx, db, e.opts.Defaults, reservation.ServiceID, *reservation.EventID, now, e.opts.ShareByService)
}

// Recommend は、別の放送 broadcasts (放送の早い順) から、通知に書く 1 つを選ぶ。なければ nil を返す (設計書 6.2)。
// 全体を録れる見込みの、予約のある放送を先に、なければ、予約してもほかの予約を悪くせずに全体を録れる放送を選ぶ。
// 無効にした予約のある放送は、ユーザーが録らないと決めたものなので、選ばない。
func Recommend(broadcasts []*Broadcast) *Broadcast {
	var recordable *Broadcast
	for _, b := range broadcasts {
		if b.Forecast == nil || b.Forecast.State != domain.AssignmentStateOK || len(b.Forecast.Worsened) > 0 {
			continue
		}
		if b.Reserved {
			return b
		}
		if recordable == nil {
			recordable = b
		}
	}

	return recordable
}

// payloadID は、イベントの payload の key の ID を返す。なければ false を返す。
func payloadID(event *notification.Event, key string) (uuid.UUID, bool) {
	text, _ := event.Payload[key].(string)
	parsed, err := uuid.Parse(text)

	return parsed, err == nil
}
