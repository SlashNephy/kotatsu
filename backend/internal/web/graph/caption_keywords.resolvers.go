package graph

import (
	"context"

	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// CreateCaptionKeyword is the resolver for the createCaptionKeyword field.
func (r *mutationResolver) CreateCaptionKeyword(ctx context.Context, input model.CaptionKeywordSettingsInput) (*model.CaptionKeyword, error) {
	return r.saveCaptionKeyword(ctx, nil, &input)
}

// UpdateCaptionKeyword is the resolver for the updateCaptionKeyword field.
func (r *mutationResolver) UpdateCaptionKeyword(ctx context.Context, id string, input model.CaptionKeywordSettingsInput) (*model.CaptionKeyword, error) {
	return r.saveCaptionKeyword(ctx, &id, &input)
}

// DeleteCaptionKeyword is the resolver for the deleteCaptionKeyword field.
func (r *mutationResolver) DeleteCaptionKeyword(ctx context.Context, id string) (string, error) {
	return r.deleteCaptionKeyword(ctx, id)
}

// CaptionKeywords is the resolver for the captionKeywords field.
func (r *queryResolver) CaptionKeywords(ctx context.Context) ([]*model.CaptionKeyword, error) {
	return r.listCaptionKeywords(ctx)
}

// CaptionScenes is the resolver for the captionScenes field.
func (r *queryResolver) CaptionScenes(ctx context.Context, first int, after *string, keywordID *string) (*model.CaptionSceneConnection, error) {
	return r.listCaptionScenes(ctx, first, after, keywordID)
}
