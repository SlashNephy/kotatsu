package graph

import (
	"context"

	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// ReservationConflict is the resolver for the reservationConflict field.
func (r *queryResolver) ReservationConflict(ctx context.Context, reservation string, changes []*model.ReservationConflictChange) (*model.ReservationConflict, error) {
	return r.reservationConflict(ctx, reservation, changes)
}
