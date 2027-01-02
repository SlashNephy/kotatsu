package match

import (
	"fmt"
	"regexp/syntax"
)

// 利用者が送った正規表現の大きさの上限 (設計書 3.5、付録 A)。正規表現を照合できる形にする時間とメモリは、展開した命令の数に比例する。
// 回数の多い繰り返しを並べると、短い文字列でも命令の数が数十万になるので、文字数の上限では防げない。
const (
	// maxPatternInstructions は、正規表現 1 つの命令の数の上限。
	maxPatternInstructions = 5000
	// maxTotalPatternInstructions は、1 つの条件の正規表現を合わせた命令の数の上限。
	// 命令の数は、語を「|」で並べただけの正規表現では、ほぼ文字数なので、キーワードの数と長さの上限まで書いても収まる。
	maxTotalPatternInstructions = 100_000
	// maxEstimate は、繰り返しの回数を掛ける前の、命令の数の見積もりの上限。どのような入れ子でも桁があふれないよう、上限を十分に超えたところで止める。
	maxEstimate = 1_000_000
)

// sizeBudget は、1 つの条件の正規表現の大きさを数える。nil なら数えず、どの大きさも通す。
type sizeBudget struct {
	used int
}

// spend は、正規表現 pattern の大きさを数え、上限を超えるならエラーを返す。超えた正規表現は、合計に含めない。
func (b *sizeBudget) spend(pattern string) error {
	if b == nil {
		return nil
	}
	parsed, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return fmt.Errorf("invalid regular expression: %w", err)
	}
	size := patternInstructions(parsed)
	if size > maxPatternInstructions {
		return fmt.Errorf("the regular expression is too large: about %d instructions, at most %d", size, maxPatternInstructions)
	}
	if b.used+size > maxTotalPatternInstructions {
		return fmt.Errorf("the regular expressions are too large in total: about %d instructions, at most %d", b.used+size, maxTotalPatternInstructions)
	}
	b.used += size

	return nil
}

// patternInstructions は、正規表現 re を展開した命令の数を、展開せずに見積もる。実際の数を下回らないようにする。
func patternInstructions(re *syntax.Regexp) int {
	size := 0
	for _, sub := range re.Sub {
		size += patternInstructions(sub)
	}
	switch re.Op {
	case syntax.OpLiteral:
		return len(re.Rune)
	case syntax.OpCapture:
		// 組の始まりと終わり。
		return size + 2
	case syntax.OpAlternate:
		return size + len(re.Sub)
	case syntax.OpPlus, syntax.OpQuest:
		return size + 1
	case syntax.OpStar:
		// 空にも一致する式を繰り返すときは、分岐が 2 つになる。
		return size + 2
	case syntax.OpRepeat:
		// 0 回の繰り返しは、空の正規表現になる。
		// syntax.Parse は、0 回の繰り返しの中を、入れ子の回数の積の上限 (1,000) に数えないので、中の大きさを掛けていくと桁があふれる。
		if re.Max == 0 {
			return 1
		}
		// 回数だけ並べ、省いてよい回には、省くかどうかの分岐が付く。上限がなければ、最後の 1 つを繰り返す。
		copies := (min(size, maxEstimate) + 1) * max(re.Min, re.Max, 1)
		if re.Max < 0 {
			return copies + 1
		}

		return copies
	case syntax.OpConcat:
		return size
	case syntax.OpNoMatch, syntax.OpEmptyMatch, syntax.OpCharClass, syntax.OpAnyCharNotNL, syntax.OpAnyChar,
		syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return 1
	}

	return max(size, 1)
}
