package graph

import (
	"context"

	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// AlternativeBroadcasts is the resolver for the alternativeBroadcasts field.
func (r *queryResolver) AlternativeBroadcasts(ctx context.Context, program string) ([]*model.AlternativeBroadcast, error) {
	return r.alternativeBroadcasts(ctx, program)
}
