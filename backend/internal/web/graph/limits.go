package graph

import (
	"context"
	"math"

	"github.com/99designs/gqlgen/graphql"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/SlashNephy/kotatsu/internal/usecase/auth"
)

// complexityLimitExceeded は、複雑度が上限を超えたときのエラーコード。gqlgen の複雑度の確認が返すコードとそろえる。
const complexityLimitExceeded = "COMPLEXITY_LIMIT_EXCEEDED"

// queryLimits は、クエリの深さと、フラグメントを展開した後のフィールドの数が上限を超えたら、実行の前に拒否する (設計書 9.1)。
// 入れ子の深いクエリや、フラグメントを何度も展開させるクエリで、サーバーに大量の解決をさせないためである。
//
// gqlgen の複雑度の確認は、フラグメントを展開するたびに内容をたどり直すので、展開した後の大きさに比例する時間がかかる。
// 各フラグメントが次のフラグメントを 2 回ずつ展開すると、その大きさはフラグメントの数に対して指数的に増える (#2367)。
// そこで、gqlgen の確認より前に、フラグメントごとの結果を使い回して数え、文書の大きさに比例する時間で済ませる。
// 複雑度は、スキーマの公開 (__schema) の下を除き、フィールドごとに 1 以上と数えるので、フィールドの数が上限を超えるクエリは、複雑度も上限を超える。
// ここでは __schema の下のフィールドも数えるが、スキーマの公開のクエリは 200 ほどのフィールドで、上限に届かない。
type queryLimits struct {
	maxDepth      int
	maxComplexity int
}

var (
	_ graphql.HandlerExtension        = new(queryLimits)
	_ graphql.OperationContextMutator = new(queryLimits)
)

func (queryLimits) ExtensionName() string { return "QueryLimits" }

func (queryLimits) Validate(graphql.ExecutableSchema) error { return nil }

func (l queryLimits) MutateOperationContext(_ context.Context, rc *graphql.OperationContext) *gqlerror.Error {
	if rc.Operation == nil {
		return nil
	}
	size := measureOperation(rc.Operation, rc.Doc.Fragments)
	if size.depth > l.maxDepth {
		err := gqlerror.Errorf("query depth %d exceeds the limit of %d", size.depth, l.maxDepth)
		err.Extensions = map[string]any{extensionCode: CodeQueryTooDeep}

		return err
	}
	if size.fields > l.maxComplexity {
		err := gqlerror.Errorf("operation has %d fields after expanding fragments, which exceeds the complexity limit of %d", size.fields, l.maxComplexity)
		err.Extensions = map[string]any{extensionCode: complexityLimitExceeded}

		return err
	}

	return nil
}

// selectionSize は、選択をフラグメントを展開してたどったときの、入れ子の深さとフィールドの数。
type selectionSize struct {
	depth  int
	fields int
}

// measureOperation は、操作 op の選択の大きさを返す。
func measureOperation(op *ast.OperationDefinition, fragments ast.FragmentDefinitionList) selectionSize {
	byName := make(map[string]*ast.FragmentDefinition, len(fragments))
	for _, fragment := range fragments {
		byName[fragment.Name] = fragment
	}
	m := &selectionMeasurer{fragments: byName, measured: map[string]selectionSize{}, visiting: map[string]bool{}}

	return m.measure(op.SelectionSet)
}

// selectionMeasurer は、フラグメントごとの大きさを使い回して、選択の大きさを数える。
// 同じフラグメントを何度展開しても、内容をたどるのは 1 回だけにする。
type selectionMeasurer struct {
	// fragments は、名前ごとのフラグメント。展開するたびに一覧から探すと、フラグメントの数に比例する時間がかかる。
	fragments map[string]*ast.FragmentDefinition
	measured  map[string]selectionSize
	// visiting は、たどっている途中のフラグメント。循環は検証で拒むが、念のため、たどり直さずに 0 と数える。
	visiting map[string]bool
}

func (m *selectionMeasurer) measure(set ast.SelectionSet) selectionSize {
	var total selectionSize
	for _, selection := range set {
		var size selectionSize
		switch s := selection.(type) {
		case *ast.Field:
			size = m.measure(s.SelectionSet)
			size.depth++
			size.fields = saturatingAdd(size.fields, 1)
		case *ast.InlineFragment:
			size = m.measure(s.SelectionSet)
		case *ast.FragmentSpread:
			size = m.measureFragment(s.Name)
		}
		total.depth = max(total.depth, size.depth)
		total.fields = saturatingAdd(total.fields, size.fields)
	}

	return total
}

func (m *selectionMeasurer) measureFragment(name string) selectionSize {
	if size, ok := m.measured[name]; ok {
		return size
	}
	fragment := m.fragments[name]
	if fragment == nil || m.visiting[name] {
		return selectionSize{depth: 0, fields: 0}
	}
	m.visiting[name] = true
	size := m.measure(fragment.SelectionSet)
	delete(m.visiting, name)
	m.measured[name] = size

	return size
}

// saturatingAdd は、a + b を返す。int を超えるときは、あふれさせずに int の最大値を返す。
func saturatingAdd(a, b int) int {
	if a > math.MaxInt-b {
		return math.MaxInt
	}

	return a + b
}

// introspectionForViewer は、スキーマの公開 (introspection) を、ログイン済みのユーザーにだけ許す (設計書 9.1)。
type introspectionForViewer struct{}

var (
	_ graphql.HandlerExtension        = new(introspectionForViewer)
	_ graphql.OperationContextMutator = new(introspectionForViewer)
)

func (introspectionForViewer) ExtensionName() string { return "IntrospectionForViewer" }

func (introspectionForViewer) Validate(graphql.ExecutableSchema) error { return nil }

func (introspectionForViewer) MutateOperationContext(ctx context.Context, rc *graphql.OperationContext) *gqlerror.Error {
	rc.DisableIntrospection = auth.PrincipalFrom(ctx) == nil

	return nil
}
