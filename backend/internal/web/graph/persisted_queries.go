package graph

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
	"github.com/vektah/gqlparser/v2/validator"
	"github.com/vektah/gqlparser/v2/validator/rules"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/query"
)

// PersistedQueries は、この tenban が DB に登録した、画面のクエリの対応表 (#2830、設計書 9.1)。
type PersistedQueries struct {
	// Bodies は、クエリの ID から本文への対応。
	Bodies map[string]string
	// RegisteredAt は、Bodies を登録した、DB の時計での時刻。これより後に登録されたクエリは、新しい tenban のものとみなす。
	RegisteredAt time.Time
}

// persistedQueryFinder は、どれかの tenban が DB に登録したクエリを返す。なければ pgx.ErrNoRows を返す。
type persistedQueryFinder interface {
	PersistedQuery(ctx context.Context, id string) (*domain.PersistedQuery, error)
}

var _ persistedQueryFinder = new(query.Queries)

// persistedQueryResolver は、クエリの ID (documentId) を送るリクエストを、本文 (query) を送るリクエストに直す。
//
// gqlgen は、SSE ではクエリを検証する前に 200 を返し始める。実行できない ID にエラーのステータスを返せるよう、gqlgen に渡す前に処理する。
type persistedQueryResolver struct {
	own    PersistedQueries
	finder persistedQueryFinder
	schema *ast.Schema
	logger *slog.Logger
	// found は、ほかのバージョンの tenban が登録し、今のスキーマで実行できると確認したクエリの、ID (string) から本文 (string) への対応。
	// 実行できなかった ID は、後から登録されたり、登録した時刻が進んだりするので、毎回 DB で探し直す。
	found sync.Map
}

func newPersistedQueryResolver(own *PersistedQueries, finder persistedQueryFinder, schema *ast.Schema, logger *slog.Logger) *persistedQueryResolver {
	if own == nil {
		own = &PersistedQueries{Bodies: map[string]string{}, RegisteredAt: time.Time{}}
	}

	return &persistedQueryResolver{own: *own, finder: finder, schema: schema, logger: logger, found: sync.Map{}}
}

// persistedRequest は、リクエストの本文のうち、ID の解決に使うもの。
type persistedRequest struct {
	DocumentID    *string         `json:"documentId"`
	Query         *string         `json:"query"`
	OperationName string          `json:"operationName"`
	Variables     json.RawMessage `json:"variables"`
}

// resolvedRequest は、ID を解決した後に gqlgen に渡す本文。
type resolvedRequest struct {
	Query         string          `json:"query"`
	OperationName string          `json:"operationName,omitempty"`
	Variables     json.RawMessage `json:"variables,omitempty"`
}

// middleware は、ID を送るリクエストを解決してから next に渡す。実行できない ID には、next を呼ばずにエラーを返す。
// ID を送らないリクエストは、本文を読めないものや JSON でないものも含めて、届いたまま next に渡す。
func (p *persistedQueryResolver) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			// 読めたところまでを戻す。続きを読むと、http.MaxBytesReader が同じエラーを返す。
			next.ServeHTTP(w, withBody(r, io.MultiReader(bytes.NewReader(raw), r.Body), -1))

			return
		}
		var req persistedRequest
		if err := json.Unmarshal(raw, &req); err != nil || req.DocumentID == nil {
			next.ServeHTTP(w, withBody(r, bytes.NewReader(raw), int64(len(raw))))

			return
		}
		if req.Query != nil {
			writeError(w, http.StatusBadRequest, CodeBadUserInput, "documentId and query cannot be used together")

			return
		}
		body, err := p.resolve(r.Context(), *req.DocumentID)
		if err != nil {
			p.writeResolveError(w, r, err)

			return
		}
		resolved, err := json.Marshal(resolvedRequest{Query: body, OperationName: req.OperationName, Variables: req.Variables})
		if err != nil {
			p.writeResolveError(w, r, err)

			return
		}
		next.ServeHTTP(w, withBody(r, bytes.NewReader(resolved), int64(len(resolved))))
	})
}

// withBody は、本文を body に差し替えたリクエストを返す。長さが分からなければ length に -1 を渡す。
func withBody(r *http.Request, body io.Reader, length int64) *http.Request {
	replaced := r.WithContext(r.Context())
	replaced.Body = io.NopCloser(body)
	replaced.ContentLength = length

	return replaced
}

var (
	// errClientOutdated は、送られた ID のクエリを今のスキーマで実行できず、画面を読み込み直す必要があることを表す。
	errClientOutdated = errors.New("the persisted query is not available")
	// errServerOutdated は、この tenban より新しい tenban が登録したクエリで、今のスキーマでは実行できないことを表す。
	errServerOutdated = errors.New("the persisted query requires a newer server")
)

// resolve は、ID が id のクエリの本文を返す。自分の対応表になければ、ほかのバージョンの tenban が DB に登録したものを探す。
func (p *persistedQueryResolver) resolve(ctx context.Context, id string) (string, error) {
	if body, ok := p.own.Bodies[id]; ok {
		return body, nil
	}
	if found, ok := p.found.Load(id); ok {
		if body, ok := found.(string); ok {
			return body, nil
		}
	}
	// PostgreSQL の text は NUL を持てず、問い合わせがエラーになる。登録されていることはない。
	if strings.ContainsRune(id, 0) {
		return "", errClientOutdated
	}
	registered, err := p.finder.PersistedQuery(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", errClientOutdated
		}

		return "", err
	}
	if p.executable(registered.Body) {
		p.found.Store(id, registered.Body)

		return registered.Body, nil
	}
	if registered.RegisteredAt.After(p.own.RegisteredAt) {
		return "", errServerOutdated
	}

	return "", errClientOutdated
}

// executable は、本文 body が今のスキーマの検証を通るかを返す。gqlgen と同じ規則と、同じ字句の数の上限で確認する。
func (p *persistedQueryResolver) executable(body string) bool {
	doc, err := parser.ParseQueryWithTokenLimit(&ast.Source{Name: "", Input: body, BuiltIn: false}, MaxQueryTokens)
	if err != nil {
		return false
	}

	return len(validator.ValidateWithRules(p.schema, doc, rules.NewDefaultRules())) == 0
}

// writeResolveError は、ID を解決できなかったことを、GraphQL のエラーの形で返す。
func (p *persistedQueryResolver) writeResolveError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, errClientOutdated):
		writeError(w, http.StatusBadRequest, CodeClientOutdated, errClientOutdated.Error())
	case errors.Is(err, errServerOutdated):
		writeError(w, http.StatusServiceUnavailable, CodeServerOutdated, errServerOutdated.Error())
	default:
		if r.Context().Err() == nil {
			p.logger.ErrorContext(r.Context(), "failed to resolve a persisted query", slog.Any("error", err))
		}
		if query.IsDatabaseUnreachable(err) {
			writeError(w, http.StatusServiceUnavailable, CodeUnavailable, "the database is unavailable")

			return
		}
		writeError(w, http.StatusInternalServerError, CodeInternal, "internal error")
	}
}
