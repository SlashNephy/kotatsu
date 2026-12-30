package graph

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/usecase/tunerstate"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

const (
	tunerServerDowntimeType = "TunerServerDowntime"
	// messageDowntimeAdmin は、管理者でないユーザーが止める予定を変えようとしたときの、エラーの文。
	messageDowntimeAdmin = "only administrators can change tuner server downtimes"
)

func toTunerServerDowntime(d *tunerstate.Downtime) *model.TunerServerDowntime {
	return &model.TunerServerDowntime{ID: GlobalID(tunerServerDowntimeType, d.ID.String()), StartAt: d.Start, EndAt: d.End}
}

// tunerServerDowntimes は、まだ終わっていない、チューナーサーバーを止める予定を返す (設計書 3.7、#3333)。
func (r *Resolver) tunerServerDowntimes(ctx context.Context) ([]*model.TunerServerDowntime, error) {
	if err := administer(ctx); err != nil {
		return nil, err
	}
	downtimes, err := r.downtimes.List(ctx, r.db)
	if err != nil {
		return nil, err
	}
	models := make([]*model.TunerServerDowntime, 0, len(downtimes))
	for _, d := range downtimes {
		models = append(models, toTunerServerDowntime(d))
	}

	return models, nil
}

// addTunerServerDowntime は、チューナーサーバーを止める予定を登録する。
func (r *Resolver) addTunerServerDowntime(ctx context.Context, startAt, endAt time.Time) (*model.TunerServerDowntime, error) {
	_, actor, err := r.administratorActor(ctx, messageDowntimeAdmin)
	if err != nil {
		return nil, err
	}
	downtime, err := r.downtimes.Add(ctx, r.db, actor, startAt, endAt)
	if errors.Is(err, tunerstate.ErrInvalidDowntime) {
		return nil, NewError(CodeBadUserInput, err.Error())
	}
	if err != nil {
		return nil, err
	}

	return toTunerServerDowntime(downtime), nil
}

// removeTunerServerDowntime は、チューナーサーバーを止める予定を消す。
func (r *Resolver) removeTunerServerDowntime(ctx context.Context, globalID string) (string, error) {
	_, actor, err := r.administratorActor(ctx, messageDowntimeAdmin)
	if err != nil {
		return "", err
	}
	typeName, raw, err := ParseGlobalID(globalID)
	if err != nil || typeName != tunerServerDowntimeType {
		return "", NewError(CodeBadUserInput, "invalid tuner server downtime ID")
	}
	downtimeID, err := uuid.Parse(raw)
	if err != nil {
		return "", NewError(CodeBadUserInput, "invalid tuner server downtime ID")
	}
	err = r.downtimes.Remove(ctx, r.db, actor, downtimeID)
	if errors.Is(err, tunerstate.ErrDowntimeNotFound) {
		return "", NewError(CodeNotFound, "tuner server downtime not found")
	}
	if err != nil {
		return "", err
	}

	return globalID, nil
}
