package graph

import (
	"context"
	"fmt"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/usecase/capacity"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// deletionCandidates は、プール poolID の空き容量が閾値を下回ったときに消す録画を、消す順に first 件まで返す (設計書 6.1)。
func (r *Resolver) deletionCandidates(ctx context.Context, poolID string, first int) ([]*model.DeletionCandidate, error) {
	if err := administer(ctx); err != nil {
		return nil, err
	}
	if first < 1 || first > capacity.MaxCandidates {
		return nil, NewError(CodeBadUserInput, fmt.Sprintf("first must be between 1 and %d", capacity.MaxCandidates))
	}
	candidates, err := capacity.NewFinder(r.db, r.store).List(ctx, poolID, int32(first))
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(candidates))
	for _, c := range candidates {
		ids = append(ids, c.RecordingID)
	}
	rows, err := r.queries.ListRecordingsByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to get the recordings: %w", err)
	}
	recordings, err := r.recordingModels(ctx, rows)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*model.Recording, len(recordings))
	for _, recording := range recordings {
		byID[recording.ID] = recording
	}
	result := make([]*model.DeletionCandidate, 0, len(candidates))
	for _, c := range candidates {
		// 探している間に消えた録画は飛ばす。
		if recording, ok := byID[GlobalID(recordingType, c.RecordingID.String())]; ok {
			result = append(result, &model.DeletionCandidate{Recording: recording, Size: c.Size})
		}
	}

	return result, nil
}
