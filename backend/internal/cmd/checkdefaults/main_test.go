package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCheck は、一覧の行と実装の既定値の食い違い、行の見つからない項目、同じ項目の重なりを見つけることを確認する (#2960)。
func TestCheck(t *testing.T) {
	t.Parallel()

	const header = "## 付録 A. 既定値の一覧\n\n| 項目 | 既定値 | 区分 |\n|---|---|---|\n"
	want := []expected{{item: "保持時間", value: "1時間"}}

	for name, tt := range map[string]struct {
		spec string
		// err は、エラーに含まれる文。空なら、エラーにならない。
		err string
	}{
		"同じ値":           {spec: header + "| 保持時間 | 1時間 | 合意 |\n", err: ""},
		"項目と値に補足がある":    {spec: header + "| 保持時間（#1） | 1時間（0なら無期限） | 合意 |\n", err: ""},
		"項目と値に文が続く":     {spec: header + "| 保持時間 | 1時間で、画面から変えられる | 合意 |\n", err: ""},
		"値が違う":          {spec: header + "| 保持時間 | 2時間 | 合意 |\n", err: `the spec says "2時間", but the implementation defaults to "1時間"`},
		"値の始まりだけが同じ":    {spec: header + "| 保持時間 | 1時間30分 | 合意 |\n", err: `the spec says "1時間30分"`},
		"行がない":          {spec: header + "| 保持時間の上限 | 1時間 | 合意 |\n", err: "found 0 rows, want 1"},
		"同じ項目が 2 行ある":   {spec: header + "| 保持時間 | 1時間 | 合意 |\n| 保持時間（#2） | 1時間 | 合意 |\n", err: "found 2 rows, want 1"},
		"ほかの付録の行は読まない":  {spec: header + "| 上限 | 1 | 合意 |\n\n## 付録 B. 部品\n\n| 保持時間 | 1時間 | 合意 |\n", err: "found 0 rows, want 1"},
		"一覧の見出しが見つからない": {spec: "## 付録 A. 既定値\n\n| 保持時間 | 1時間 | 合意 |\n", err: "no defaults found"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			err := check(tt.spec, want)
			if tt.err == "" {
				require.NoError(t, err)

				return
			}
			assert.ErrorContains(t, err, tt.err)
		})
	}
}
