// Package persistedquery は、画面が使う GraphQL のクエリを DB に登録する (#2830、設計書 9.1)。
//
// ローリング更新の間は、新旧の画面が送るクエリの ID が、新旧どちらの tenban にも届く。
// どの tenban もほかのバージョンの ID から本文を引けるよう、起動するたびに、自分の対応表を登録する。
package persistedquery

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// Register は、ID から本文への対応 queries をすべて登録し、登録した時刻を DB の時計で返す。
// 登録済みのクエリは、登録した時刻だけを進める。ほかのバージョンが登録したクエリは消さない。
func Register(ctx context.Context, db sqlc.DBTX, queries map[string]string) (time.Time, error) {
	ids := slices.Sorted(maps.Keys(queries))
	bodies := make([]string, 0, len(ids))
	for _, id := range ids {
		bodies = append(bodies, queries[id])
	}
	registeredAt, err := sqlc.New(db).RegisterPersistedQueries(ctx, sqlc.RegisterPersistedQueriesParams{Ids: ids, Bodies: bodies})
	if err != nil {
		return time.Time{}, fmt.Errorf("failed to register the persisted queries: %w", err)
	}

	return registeredAt, nil
}
