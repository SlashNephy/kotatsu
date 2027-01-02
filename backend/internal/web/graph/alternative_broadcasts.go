package graph

import (
	"context"
	"slices"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/usecase/alternative"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// alternativeBroadcasts は、番組 id と同じエピソードの、これから始まる別の放送を、録れる見込みを添えて返す (#3275、設計書 4.4)。
func (r *Resolver) alternativeBroadcasts(ctx context.Context, id string) ([]*model.AlternativeBroadcast, error) {
	typeName, raw, err := ParseGlobalID(id)
	if err == nil && typeName == archiveType {
		// アーカイブした番組は放送を終えている。番組表にない番組と同じく、何も返さない。
		return []*model.AlternativeBroadcast{}, nil
	}
	if err != nil || typeName != programType {
		return nil, NewError(CodeBadUserInput, "invalid program ID")
	}
	serviceID, eventID, err := parseProgramID(raw)
	if err != nil {
		return nil, err
	}
	broadcasts, err := alternative.Find(ctx, r.db, settings.RecordingDefaults, serviceID, eventID, r.clock.Now(), r.shareTunersByService)
	if err != nil {
		return nil, err
	}

	return r.toAlternativeBroadcasts(ctx, broadcasts)
}

// recordingAlternativeBroadcasts は、録画を録り直せる放送を返す (#3275、設計書 4.4)。
func (r *Resolver) recordingAlternativeBroadcasts(ctx context.Context, obj *model.Recording) ([]*model.AlternativeBroadcast, error) {
	recordingID, err := parseRecordingID(obj.ID)
	if err != nil {
		return nil, err
	}
	broadcasts, err := alternative.FindForRecording(ctx, r.db, settings.RecordingDefaults, recordingID, r.clock.Now(), r.shareTunersByService)
	if err != nil {
		return nil, err
	}

	return r.toAlternativeBroadcasts(ctx, broadcasts)
}

// toAlternativeBroadcasts は、別の放送を GraphQL の形にする。探してから引くまでの間に番組表から消えた番組は、飛ばす。
func (r *Resolver) toAlternativeBroadcasts(ctx context.Context, broadcasts []*alternative.Broadcast) ([]*model.AlternativeBroadcast, error) {
	serviceIDs, eventIDs := make([]int64, 0, len(broadcasts)), make([]int64, 0, len(broadcasts))
	for _, b := range broadcasts {
		serviceIDs, eventIDs = append(serviceIDs, b.ServiceID), append(eventIDs, b.EventID)
	}
	programs, err := r.programsByKeys(ctx, serviceIDs, eventIDs)
	if err != nil {
		return nil, err
	}
	// 放送ごとに読むと、放送の数だけ問い合わせるので、押し出される予約を先にまとめて読んでおく。
	worsened := []uuid.UUID{}
	for _, b := range broadcasts {
		if b.Forecast != nil {
			worsened = append(worsened, b.Forecast.Worsened...)
		}
	}
	if _, err := loadAll(ctx, loadersFrom(ctx).Reservations, worsened); err != nil {
		return nil, err
	}
	result := make([]*model.AlternativeBroadcast, 0, len(broadcasts))
	for _, b := range broadcasts {
		program, ok := programs[programKeyOf(b.ServiceID, b.EventID)]
		if !ok {
			continue
		}
		broadcast := &model.AlternativeBroadcast{Program: program, Forecast: nil}
		if b.Forecast != nil {
			broadcast.Forecast, err = toAlternativeForecast(ctx, b.Forecast)
			if err != nil {
				return nil, err
			}
		}
		result = append(result, broadcast)
	}

	return result, nil
}

// toAlternativeForecast は、録れる見込みを GraphQL の形にする。割り当てを計算した後に消えた予約は外す。
func toAlternativeForecast(ctx context.Context, forecast *alternative.Forecast) (*model.AlternativeBroadcastForecast, error) {
	found, err := loadAll(ctx, loadersFrom(ctx).Reservations, forecast.Worsened)
	if err != nil {
		return nil, err
	}
	found = slices.DeleteFunc(found, func(r *domain.Reservation) bool { return r == nil })
	worsened, err := toReservations(ctx, found...)
	if err != nil {
		return nil, err
	}

	return &model.AlternativeBroadcastForecast{State: forecast.State, Worsened: worsened}, nil
}
