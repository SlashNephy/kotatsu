package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"
)

// checkInputs は、queries の変数が使う入力の型 (入力オブジェクトと列挙) を、previous (クエリを作ったリリースのスキーマ) から
// current (今のスキーマ) へ変えたときに、前の画面が送る値を受け付けなくなる変更を並べて返す (#2871、設計書 11.4)。
// クエリの本文が同じでも、入力の型が変わると、更新の前から開いている画面の操作は、変数の値の検証で失敗するからである。
// 返すのは、次の変更である。
//   - 既定値のない必須のフィールドを足す
//   - 必須のフィールドの既定値を消す
//   - フィールドか列挙の値を消す
//   - フィールドの型を、前の値を受け付けない型に変える
func checkInputs(previous, current *ast.Schema, queries map[string]string) []string {
	users := inputUsers(previous, queries)
	failures := []string{}
	for _, name := range slices.Sorted(maps.Keys(users)) {
		for _, problem := range inputChanges(previous.Types[name], current.Types[name]) {
			failures = append(failures, fmt.Sprintf("%s %s: %s (used by %s)",
				strings.ToLower(string(previous.Types[name].Kind)), name, problem, strings.Join(users[name], ", ")))
		}
	}

	return failures
}

// inputUsers は、queries の変数から previous でたどれる入力オブジェクトと列挙の名前ごとに、それを使う操作の名前を返す。
// 読めないクエリは、本文の確認 (check) が失敗として返すので、ここでは飛ばす。
func inputUsers(previous *ast.Schema, queries map[string]string) map[string][]string {
	users := map[string][]string{}
	for _, body := range slices.Sorted(maps.Values(queries)) {
		doc, err := parser.ParseQuery(&ast.Source{Name: "", Input: body, BuiltIn: false})
		if err != nil {
			continue
		}
		for _, operation := range doc.Operations {
			seen := map[string]bool{}
			queue := []string{}
			for _, variable := range operation.VariableDefinitions {
				queue = append(queue, variable.Type.Name())
			}
			for len(queue) > 0 {
				name := queue[0]
				queue = queue[1:]
				definition := previous.Types[name]
				if seen[name] || definition == nil || (definition.Kind != ast.InputObject && definition.Kind != ast.Enum) {
					continue
				}
				seen[name] = true
				users[name] = append(users[name], operation.Name)
				for _, field := range definition.Fields {
					queue = append(queue, field.Type.Name())
				}
			}
		}
	}
	for name := range users {
		slices.Sort(users[name])
		users[name] = slices.Compact(users[name])
	}

	return users
}

// inputChanges は、入力オブジェクトか列挙の定義を before から after に変えたときに、before の値を受け付けなくなる変更を返す。
func inputChanges(before, after *ast.Definition) []string {
	if after == nil {
		return []string{"removed"}
	}
	if after.Kind != before.Kind {
		return []string{"changed to " + strings.ToLower(string(after.Kind))}
	}
	problems := []string{}
	if before.Kind == ast.Enum {
		for _, value := range before.EnumValues {
			if after.EnumValues.ForName(value.Name) == nil {
				problems = append(problems, fmt.Sprintf("value %s was removed", value.Name))
			}
		}

		return problems
	}
	for _, field := range before.Fields {
		changed := after.Fields.ForName(field.Name)
		switch {
		case changed == nil:
			problems = append(problems, fmt.Sprintf("field %s was removed", field.Name))
		case !accepts(changed.Type, field.Type):
			problems = append(problems, fmt.Sprintf("field %s changed from %s to %s", field.Name, field.Type, changed.Type))
		case field.DefaultValue != nil && changed.Type.NonNull && changed.DefaultValue == nil:
			// 前の画面は、既定値のある必須のフィールドを省いて送ることがある。
			problems = append(problems, fmt.Sprintf("default value of required field %s (%s) was removed", field.Name, changed.Type))
		}
	}
	for _, field := range after.Fields {
		if before.Fields.ForName(field.Name) == nil && field.Type.NonNull && field.DefaultValue == nil {
			problems = append(problems, fmt.Sprintf("required field %s (%s) was added without a default value", field.Name, field.Type))
		}
	}

	return problems
}

// accepts は、型 after の入力が、型 before で送った値をすべて受け付けるかどうかを返す。
// 必須でなくする変更と、1 つの値をリストにする変更 (GraphQL は 1 つの値をリストに読み替える) は受け付ける。
func accepts(after, before *ast.Type) bool {
	if after.NonNull && !before.NonNull {
		return false
	}
	switch {
	case before.Elem != nil && after.Elem != nil:
		return accepts(after.Elem, before.Elem)
	case before.Elem != nil:
		return false
	case after.Elem != nil:
		// null は外側のリストで受けたので、リストの要素になる値は null でない。
		element := *before
		element.NonNull = true

		return accepts(after.Elem, &element)
	default:
		return after.NamedType == before.NamedType
	}
}
