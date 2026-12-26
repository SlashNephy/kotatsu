package graph

import (
	"context"

	"github.com/SlashNephy/kotatsu/internal/lib/buildinfo"
	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
	"github.com/SlashNephy/kotatsu/internal/web/graph/generated"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// Viewer is the resolver for the viewer field.
func (r *queryResolver) Viewer(ctx context.Context) (*model.User, error) {
	principal := auth.PrincipalFrom(ctx)
	if principal == nil {
		return nil, NewError(CodeUnauthenticated, "login required")
	}
	user, err := loadersFrom(ctx).Users.Load(ctx, principal.UserID)()
	if err != nil {
		return nil, err
	}

	return toUser(user), nil
}

// Version is the resolver for the version field.
func (r *queryResolver) Version(ctx context.Context) (*model.AppVersion, error) {
	// バージョンは、古いバージョンの脆弱性を狙う手がかりになるので、Viewer と同じく、ログインしたユーザーにだけ返す。
	if auth.PrincipalFrom(ctx) == nil {
		return nil, NewError(CodeUnauthenticated, "login required")
	}
	build := buildinfo.Get()
	var revision *string
	if build.Revision != "" {
		revision = new(build.Revision)
	}

	return &model.AppVersion{Version: build.Version, Revision: revision, Modified: build.Modified, LatestRelease: r.latestRelease(ctx)}, nil
}

// TimeZone is the resolver for the timeZone field.
func (r *queryResolver) TimeZone(ctx context.Context) (string, error) {
	if auth.PrincipalFrom(ctx) == nil {
		return "", NewError(CodeUnauthenticated, "login required")
	}

	return r.location.String(), nil
}

// Query returns generated.QueryResolver implementation.
func (r *Resolver) Query() generated.QueryResolver { return &queryResolver{r} }

type queryResolver struct{ *Resolver }
