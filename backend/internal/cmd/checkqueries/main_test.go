package main

import (
	"bytes"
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
			err := check(&out, schema, tt.queries)
			if len(tt.wantErr) == 0 {
				require.NoError(t, err)
				assert.Equal(t, "all 2 queries can be executed with the current schema\n", out.String())

				return
			}
			for _, want := range tt.wantErr {
				require.ErrorContains(t, err, want)
			}
			assert.Empty(t, out.String())
		})
	}
}
