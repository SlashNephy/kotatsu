// Package persisted は、画面が使う GraphQL のクエリの、ID と本文の対応表を持つ (#2830、設計書 9.1)。
//
// 対応表 (queries.json) は、frontend の Relay Compiler が生成する。手で書き換えない。
package persisted

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
)

//go:embed queries.json
var queriesJSON []byte

// Queries は、このバイナリと同じバージョンの画面が使うクエリの、ID から本文への対応を返す。
func Queries() (map[string]string, error) {
	return decode(queriesJSON)
}

// ReadFile は、path の対応表の、ID から本文への対応を返す。
func ReadFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	return decode(data)
}

func decode(data []byte) (map[string]string, error) {
	queries := map[string]string{}
	if err := json.Unmarshal(data, &queries); err != nil {
		return nil, fmt.Errorf("failed to decode the persisted queries: %w", err)
	}

	return queries, nil
}
