package query

import (
	"context"
	"fmt"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// PersistedQuery は、どれかの tenban が登録した、ID が id のクエリを返す。登録されていなければ pgx.ErrNoRows を包んで返す。
func (q *Queries) PersistedQuery(ctx context.Context, id string) (*domain.PersistedQuery, error) {
	row, err := sqlc.New(q.pool).GetPersistedQuery(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("failed to get the persisted query: %w", err)
	}

	return &domain.PersistedQuery{Body: row.Body, RegisteredAt: row.RegisteredAt}, nil
}
