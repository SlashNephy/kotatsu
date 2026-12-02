package query

import (
	"context"
	"fmt"
)

// CountJobsByState は、River のジョブの数を、状態 (River の小文字の名前) ごとに返す (#1279)。ジョブのない状態は含めない。
func (q *Queries) CountJobsByState(ctx context.Context) (map[string]int, error) {
	// River のテーブルは sqlc のスキーマにないので、直接書く。
	rows, err := q.pool.Query(ctx, "SELECT state::text, count(*) FROM river_job GROUP BY state")
	if err != nil {
		return nil, fmt.Errorf("failed to count jobs: %w", err)
	}
	defer rows.Close()
	counts := map[string]int{}
	for rows.Next() {
		var state string
		var count int
		if err := rows.Scan(&state, &count); err != nil {
			return nil, fmt.Errorf("failed to read the job counts: %w", err)
		}
		counts[state] = count
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to read the job counts: %w", err)
	}

	return counts, nil
}
