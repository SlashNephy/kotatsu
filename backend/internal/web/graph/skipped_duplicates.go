package graph

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// skippedDuplicates は、重複の回避、エピソードのグループ化、前のエピソードを録らない設定で予約しなかった番組を返す。
func (r *Resolver) skippedDuplicates(ctx context.Context) ([]*model.SkippedDuplicate, error) {
	if _, err := viewer(ctx); err != nil {
		return nil, err
	}
	skipped, err := rule.FindSkippedDuplicates(ctx, r.db, r.clock, r.location)
	if err != nil {
		return nil, err
	}
	type key struct{ serviceID, eventID int64 }
	// スキップした番組と、代わりに録る放送を、まとめて引く。
	keys := map[key]bool{}
	recordedServices := map[int64]bool{}
	for _, s := range skipped {
		keys[key{serviceID: s.ServiceID, eventID: s.EventID}] = true
		if s.Instead != nil {
			keys[key{serviceID: s.Instead.ServiceID, eventID: s.Instead.EventID}] = true
		}
		if s.Recorded != nil {
			recordedServices[s.Recorded.ServiceID] = true
		}
	}
	serviceIDs := make([]int64, 0, len(keys))
	eventIDs := make([]int64, 0, len(keys))
	for k := range keys {
		serviceIDs = append(serviceIDs, k.serviceID)
		eventIDs = append(eventIDs, k.eventID)
	}
	rows, err := r.queries.ListGuideProgramsByKeys(ctx, query.ListGuideProgramsByKeysParams{ServiceIDs: serviceIDs, EventIDs: eventIDs})
	if err != nil {
		return nil, fmt.Errorf("failed to list the programs: %w", err)
	}
	programs := make(map[key]*model.Program, len(rows))
	for i := range rows {
		program, err := toProgram(&rows[i])
		if err != nil {
			return nil, err
		}
		programs[key{serviceID: rows[i].ServiceID, eventID: rows[i].EventID}] = program
	}
	loaded, err := r.loadServices(ctx, slices.Sorted(maps.Keys(recordedServices)))
	if err != nil {
		return nil, err
	}
	services := make(map[int64]*model.Service, len(loaded))
	for _, s := range loaded {
		services[s.MirakurunID()] = s
	}

	recordings, err := r.skippedRecordings(ctx, skipped)
	if err != nil {
		return nil, err
	}

	result := make([]*model.SkippedDuplicate, 0, len(skipped))
	for _, s := range skipped {
		program, ok := programs[key{serviceID: s.ServiceID, eventID: s.EventID}]
		// 計算した後に番組が消えていれば、飛ばす。
		if !ok {
			continue
		}
		rules := make([]*model.SkippedRule, 0, len(s.Rules))
		for _, skippedRule := range s.Rules {
			rules = append(rules, &model.SkippedRule{ID: GlobalID(ruleType, skippedRule.ID.String()), Name: skippedRule.Name})
		}
		item := &model.SkippedDuplicate{
			Program: program, Rules: rules, Reason: s.Reason, LastRecordedAt: s.LastRecordedAt, Recorded: nil, Instead: nil,
			LaterEpisode: s.LaterEpisode,
		}
		if s.Recorded != nil {
			item.Recorded = &model.SkippedRecording{
				Service: services[s.Recorded.ServiceID], Name: s.Recorded.Name, EndAt: s.Recorded.EndAt, Recording: nil,
			}
			if s.Recorded.RecordingID != nil {
				// 録画を消していれば、null のままにする。
				item.Recorded.Recording = recordings[*s.Recorded.RecordingID]
			}
		}
		if s.Instead != nil {
			item.Instead = programs[key{serviceID: s.Instead.ServiceID, eventID: s.Instead.EventID}]
		}
		result = append(result, item)
	}

	return result, nil
}

// skippedRecordings は、スキップの理由にある、録った録画を、ID ごとにまとめて読む (#2559)。消した録画は入らない。
func (r *Resolver) skippedRecordings(ctx context.Context, skipped []*rule.SkippedDuplicate) (map[uuid.UUID]*model.Recording, error) {
	ids := make([]uuid.UUID, 0, len(skipped))
	for _, s := range skipped {
		if s.Recorded != nil && s.Recorded.RecordingID != nil {
			ids = append(ids, *s.Recorded.RecordingID)
		}
	}
	byID := make(map[uuid.UUID]*model.Recording, len(ids))
	if len(ids) == 0 {
		return byID, nil
	}
	rows, err := r.queries.ListRecordingsByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recordings of the skipped duplicates: %w", err)
	}
	models, err := r.recordingModels(ctx, rows)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if i < len(models) {
			byID[rows[i].ID] = models[i]
		}
	}

	return byID, nil
}
