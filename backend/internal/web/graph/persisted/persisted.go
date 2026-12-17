// Package persisted は、画面が使う GraphQL のクエリの、ID と本文の対応表を持つ (#2830、設計書 9.1)。
//
// 対応表 (queries.json) は、frontend の Relay Compiler が生成する。手で書き換えない。
package persisted

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

//go:embed queries.json
var queriesJSON []byte

// Queries は、このバイナリと同じバージョンの画面が使うクエリの、ID から本文への対応を返す。
func Queries() (map[string]string, error) {
	queries := map[string]string{}
	if err := json.Unmarshal(queriesJSON, &queries); err != nil {
		return nil, fmt.Errorf("failed to decode the embedded persisted queries: %w", err)
	}

	return queries, nil
}
