package graph

import (
	"context"

	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// DeletionCandidates is the resolver for the deletionCandidates field.
func (r *queryResolver) DeletionCandidates(ctx context.Context, poolID string, first int) ([]*model.DeletionCandidate, error) {
	return r.deletionCandidates(ctx, poolID, first)
}
