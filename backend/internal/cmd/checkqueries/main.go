// checkqueries は、ほかのバージョンの画面のクエリを、今の GraphQL のスキーマで実行できるかを確認する (#2865、設計書 11.4)。
// クエリの変数が使う入力の型も、そのバージョンのスキーマと比較し、前の画面が送る値を受け付けなくなる変更がないかを確認する (#2871)。
//
// 使い方: go run ./internal/cmd/checkqueries <対応表のファイル> <そのバージョンのスキーマのファイル>
// 実行できないクエリか、受け付けなくなる入力の型があれば、名前と理由を標準エラー出力に書き、終了コード 1 で終わる。
// scripts/check-previous-queries.sh が、直前のリリースの対応表と frontend/schema.graphql を渡す。
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/SlashNephy/kotatsu/internal/web/graph"
	"github.com/SlashNephy/kotatsu/internal/web/graph/persisted"
)

func main() {
	flag.Parse()
	if flag.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "usage: checkqueries <queries.json> <schema.graphql>")
		os.Exit(2)
	}
	queries, err := persisted.ReadFile(flag.Arg(0))
	var previous *ast.Schema
	if err == nil {
		previous, err = loadSchema(flag.Arg(1))
	}
	if err == nil {
		err = check(os.Stdout, previous, graph.Schema(), queries)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// errNoQueries は、対応表が空であることを表す。何も確認せずに成功したことにしないよう、失敗にする。
var errNoQueries = errors.New("no queries to check")

// loadSchema は、printschema が出力したスキーマのファイルを読む。
func loadSchema(path string) (*ast.Schema, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	schema, err := gqlparser.LoadSchema(&ast.Source{Name: path, Input: string(body), BuiltIn: false})
	if err != nil {
		return nil, fmt.Errorf("failed to load %s: %w", path, err)
	}

	return schema, nil
}

// check は、queries のどれかを schema で実行できないか、queries の変数が使う入力の型を previous から schema へ変えて
// 前の値を受け付けなくなっていれば、そのすべてを並べたエラーを返す。
func check(w io.Writer, previous, schema *ast.Schema, queries map[string]string) error {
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
	errs := []error{}
	if len(failures) > 0 {
		slices.Sort(failures)
		errs = append(errs, fmt.Errorf("%d of %d queries cannot be executed with the current schema:\n%s", len(failures), len(queries), strings.Join(failures, "\n")))
	}
	if inputs := checkInputs(previous, schema, queries); len(inputs) > 0 {
		errs = append(errs, fmt.Errorf("%d changes of the input types no longer accept the variables of the queries:\n%s", len(inputs), strings.Join(inputs, "\n")))
	}
	if len(errs) > 0 {
		return fmt.Errorf("%w\nkeep the fields, arguments, input fields and enum values that the previous release uses, and remove them after the next release (docs/spec.v1.md 11.4)", errors.Join(errs...))
	}
	_, err := fmt.Fprintf(w, "all %d queries and their input types can be executed with the current schema\n", len(queries))

	return err
}
