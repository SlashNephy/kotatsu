package episode

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// englishNumberWords は、英語の話数の呼び方で、数字の前に書くもの。
	englishNumberWords = `chapter|episode|ep|request|file|case|act|lesson|mission|karte`
	// minYear と maxYear は、マークのない数字を西暦とみなす範囲。
	minYear = 1900
	maxYear = 2099
	// minLongRunNumber は、西暦に当たる話数もあるとみなす、最初の話数の下限。
	minLongRunNumber = 1000
)

var (
	// titleNumberPattern は、番組名の話数 (#N、第N話、第N回)。小数も読む。NFKC で ＃ は # になる。
	titleNumberPattern = regexp.MustCompile(`#([0-9]+)(?:(\.[0-9]+)[話回]?)?|第([0-9]+)(\.[0-9]+)?([話回])`)
	// englishNumberPattern は、番組名の英語の話数の呼び方。
	englishNumberPattern = regexp.MustCompile(`(?i)(` + englishNumberWords + `)\.?([0-9]+)(?:(\.[0-9]+)[話回]?)?`)
	// kanjiNumberPattern は、かぎ括弧と、漢数字で書いた話数 (第七話)。かぎ括弧に一致したときは、話数のグループが空になる。
	kanjiNumberPattern = regexp.MustCompile(`「[^「」]*」|『[^『』]*』|第([〇一二三四五六七八九十百]+)話`)
	// quotePattern は、かぎ括弧と、その中の文字。
	quotePattern = regexp.MustCompile(`「[^「」]*」|『[^『』]*』`)
	// separatorPattern は、番組名に複数の話数を書くときの区切り。
	separatorPattern = regexp.MustCompile(`^(?:[~\-ー・,、&+/と]|から)`)
	// plainNumberPattern は、複数の話数の 2 つ目からに書く、マークのない話数 (#1~3 の 3)。
	plainNumberPattern = regexp.MustCompile(`^([0-9]+)(\.[0-9]+)?([話回]?)`)
	// counterPattern は、数字の後ろにあれば、話数でない数字とみなす語 (3人、2時間、10年)。
	counterPattern = regexp.MustCompile(`^(?:人(?:[^気]|$)|[年時つ度歳才匹億万円階位倍号]|次元)`)
	// roundPattern は、「第N回」の後ろにあれば、放送の回でない数字とみなす語 (第1回戦、第10回大会)。
	roundPattern = regexp.MustCompile(`^(?:戦|大会|記念|公演|定期|目)`)
	// numberEndPattern は、空白を挟んで書いた話数の後ろに来るもの。ほかの文字が続けば、サブタイトルの先頭の数字とみなす (#5 - 3びきの猫)。
	numberEndPattern = regexp.MustCompile(`^(?:[\s「『【(\[~\-ー・]|一挙|連続|まで|$)`)
)

// numbering は、番組名の話数の書き方。
type numbering int

const (
	// numberingSingle は、話数が 1 つか、話数がない番組名。
	numberingSingle numbering = iota
	// numberingSeveral は、複数の話数を書いた番組名 (#1・#2、#1~#3)。
	numberingSeveral
	// numberingDecimal は、小数の話数を書いた番組名 (#12.5)。
	numberingDecimal
)

// numberValue は、番組名に書いてある話数。decimal は小数点以下 (.5) で、整数なら空。
type numberValue struct {
	number  int
	decimal string
}

func (v numberValue) String() string {
	return strconv.Itoa(v.number) + v.decimal
}

func (v numberValue) less(other numberValue) bool {
	return cmp.Or(cmp.Compare(v.number, other.number), strings.Compare(v.decimal, other.decimal)) < 0
}

// markedNumber は、番組名の、マークを付けて書いた話数 (#1、第1話、EP1) と、その位置。
type markedNumber struct {
	start, end int
	// kind は、マークの種類 (#、第話、第回、ep など)。種類が違えば、数え方の違う話数の併記とみなす。
	kind  string
	value numberValue
}

// FoldKanjiNumber は、正規化した番組名の、漢数字で書いた話数 (第七話) を数字 (第7話) にする。
// 「第二十回…まつり」のような催しの名前と紛らわしいので、「第N回」は変えない。かぎ括弧の中はサブタイトルか作品名なので、そのまま残す。
func FoldKanjiNumber(normalized string) string {
	return kanjiNumberPattern.ReplaceAllStringFunc(normalized, func(match string) string {
		if n, ok := parseEpisodeNumber(kanjiNumberPattern.FindStringSubmatch(match)[1]); ok {
			return "第" + strconv.Itoa(n) + "話"
		}

		return match
	})
}

// findTitleNumber は、番組名の話数を探す。「#N」「第N話」「第N回」を先に探し、無ければ英語の呼び方を読む。
func findTitleNumber(s string) (*markedNumber, bool) {
	numbers := append(titleNumbers(s), englishNumbers(s)...)
	if len(numbers) == 0 {
		return nil, false
	}

	return numbers[0], true
}

// titleNumbers は、s の「#N」「第N話」「第N回」を返す。
func titleNumbers(s string) []*markedNumber {
	numbers := []*markedNumber{}
	for _, m := range titleNumberPattern.FindAllStringSubmatchIndex(s, -1) {
		kind := "#"
		if m[2] < 0 {
			kind = "第" + submatch(s, m, 5)
		}
		if n, ok := parseDigits(submatch(s, m, 1) + submatch(s, m, 3)); ok {
			value := numberValue{number: n, decimal: submatch(s, m, 2) + submatch(s, m, 4)}
			numbers = append(numbers, &markedNumber{start: m[0], end: m[1], kind: kind, value: value})
		}
	}

	return numbers
}

// englishNumbers は、s の英語の話数の呼び方を返す。
func englishNumbers(s string) []*markedNumber {
	numbers := []*markedNumber{}
	for _, m := range englishNumberPattern.FindAllStringSubmatchIndex(s, -1) {
		before, _ := utf8.DecodeLastRuneInString(s[:m[0]])
		after, _ := utf8.DecodeRuneInString(s[m[1]:])
		// 直前が英字、数字、括弧なら語の一部、直後が「年」なら年なので読まない。
		if m[0] > 0 && (isLatin(before) || unicode.IsDigit(before) || strings.ContainsRune("【[(", before)) {
			continue
		}
		if after == '年' {
			continue
		}
		if n, ok := parseDigits(submatch(s, m, 2)); ok {
			value := numberValue{number: n, decimal: submatch(s, m, 3)}
			numbers = append(numbers, &markedNumber{start: m[0], end: m[1], kind: strings.ToLower(submatch(s, m, 1)), value: value})
		}
	}

	return numbers
}

// readNumbering は、最初の話数 first の後ろ after を見て、話数の書き方と、書いてある話数を揃えたものと、サブタイトルを返す。
// 揃えたものは、1 話から 3 話までなら 1~3、1 話と 2 話なら 1,2、小数なら 12.5 とする。間のかぎ括弧はサブタイトルに入れる。
// 書いてある話数をすべて読み取れなければ、揃えたものとサブタイトルを空にする。違う話数の放送を、同じエピソードとみなさないためである。
// 話数が 1 つなら、揃えたものは空にする。
func readNumbering(first *markedNumber, after string) (numbering, string, string) {
	// 末尾の【…】は枠の名前なので、話数を探さない。
	rest := strings.TrimRightFunc(trailingFramesPattern.ReplaceAllString(after, ""), unicode.IsSpace)
	last := first.value
	numbers := []string{last.String()}
	quotes := []string{}
	for {
		next, ok := readNextNumber(first, last, rest)
		if !ok {
			break
		}
		numbers = append(numbers, next.separator+next.value.String())
		quotes = append(quotes, next.quote)
		last, rest = next.value, next.rest
	}
	missed := hasMissedNumber(first, last, rest)
	if len(numbers) == 1 && !missed && last.decimal == "" {
		return numberingSingle, "", trailingSubtitle(after)
	}
	result := numberingSeveral
	if len(numbers) == 1 && !missed {
		result = numberingDecimal
	}
	// 数字のすぐ後ろに文字か小数点が続けば、「3話分」や「2.5.1」のように、読んだ数字は話数でないかもしれない。「ー」はダッシュとして書いたものとみなす。
	if next, _ := utf8.DecodeRuneInString(rest); missed || (unicode.IsLetter(next) && next != 'ー') || next == '.' {
		return result, "", ""
	}

	return result, strings.Join(numbers, ""), trailingSubtitle(strings.Join(quotes, "") + rest)
}

// nextNumber は、複数の話数の並びの、次の話数。
type nextNumber struct {
	// quote は、前の話数に付いたかぎ括弧。separator は、揃えた区切り。rest は、この話数の後ろ。
	quote     string
	separator string
	value     numberValue
	rest      string
}

// readNextNumber は、話数 last のすぐ後ろ s から、並びの次の話数を読む。first は、番組名の最初の話数。
func readNextNumber(first *markedNumber, last numberValue, s string) (*nextNumber, bool) {
	afterQuote := s
	quote := leadingQuotePattern.FindString(strings.TrimSpace(s))
	if quote != "" {
		afterQuote = strings.TrimLeftFunc(s, unicode.IsSpace)[len(quote):]
	}
	body := strings.TrimSpace(afterQuote)
	separator := separatorPattern.FindString(body)
	number := strings.TrimSpace(body[len(separator):])
	spaced := !strings.HasPrefix(afterQuote, separator)
	next := &nextNumber{quote: quote, separator: canonicalSeparator(separator), value: last, rest: ""}

	for _, m := range append(titleNumbers(number), englishNumbers(number)...) {
		if m.start == 0 && continuesNumbering(first, m, number) && (last.less(m.value) || isEarlierNumber(last, m.value, separator, spaced, number[m.end:])) {
			next.value, next.rest = m.value, number[m.end:]

			return next, true
		}
	}
	// マークのない数字は、区切りがあるときだけ、話数とみなす。
	if separator == "" || startsWithDashed(afterQuote) {
		return nil, false
	}
	value, rest, unit, ok := readPlainNumber(first, last, number)
	if !ok {
		return nil, false
	}
	next.value, next.rest = value, rest
	switch {
	case unit != "":
		return next, true
	case quote != "":
		// かぎ括弧の後ろの数字は、次の話数のかぎ括弧が続くときだけ、話数とみなす (#1「霧笛」・2「潮騒」)。
		return next, leadingQuotePattern.MatchString(rest)
	case !strings.HasPrefix(s, separator+number):
		return next, numberEndPattern.MatchString(rest)
	default:
		return next, true
	}
}

// isEarlierNumber は、話数 last の後ろの、last より小さい話数 value が、並びの次の話数かどうかを返す (#12・#1)。separator は 2 つの間の区切り、spaced は区切りの前に空白があるかどうか、rest は value の後ろ。
// 区切りがないか、空白を挟んだダッシュの後ろの話数に文字が続けば、前のエピソードの話をするサブタイトル (#3 - #1の謎) とみなす。
func isEarlierNumber(last, value numberValue, separator string, spaced bool, rest string) bool {
	if separator == "" || value == last {
		return false
	}

	canonical := canonicalSeparator(separator)
	dash := canonical == "~" || canonical == "-"

	return !spaced || !dash || numberEndPattern.MatchString(rest)
}

// startsWithDashed は、話数の後ろ s が、同じダッシュで囲んだサブタイトル (-3人の旅-) で始まるかどうかを返す。始まれば、話数の範囲とみなさない。
// 囲みの後ろに何もなければ、サブタイトルとみなす。ただし、話数に付いたダッシュと、空白を挟んだ末尾のダッシュは、組とみなさない (#1-2 -)。
// 後ろに文字が続くときは、範囲の区切りと、後ろのサブタイトルを囲むダッシュを、1 組の囲みと取り違えないよう (#1-2 - 前後編 -)、
// 話数との間に空白があり、囲みの内側に空白がなく、残りのダッシュも組になるときだけに限る。
func startsWithDashed(s string) bool {
	body := strings.TrimSpace(s)
	spaced := !strings.HasPrefix(s, body)
	for _, dash := range []string{"~", "-", "ー"} {
		after, ok := strings.CutPrefix(body, dash)
		if !ok {
			continue
		}
		inner, rest, ok := strings.Cut(after, dash)
		if !ok || inner == "" {
			return false
		}
		if rest == "" {
			return spaced || inner == strings.TrimRightFunc(inner, unicode.IsSpace)
		}
		note := strings.TrimLeftFunc(rest, unicode.IsSpace)
		first, _ := utf8.DecodeRuneInString(note)

		return spaced && note != rest && !unicode.IsDigit(first) && inner == strings.TrimSpace(inner) && strings.Count(rest, dash)%2 == 0
	}

	return false
}

// readPlainNumber は、s の先頭の、マークのない話数と、その後ろと、付いている単位 (話、回) を返す。
// 話数が増えないか、数えるものや西暦の数字なら、話数とみなさない。
func readPlainNumber(first *markedNumber, last numberValue, s string) (numberValue, string, string, bool) {
	m := plainNumberPattern.FindStringSubmatch(s)
	if m == nil {
		return last, "", "", false
	}
	n, ok := parseDigits(m[1])
	value, rest, unit := numberValue{number: n, decimal: m[2]}, s[len(m[0]):], m[3]
	year := first.value.number < minLongRunNumber && n >= minYear && n <= maxYear
	counter := counterPattern.MatchString(rest) || (unit == "回" && roundPattern.MatchString(rest))

	return value, rest, unit, ok && last.less(value) && !year && !counter
}

// continuesNumbering は、text の中の話数 m が、最初の話数 first と同じ数え方の話数かどうかを返す。
func continuesNumbering(first, m *markedNumber, text string) bool {
	return m.kind == first.kind && (m.kind != "第回" || !roundPattern.MatchString(text[m.end:]))
}

// hasMissedNumber は、話数の並びの後ろ rest の離れたところに、続きの話数があるかどうかを返す (#1 霧笛 #2 潮騒)。
// 読んだ話数より小さい数字は前のエピソードの話、括弧のすぐ後ろの数字は通しの話数 (#1(#14)) とみなす。
func hasMissedNumber(first *markedNumber, last numberValue, rest string) bool {
	text := quotePattern.ReplaceAllString(rest, " ")
	for _, m := range append(titleNumbers(text), englishNumbers(text)...) {
		if continuesNumbering(first, m, text) && last.less(m.value) && !strings.HasSuffix(text[:m.start], "(") {
			return true
		}
	}

	return false
}

// canonicalSeparator は、複数の話数の区切りの書き方を揃える。
// 「-」と「/」は、範囲や並びのほかに、1 話の 2 本目や 2 分割の 1 本目も表すので、ほかの区切りに揃えない。
func canonicalSeparator(separator string) string {
	switch separator {
	case "~", "から":
		return "~"
	case "-", "ー":
		return "-"
	case "/":
		return "/"
	default:
		return ","
	}
}
