package match

import "regexp/syntax"

// PrefilterLiterals は、正規表現 pattern の前段の絞り込みに使う文字列と、大文字と小文字を区別せずに探すかどうかを返す。
// 絞り込まない正規表現なら、ok が false になる。
func PrefilterLiterals(pattern string) ([]string, bool, bool, error) {
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return nil, false, false, err
	}
	f := newPrefilter(re)
	if f == nil {
		return nil, false, false, nil
	}

	return f.literals, f.fold, true, nil
}

// PatternInstructions は、正規表現 pattern を展開した命令の数の見積もりと、コンパイルした実際の命令の数を返す。
func PatternInstructions(pattern string) (int, int, error) {
	re, err := syntax.Parse(pattern, syntax.Perl)
	if err != nil {
		return 0, 0, err
	}
	estimated := patternInstructions(re)
	compiled, err := syntax.Compile(re.Simplify())
	if err != nil {
		return 0, 0, err
	}

	return estimated, len(compiled.Inst), nil
}
