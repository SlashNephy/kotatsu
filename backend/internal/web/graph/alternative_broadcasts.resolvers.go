package graph

import (
	"context"

	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// AlternativeBroadcasts is the resolver for the alternativeBroadcasts field.
func (r *queryResolver) AlternativeBroadcasts(ctx context.Context, program string) ([]*model.AlternativeBroadcast, error) {
	return r.alternativeBroadcasts(ctx, program)
}

// AlternativeBroadcasts is the resolver for the alternativeBroadcasts field.
func (r *recordingResolver) AlternativeBroadcasts(ctx context.Context, obj *model.Recording) ([]*model.AlternativeBroadcast, error) {
	return r.recordingAlternativeBroadcasts(ctx, obj)
}
