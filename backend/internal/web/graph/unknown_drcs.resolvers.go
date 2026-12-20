package graph

import (
	"context"

	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// ReportUnknownDrcs is the resolver for the reportUnknownDrcs field.
func (r *mutationResolver) ReportUnknownDrcs(ctx context.Context, glyphs []*model.DrcsGlyphInput) (bool, error) {
	return r.reportUnknownDRCS(ctx, glyphs)
}

// UnknownDrcs is the resolver for the unknownDrcs field.
func (r *queryResolver) UnknownDrcs(ctx context.Context) ([]*model.UnknownDrcs, error) {
	return r.unknownDRCS(ctx)
}
