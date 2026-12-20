package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
)

func TestCheck(t *testing.T) {
	t.Parallel()

	schema := gqlparser.MustLoadSchema(&ast.Source{Name: "schema", Input: "type Query { name: String! items(first: Int): [String!]! }", BuiltIn: false})
	const valid = "query NameQuery {\n  name\n}\n"
	tests := []struct {
		name    string
		queries map[string]string
		wantErr []string
	}{
		{name: "all executable", queries: map[string]string{"a": valid, "b": "query ItemsQuery(\n  $first: Int\n) {\n  items(first: $first)\n}\n"}, wantErr: []string{}},
		{name: "empty", queries: map[string]string{}, wantErr: []string{"no queries to check"}},
		{
			name:    "removed field and argument",
			queries: map[string]string{"a": valid, "b": "query OldQuery {\n  oldName\n}\n", "c": "query OldItemsQuery {\n  items(last: 1)\n}\n"},
			wantErr: []string{"2 of 3 queries", "query OldQuery\n", `Cannot query field "oldName"`, "query OldItemsQuery\n", `Unknown argument "last"`},
		},
		{name: "syntax error", queries: map[string]string{"a": "query BrokenQuery {"}, wantErr: []string{"1 of 1 queries", "query BrokenQuery\n"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var out bytes.Buffer
			err := check(&out, schema, schema, tt.queries)
			if len(tt.wantErr) == 0 {
				require.NoError(t, err)
				assert.Equal(t, "all 2 queries and their input types can be executed with the current schema\n", out.String())

				return
			}
			for _, want := range tt.wantErr {
				require.ErrorContains(t, err, want)
			}
			assert.Empty(t, out.String())
		})
	}
}

// TestCheckInputs は、前のリリースのクエリの変数が使う入力の型に、前の値を受け付けなくなる変更があれば失敗にすることを確認する (#2871)。
// v2026.11.3 から v2026.11.4 では必須のフィールドを足し、v2026.11.5 から v2026.11.6 ではフィールドを消して、前の画面の操作が失敗した。
func TestCheckInputs(t *testing.T) {
	t.Parallel()

	const previous = `type Query { name: String! }
type Mutation { save(input: SettingsInput!): Boolean! }
input SettingsInput { muted: [String!]! nested: NestedInput kind: Kind limit: Int filter: Filter required: Int! = 1 }
input Filter { and: [Filter!] value: Int }
input NestedInput { grace: Int }
enum Kind { A B }
input UnusedInput { value: Int }`
	const query = "mutation SaveMutation(\n  $input: SettingsInput!\n) {\n  save(input: $input)\n}\n"
	tests := []struct {
		name    string
		current string
		wantErr []string
	}{
		{name: "unchanged", current: previous},
		{
			name:    "optional field and enum value added",
			current: strings.Replace(strings.Replace(previous, "required: Int! = 1 }", "required: Int! = 1 extra: Boolean defaulted: Int! = 1 }", 1), "enum Kind { A B }", "enum Kind { A B C }", 1),
		},
		{
			name:    "field made optional or wrapped in a list",
			current: strings.Replace(strings.Replace(previous, "muted: [String!]!", "muted: [String!]", 1), "limit: Int filter", "limit: [Int] filter", 1),
		},
		{
			name:    "required field added",
			current: strings.Replace(previous, "required: Int! = 1 }", "required: Int! = 1 mixOther: Boolean! }", 1),
			wantErr: []string{"input_object SettingsInput: required field mixOther (Boolean!) was added without a default value (used by SaveMutation)"},
		},
		{
			name:    "field of a nested input removed",
			current: strings.Replace(previous, "input NestedInput { grace: Int }", "input NestedInput { other: Int }", 1),
			wantErr: []string{"input_object NestedInput: field grace was removed"},
		},
		{
			name:    "enum value removed",
			current: strings.Replace(previous, "enum Kind { A B }", "enum Kind { A }", 1),
			wantErr: []string{"enum Kind: value B was removed"},
		},
		{
			name:    "field made required or changed",
			current: strings.Replace(previous, "kind: Kind limit: Int filter", "kind: Kind! limit: String filter", 1),
			wantErr: []string{"field kind changed from Kind to Kind!", "field limit changed from Int to String"},
		},
		{
			name:    "list made a single value",
			current: strings.Replace(previous, "muted: [String!]!", "muted: String!", 1),
			wantErr: []string{"field muted changed from [String!]! to String!"},
		},
		{
			name:    "default value of a required field removed",
			current: strings.Replace(previous, "required: Int! = 1", "required: Int!", 1),
			wantErr: []string{"default value of required field required (Int!) was removed"},
		},
		{
			name:    "nullable field widened to a list",
			current: strings.Replace(previous, "limit: Int filter", "limit: [Int!] filter", 1),
		},
		{
			name:    "nullable field widened to a required list",
			current: strings.Replace(previous, "limit: Int filter", "limit: [Int]! filter", 1),
			wantErr: []string{"field limit changed from Int to [Int]!"},
		},
		{
			name:    "field of a recursive input removed",
			current: strings.Replace(previous, "input Filter { and: [Filter!] value: Int }", "input Filter { and: [Filter!] }", 1),
			wantErr: []string{"input_object Filter: field value was removed"},
		},
		{
			name:    "enum removed",
			current: strings.Replace(strings.Replace(previous, "enum Kind { A B }", "", 1), "kind: Kind", "kind: String", 1),
			wantErr: []string{"enum Kind: removed", "field kind changed from Kind to String"},
		},
		{
			name:    "input type not used by the queries changed",
			current: strings.Replace(previous, "input UnusedInput { value: Int }", "input UnusedInput { value: Int! }", 1),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			load := func(input string) *ast.Schema {
				return gqlparser.MustLoadSchema(&ast.Source{Name: "schema", Input: input, BuiltIn: false})
			}
			var out bytes.Buffer
			err := check(&out, load(previous), load(tt.current), map[string]string{"a": query})
			if len(tt.wantErr) == 0 {
				require.NoError(t, err)

				return
			}
			for _, want := range tt.wantErr {
				require.ErrorContains(t, err, want)
			}
			assert.Empty(t, out.String())
		})
	}
}
