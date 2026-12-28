package graph

import (
	"context"
	"log/slog"
	"net/http"
	"time"
	"uuid"

	"github.com/99designs/gqlgen/graphql"
	"github.com/graph-gophers/dataloader/v7"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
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

// SearchSlots は searchSlots をテストから使う。
type SearchSlots = searchSlots

// NewSearchSlots は newSearchSlots をテストから呼ぶ。
func NewSearchSlots() *SearchSlots {
	return newSearchSlots()
}

// Acquire は acquire をテストから呼ぶ。
func (s *searchSlots) Acquire(ctx context.Context, userID uuid.UUID) (func(), error) {
	return s.acquire(ctx, userID)
}

// Idle は、確保したままの枠も、記録したままのユーザーもないかどうかを返す。
func (s *searchSlots) Idle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.all) == 0 && len(s.users) == 0
}

// CollectPrograms は、slots の枠で collect をテストから呼ぶ。DB を持たないので、枠を確保できないときだけ呼ぶ。
func CollectPrograms(ctx context.Context, slots *SearchSlots) error {
	_, _, err := (&Resolver{searchSlots: slots}).collect(ctx, nil, nil, &query.SearchProgramCandidatesParams{}, 1, false)

	return err
}

// SearchRecordings は、slots の枠で、キーワードで探す listRecordings をテストから呼ぶ。DB を持たないので、枠を確保できないときだけ呼ぶ。
func SearchRecordings(ctx context.Context, slots *SearchSlots) error {
	filter := &model.RecordingFilter{Keywords: siteSearchKeywords([]string{"a"})}
	_, err := (&Resolver{searchSlots: slots, location: time.UTC}).listRecordings(ctx, 1, nil, filter, model.RecordingOrderNewestFirst)

	return err
}

// SearchLibraryFiles は、ライブラリの一覧 libraries と slots の枠で、siteSearchLibraryFiles をテストから呼ぶ。
func SearchLibraryFiles(ctx context.Context, slots *SearchSlots, libraries *medialib.Set, word string) (*model.SiteSearchLibraryFiles, error) {
	resolver := &Resolver{librarySearchSlots: slots, libraries: libraries, logger: slog.New(slog.DiscardHandler)}

	return resolver.siteSearchLibraryFiles(ctx, &model.SiteSearch{Query: word}, 10)
}

// PresentError は、リゾルバーのエラー err を、応答に入れるエラーにする。詳細は logger に記録する。
func PresentError(ctx context.Context, logger *slog.Logger, err error) *gqlerror.Error {
	return errorPresenter(logger)(ctx, err)
}

// ResolvePersistedQueries は、クエリの ID を送るリクエストを、スキーマ schema の tenban として解決してから next に渡すハンドラーを返す。
// バージョンの違う tenban を、1 つのテストのバイナリの中で作るのに使う。
func ResolvePersistedQueries(next http.Handler, own *PersistedQueries, pool *pgxpool.Pool, schema *ast.Schema) http.Handler {
	return newPersistedQueryResolver(own, query.New(pool), schema, slog.New(slog.DiscardHandler)).middleware(next)
}
