package graph

import (
	"context"

	"github.com/SlashNephy/kotatsu/internal/web/graph/generated"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// Current is the resolver for the current field.
func (r *captureLibraryFileResolver) Current(ctx context.Context, obj *model.CaptureLibraryFile) (bool, error) {
	return r.captureLibraryFileCurrent(ctx, obj), nil
}

// DeleteCapture is the resolver for the deleteCapture field.
func (r *mutationResolver) DeleteCapture(ctx context.Context, id string) (string, error) {
	return r.deleteCapture(ctx, id)
}

// Captures is the resolver for the captures field.
func (r *queryResolver) Captures(ctx context.Context, first int, after *string, keyword *string) (*model.CaptureConnection, error) {
	return r.listCaptures(ctx, first, after, keyword)
}

// CapturesAvailable is the resolver for the capturesAvailable field.
func (r *queryResolver) CapturesAvailable(ctx context.Context) (bool, error) {
	return r.capturesAvailable(ctx)
}

// CaptureUsage is the resolver for the captureUsage field.
func (r *userResolver) CaptureUsage(ctx context.Context, obj *model.User) (*model.CaptureUsage, error) {
	return r.captureUsage(ctx, obj)
}

// CaptureLibraryFile returns generated.CaptureLibraryFileResolver implementation.
func (r *Resolver) CaptureLibraryFile() generated.CaptureLibraryFileResolver {
	return &captureLibraryFileResolver{r}
}

type captureLibraryFileResolver struct{ *Resolver }
