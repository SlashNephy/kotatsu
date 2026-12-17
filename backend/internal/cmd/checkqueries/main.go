// checkqueries は、ほかのバージョンの画面のクエリを、今の GraphQL のスキーマで実行できるかを確認する (#2865、設計書 11.4)。
//
// 使い方: go run ./internal/cmd/checkqueries <対応表のファイル>
// 実行できないクエリがあれば、名前と理由を標準エラー出力に書き、終了コード 1 で終わる。
// scripts/check-previous-queries.sh が、直前のリリースの対応表を渡す。
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/SlashNephy/kotatsu/internal/web/graph"
	"github.com/SlashNephy/kotatsu/internal/web/graph/persisted"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: checkqueries <queries.json>")
		os.Exit(2)
	}
	queries, err := persisted.ReadFile(os.Args[1])
	if err == nil {
		err = check(os.Stdout, graph.Schema(), queries)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// errNoQueries は、対応表が空であることを表す。何も確認せずに成功したことにしないよう、失敗にする。
var errNoQueries = errors.New("no queries to check")

// check は、queries のどれかを schema で実行できなければ、実行できないものすべてを並べたエラーを返す。
func check(w io.Writer, schema *ast.Schema, queries map[string]string) error {
	if len(queries) == 0 {
		return errNoQueries
	}
	failures := []string{}
	for _, body := range queries {
		if err := graph.ValidateQuery(schema, body); err != nil {
			// Relay Compiler が作る本文は、1 行目が操作の種類と名前になる。
			name, _, _ := strings.Cut(body, "\n")
			failures = append(failures, fmt.Sprintf("%s\n  %s", strings.TrimRight(name, " ({"), strings.ReplaceAll(strings.TrimSpace(err.Error()), "\n", "\n  ")))
		}
	}
	if len(failures) > 0 {
		slices.Sort(failures)

		return fmt.Errorf("%d of %d queries cannot be executed with the current schema:\n%s\nkeep the fields and arguments that the previous release uses, and remove them after the next release (docs/spec.v1.md 11.4)", len(failures), len(queries), strings.Join(failures, "\n"))
	}
	_, err := fmt.Fprintf(w, "all %d queries can be executed with the current schema\n", len(queries))

	return err
}
