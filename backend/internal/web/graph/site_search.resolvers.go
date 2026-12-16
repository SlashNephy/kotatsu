package graph

import (
	"context"

	"github.com/SlashNephy/kotatsu/internal/web/graph/generated"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// SiteSearch is the resolver for the siteSearch field.
func (r *queryResolver) SiteSearch(ctx context.Context, query string) (*model.SiteSearch, error) {
	return r.siteSearch(ctx, query)
}

// Programs is the resolver for the programs field.
func (r *siteSearchResolver) Programs(ctx context.Context, obj *model.SiteSearch, first int) (*model.ProgramConnection, error) {
	return r.siteSearchPrograms(ctx, obj, first)
}

// Recordings is the resolver for the recordings field.
func (r *siteSearchResolver) Recordings(ctx context.Context, obj *model.SiteSearch, first int) (*model.RecordingConnection, error) {
	return r.siteSearchRecordings(ctx, obj, first)
}

// LibraryFiles is the resolver for the libraryFiles field.
func (r *siteSearchResolver) LibraryFiles(ctx context.Context, obj *model.SiteSearch, first int) (*model.SiteSearchLibraryFiles, error) {
	return r.siteSearchLibraryFiles(ctx, obj, first)
}

// Rules is the resolver for the rules field.
func (r *siteSearchResolver) Rules(ctx context.Context, obj *model.SiteSearch, first int) (*model.SiteSearchRules, error) {
	return r.siteSearchRules(ctx, obj, first)
}

// WatchRules is the resolver for the watchRules field.
func (r *siteSearchResolver) WatchRules(ctx context.Context, obj *model.SiteSearch, first int) (*model.SiteSearchWatchRules, error) {
	return r.siteSearchWatchRules(ctx, obj, first)
}

// Reservations is the resolver for the reservations field.
func (r *siteSearchResolver) Reservations(ctx context.Context, obj *model.SiteSearch, first int) (*model.SiteSearchReservations, error) {
	return r.siteSearchReservations(ctx, obj, first)
}

// WatchReservations is the resolver for the watchReservations field.
func (r *siteSearchResolver) WatchReservations(ctx context.Context, obj *model.SiteSearch, first int) (*model.SiteSearchWatchReservations, error) {
	return r.siteSearchWatchReservations(ctx, obj, first)
}

// SiteSearch returns generated.SiteSearchResolver implementation.
func (r *Resolver) SiteSearch() generated.SiteSearchResolver { return &siteSearchResolver{r} }

type siteSearchResolver struct{ *Resolver }
