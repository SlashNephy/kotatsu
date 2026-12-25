// checkdefaults は、設計書 付録 A「既定値の一覧」が、実装の既定値と食い違っていないかを確認する (#2960)。
//
// 使い方: go run ./internal/cmd/checkdefaults <設計書のファイル>
// 食い違う行か、見つからない行があれば、項目の名前と両方の値を標準エラー出力に書き、終了コード 1 で終わる。
//
// 対象は、設定ファイルの既定値と、画面から変える全体の設定の既定値 (defaults.go)。
// 設計書は Go のモジュールの外にあり、go test は変更に気づかずキャッシュの結果を返すので、テストではなくコマンドにしている。
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
)

// appendixHeading は、既定値の一覧の見出し。次の見出しまでのテーブルを読む。
const appendixHeading = "## 付録 A. 既定値の一覧"

func main() {
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: checkdefaults <spec.md>")
		os.Exit(2)
	}
	spec, err := os.ReadFile(flag.Arg(0))
	if err == nil {
		err = check(string(spec), implemented())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// row は、既定値の一覧の 1 行。
type row struct {
	item  string
	value string
}

// check は、want のすべての既定値が、設計書の一覧に同じ値で書かれているかを確認する。
func check(spec string, want []expected) error {
	rows := parse(spec)
	if len(rows) == 0 {
		return fmt.Errorf("no defaults found under %q", appendixHeading)
	}

	errs := []error{}
	for _, w := range want {
		found := []row{}
		for _, r := range rows {
			if startsWithTerm(r.item, w.item) {
				found = append(found, r)
			}
		}
		switch {
		case len(found) != 1:
			errs = append(errs, fmt.Errorf("%q: found %d rows, want 1", w.item, len(found)))
		case !startsWithTerm(found[0].value, w.value):
			errs = append(errs, fmt.Errorf("%q: the spec says %q, but the implementation defaults to %q", w.item, found[0].value, w.value))
		}
	}

	return errors.Join(errs...)
}

// parse は、設計書から、既定値の一覧の行を読む。
func parse(spec string) []row {
	rows := []row{}
	inAppendix := false
	for line := range strings.Lines(spec) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "## ") {
			inAppendix = line == appendixHeading

			continue
		}
		cells := strings.Split(line, "|")
		// 「| 項目 | 既定値 | 区分 |」は、両端の空の要素を入れて 5 つに分かれる。
		if !inAppendix || len(cells) != 5 {
			continue
		}
		rows = append(rows, row{item: strings.TrimSpace(cells[1]), value: strings.TrimSpace(cells[2])})
	}

	return rows
}

// startsWithTerm は、s が term だけか、term の後に補足を続けたものかを返す。
// 「1時間」と「1時間30分」のような別の値を同じとみなさないよう、補足の始まりは決まった形に限る。
func startsWithTerm(s, term string) bool {
	rest, ok := strings.CutPrefix(s, term)
	if !ok {
		return false
	}

	return rest == "" || strings.HasPrefix(rest, "（") || strings.HasPrefix(rest, "。") || strings.HasPrefix(rest, "で、")
}
