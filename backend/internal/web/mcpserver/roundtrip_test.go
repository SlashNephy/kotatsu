package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/SlashNephy/kotatsu/internal/web/graph"
	"github.com/SlashNephy/kotatsu/internal/web/mcpserver"
)

// TestReadToolsReturnWritableFields は、変更のツールに渡せる項目を、取得のツールがすべて返すことを確認する。
// 変更のツールは、ルールの全体や録画設定の全体を置き換える。取得のツールが返さない項目があると、呼び出す側はその項目に気づけず、
// 取得した内容を書き戻しただけで、設定が消える。
func TestReadToolsReturnWritableFields(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		tool string
		// input は、変更のツールに渡す入力の型。
		input string
		// renamed は、取得のツールが別の名前で返す入力の項目。
		renamed map[string]string
	}{
		{name: "rule", tool: toolGetRule, input: "RuleInput", renamed: map[string]string{"groupId": "group"}},
		{name: "reservation", tool: toolGetReservation, input: "ReservationUpdateInput", renamed: map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			schema := graph.Schema()
			doc, errs := gqlparser.LoadQueryWithRules(schema, mcpserver.ReadQueries()[tt.tool], nil)
			require.Empty(t, errs)
			node, ok := doc.Operations[0].SelectionSet[0].(*ast.Field)
			require.True(t, ok)
			fragment, ok := node.SelectionSet[0].(*ast.InlineFragment)
			require.True(t, ok)

			assert.Empty(t, missingFields(schema, tt.input, fragment.SelectionSet, tt.renamed, ""))
		})
	}
}

// missingFields は、入力の型 input の項目のうち、selections が返さないものの名前を返す。入力の型を持つ項目は、中の項目も確認する。
func missingFields(schema *ast.Schema, input string, selections ast.SelectionSet, renamed map[string]string, prefix string) []string {
	returned := map[string]ast.SelectionSet{}
	for _, selection := range selections {
		if field, ok := selection.(*ast.Field); ok {
			returned[field.Name] = field.SelectionSet
		}
	}
	missing := []string{}
	for _, field := range schema.Types[input].Fields {
		name := field.Name
		if other, ok := renamed[name]; ok {
			name = other
		}
		children, ok := returned[name]
		if !ok {
			missing = append(missing, prefix+field.Name)

			continue
		}
		if schema.Types[field.Type.Name()].Kind == ast.InputObject {
			missing = append(missing, missingFields(schema, field.Type.Name(), children, renamed, prefix+field.Name+".")...)
		}
	}

	return missing
}
