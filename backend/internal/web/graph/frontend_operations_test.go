package graph_test

import (
	"cmp"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/99designs/gqlgen/complexity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/validator"

	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

// relayOperationText は、Relay の生成物 (__generated__/*.graphql.ts) から、サーバーに送る操作の文を取り出す。
var relayOperationText = regexp.MustCompile(`"text": ("(?:[^"\\]|\\.)*")`)

// TestFrontendOperationsFitLimits は、画面が送る操作が、どれもクエリの深さと複雑度の上限に収まることを確認する (設計書 9.1)。
// 重いフィールドの複雑度を上げると、画面の操作が上限を超えて読めなくなるおそれがあるので、画面の生成物で確認する (#2368)。
// 変数は、複雑度が最も高くなるように、入力のフィールドをすべて埋める (録画の絞り込みのキーワードなど)。
// 一覧の件数 (first) は、画面の 1 ページの件数以上にする (#2825)。
func TestFrontendOperationsFitLimits(t *testing.T) {
	t.Parallel()

	es := graph.NewExecutableSchema()
	schema := es.Schema()
	root, err := os.OpenRoot(filepath.Join("..", "..", "..", "..", "frontend", "src"))
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = root.Close()
	})
	sources := root.FS()

	operations := 0
	err = fs.WalkDir(sources, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || path.Base(path.Dir(name)) != "__generated__" || !strings.HasSuffix(name, ".graphql.ts") {
			return nil
		}
		source, err := fs.ReadFile(sources, name)
		if err != nil {
			return err
		}
		match := relayOperationText.FindSubmatch(source)
		if match == nil {
			// フラグメントだけの生成物は、操作を持たない。
			return nil
		}
		var text string
		if err := json.Unmarshal(match[1], &text); err != nil {
			return err
		}
		operations++
		t.Run(path.Base(name), func(t *testing.T) {
			t.Parallel()

			doc, errs := gqlparser.LoadQueryWithRules(schema, text, nil)
			require.Empty(t, errs)
			for _, op := range doc.Operations {
				variables, err := validator.VariableValues(schema, op, worstCaseVariables(schema, op))
				require.NoError(t, err)
				depth, fields := graph.MeasureOperation(op, doc.Fragments)
				cost := complexity.Calculate(t.Context(), es, op, variables)
				t.Logf("%s: depth %d, fields %d, complexity %d", op.Name, depth, fields, cost)
				assert.LessOrEqual(t, depth, graph.DefaultMaxDepth)
				assert.LessOrEqual(t, fields, graph.DefaultMaxComplexity)
				assert.LessOrEqual(t, cost, graph.DefaultMaxComplexity)
			}
		})

		return nil
	})
	require.NoError(t, err)
	// 生成物を読めていなければ、何も確認せずに通ってしまう。
	assert.Positive(t, operations)
}

// maxFrontendPageSize は、画面が一覧の件数の変数 first に渡す最大の件数。
const maxFrontendPageSize = 100

// smallPageSizes は、maxFrontendPageSize より少ない件数しか渡さない操作と、その最大の件数。どれも、1 回で複数の一覧を読む。
// 画面の件数を増やすときは、ここも増やし、上限に収まることを確認する。
func smallPageSizes() map[string]int {
	return map[string]int{
		"DashboardQuery":              20,
		"findSiteSearchQuery":         10,
		"HeaderSearchQuery":           10,
		"SiteSearchLibraryFilesQuery": 10,
	}
}

// worstCaseVariables は、操作 op の変数に、複雑度が最も高くなる値を入れる。入力の型は、省けるフィールドも埋める。
func worstCaseVariables(schema *ast.Schema, op *ast.OperationDefinition) map[string]any {
	variables := make(map[string]any, len(op.VariableDefinitions))
	for _, def := range op.VariableDefinitions {
		variables[def.Variable] = worstCaseValue(schema, def.Type, 0)
		if def.Type.NamedType == "Int" {
			variables[def.Variable] = cmp.Or(smallPageSizes()[op.Name], maxFrontendPageSize)
		}
	}

	return variables
}

// worstCaseInputDepth は、入力の型を埋める入れ子の深さの上限。自分を含む入力の型で、際限なく埋めないためである。
const worstCaseInputDepth = 4

func worstCaseValue(schema *ast.Schema, typ *ast.Type, depth int) any {
	if typ.Elem != nil {
		return []any{worstCaseValue(schema, typ.Elem, depth)}
	}
	def := schema.Types[typ.NamedType]
	switch def.Kind {
	case ast.Enum:
		return def.EnumValues[0].Name
	case ast.InputObject:
		object := map[string]any{}
		for _, field := range def.Fields {
			if !field.Type.NonNull && depth >= worstCaseInputDepth {
				continue
			}
			object[field.Name] = worstCaseValue(schema, field.Type, depth+1)
		}

		return object
	case ast.Scalar, ast.Object, ast.Interface, ast.Union:
	}
	switch typ.NamedType {
	case "Int", "Int64":
		return 1
	case "Float":
		return 1.0
	case "Boolean":
		return true
	case "Time":
		return noon
	default:
		return "a"
	}
}
