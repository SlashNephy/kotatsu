package graph

import (
	"context"

	"github.com/99designs/gqlgen/graphql"
	"github.com/graph-gophers/dataloader/v7"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/SlashNephy/kotatsu/internal/lib/clock"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
	"github.com/SlashNephy/kotatsu/internal/web/graph/generated"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// NewLoaders は newLoaders をテストから呼ぶ。
func NewLoaders(pool *pgxpool.Pool) *Loaders {
	clk := new(clock.Real)
	q := query.New(pool)
	resolver := &Resolver{queries: q}

	return newLoaders(pool, q, clk, rule.NewRules(clk, audit.NewRecorder(clk)), resolver.recordingModels)
}

// LoadAll は loadAll をテストから呼ぶ。
func LoadAll[K comparable, V any](ctx context.Context, loader *dataloader.Loader[K, V], keys []K) ([]V, error) {
	return loadAll(ctx, loader, keys)
}

// LoadServices は、pool から引く Loaders を context に入れて、loadServices をテストから呼ぶ。
func LoadServices(ctx context.Context, pool *pgxpool.Pool, keys []int64) ([]*model.Service, error) {
	ctx = context.WithValue(ctx, loadersKey{}, NewLoaders(pool))

	return new(Resolver).loadServices(ctx, keys)
}

// NewExecutableSchema は、ハンドラーと同じ複雑度の決め方で、実行できるスキーマを作る。リゾルバーは持たない。
func NewExecutableSchema() graphql.ExecutableSchema {
	var config generated.Config
	setComplexity(&config.Complexity)

	return generated.NewExecutableSchema(config)
}

// MeasureOperation は、measureOperation をテストから呼び、深さとフィールドの数を返す。
func MeasureOperation(op *ast.OperationDefinition, fragments ast.FragmentDefinitionList) (int, int) {
	size := measureOperation(op, fragments)

	return size.depth, size.fields
}
