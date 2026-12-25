package episode

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

// Source は、エピソードを読む元の、放送か録画の項目。
type Source struct {
	// Name と Description は、正規化する前の番組名と概要。
	Name        string
	Description string
	// Extended は、詳細の本文をつないだもの。概要が空のときだけ、概要の代わりに読む。
	Extended string
	// SeriesEpisode は、シリーズの記述子の話数。局がエピソードの番号として送っている値なので、番組名の話数より先に使う。
	SeriesEpisode *int32
	// Anime は、しょぼいカレンダーの作品と話数 (設計書 3.8)。1 つのエピソードに結びついたときだけ渡す。
	Anime *Anime
}

// Anime は、しょぼいカレンダーの作品 (TID) と話数。
type Anime struct {
	TID   int32
	Count float64
}

// Episode は、番組名と概要から読んだエピソード。文字列は、半角に寄せ、小文字にし、空白を除いて揃えたもの。
type Episode struct {
	// Series は、作品名と編を揃えたもの (シリーズ名)。
	Series string
	// Work は、先頭の枠 (「アニメ・」など) を除いた作品名を揃えたもの。
	Work string
	// Arc は、編を揃えたもの。期を読んだときは、期も含む。
	Arc string
	// HasSeason は、編に期の表記 (第2期など) が入っているかどうか。
	HasSeason bool
	// Core は、シリーズ名を空白と括弧で区切った語のうち、一番長い語 (芯)。
	Core string
	// Number は話数。読めないか、番組名の話数が複数か小数なら 0。
	Number int
	// Numbering は、番組名に書いてある複数の話数 (1~3、1,2) か小数の話数 (12.5) を揃えたもの。話数が 1 つか、すべては読み取れなければ空。
	Numbering string
	// Subtitle はサブタイトル。UncertainSubtitle は、サブタイトルが後ろの枠名や出演者かもしれない (確かでない) かどうか。
	Subtitle          string
	UncertainSubtitle bool
	// Fingerprint は、揃えた概要。概要が短ければ空。
	Fingerprint string
	// Key は、飾りのマークを除いて揃えた番組名。エピソードの分からない放送を、同時刻の同じ番組名でまとめるのに使う。
	Key string
	// Special は、番組名か概要に、総集編や特別編のような、通常のエピソードでないマークがあるか、番組名の話数が複数か小数かどうか。
	Special bool
	// Anime は、しょぼいカレンダーの作品と話数。なければ nil。
	Anime *Anime
}

// Known は、エピソードが分かる (話数かサブタイトルか、複数の話数か小数の話数を読めたか、しょぼいカレンダーのエピソードに結びついた) かどうかを返す。
func (e *Episode) Known() bool {
	return e.knownByTitle() || e.Anime != nil
}

// knownByTitle は、番組名か概要から、話数かサブタイトルか、複数の話数か小数の話数を読めたかどうかを返す。
func (e *Episode) knownByTitle() bool {
	return e.Number > 0 || e.Numbering != "" || e.Subtitle != ""
}

var (
	// decorationPattern は、番組名の、括弧で囲んだ放送の種類のマーク。
	decorationPattern = regexp.MustCompile(`[\[【(](?:新|終|再|字|解|デ|二|多|SS|初|最終回|無料|無|生|映)[\]】)]`)
	// framePattern は、番組名の先頭の <…> (枠の名前)。
	framePattern = regexp.MustCompile(`^<([^<>]{1,` + strconv.Itoa(MaxFrameNameLength) + `})>`)
	// leadingQuotePattern は、番組名の先頭のかぎ括弧 (作品名)。
	leadingQuotePattern = regexp.MustCompile(`^(?:「([^「」]+)」|『([^『』]+)』)`)
	// trailingQuotePattern は、末尾のかぎ括弧 (サブタイトル)。
	trailingQuotePattern = regexp.MustCompile(`(?:「([^「」]*)」|『([^『』]*)』)$`)
	// wholeQuotePattern は、全体がかぎ括弧 1 つだけのもの。
	wholeQuotePattern = regexp.MustCompile(`^(?:「([^「」]*)」|『([^『』]*)』)$`)
	// trailingFramesPattern は、末尾の【…】の並び (枠の名前)。
	trailingFramesPattern = regexp.MustCompile(`(?:\s*【[^【】]*】)+$`)
	// seasonPattern は、期 (第2期、第二シーズンなど)。括弧で囲まれていてもよい。
	seasonPattern = regexp.MustCompile(`[(\[【]?第([0-9]+|[〇一二三四五六七八九十]+)(期|シーズン|クール|章|部)[)\]】]?`)
	// seasonFollowPattern は、期のすぐ後ろに来てよいもの (話数のマークか、第＋数字)。
	seasonFollowPattern = regexp.MustCompile(`^(?:#|第[0-9])`)
	// titleNumberPattern は、番組名の話数 (#N、第N話、第N回)。NFKC で ＃ は # になる。
	titleNumberPattern = regexp.MustCompile(`#([0-9]+)|第([0-9]+)[話回]`)
	// englishNumberPattern は、番組名の英語の話数の呼び方。
	englishNumberPattern = regexp.MustCompile(englishNumberWords + `([0-9]+)`)
	// quotePattern は、かぎ括弧と、その中の文字。
	quotePattern = regexp.MustCompile(`「[^「」]*」|『[^『』]*』`)
	// decimalPattern は、話数のすぐ後ろの小数点以下 (#12.5)。
	decimalPattern = regexp.MustCompile(`^\.[0-9]+`)
	// attachedNumberPattern は、話数のすぐ後ろに、空白を挟まず、区切りと別の話数が続くもの (#1・2、#1~3)。
	attachedNumberPattern = regexp.MustCompile(`^` + numberSeparator + `(?:#|第)?[0-9]`)
	// spacedNumberPattern は、話数の後ろに、区切りと別の話数が続くもので、間に空白があってもよい (#1 - 3)。
	// サブタイトルの先頭の数字 (#5 - 3人の旅) と取り違えないよう、数字の後ろが話数の終わりのときだけ当てる。
	spacedNumberPattern = regexp.MustCompile(`^\s*` + numberSeparator + `\s*[0-9]+(?:[話回\s「『【(\[]|$)`)
	// nextNumberPattern は、複数の話数を書いた番組名の、2 つ目からの話数。部分一致は順に、区切り、話数のマーク、数字。
	nextNumberPattern = regexp.MustCompile(`^(` + numberSeparator + `?)\s*((?:#|第|` + englishNumberWords + `)?)([0-9]+)[話回]?`)
	// dashedPattern は、全体を同じダッシュで囲んだもの (-3人の旅-)。サブタイトルの書き方なので、話数の範囲とみなさない。
	dashedPattern = regexp.MustCompile(`^(?:~.+~|-.+-|ー.+ー)$`)
	// trailingArcPattern は、番組名の末尾の「空白＋『編』で終わる語」。
	trailingArcPattern = regexp.MustCompile(`\s(\S+編)$`)
	// workFramePattern は、作品名の先頭の「アニメ」「ドラマ」の枠。地上波と BS で、先頭の枠名だけが違う局に合わせる。
	workFramePattern = regexp.MustCompile(`^(?:アニメ|ドラマ)[A-Za-z]?(?:・|\s)+`)
	// specialPattern は、通常のエピソードでないマーク。大文字と小文字は区別しない。SP は前後に英字がないときだけ見る。
	specialPattern = regexp.MustCompile(`(?i)総集編|特別[編篇版回]|番外|一挙|振り返り|スペシャル`)
	spPattern      = regexp.MustCompile(`(?i)sp`)
	// captionPattern は、字幕付きのマーク。
	captionPattern = regexp.MustCompile(`\[字\]|【字】|🈑`)
	// excludedArcPattern は、末尾の「…編」に含まれていれば、編として読まない語。
	excludedArcPattern = regexp.MustCompile(`総集|特別|番外|完結`)
)

const (
	// englishNumberWords は、英語の話数の呼び方で、数字の前に書くもの。
	englishNumberWords = `(?i:(?:chapter|episode|ep|request|file|case|act|lesson|mission|karte)\.?)`
	// numberSeparator は、番組名に複数の話数を書くときの区切り。
	numberSeparator = `(?:[~\-ー・,、&+/と]|から)`
	// uncertainMarks は、サブタイトルの先頭にあれば、そのサブタイトルを確かでないサブタイトルとする記号。後ろの枠名や出演者の可能性がある。
	uncertainMarks = "▼▽◆◇■□★☆"
	// coreSeparators は、芯を取り出すときに語を区切る括弧。
	coreSeparators = "「」『』【】[]()<>〈〉《》〔〕"
	// kanjiDigits は、漢数字の 0 から 9 を並べたもの。
	kanjiDigits = "〇一二三四五六七八九"
)

// Parse は、番組名、概要、記述子の話数から、エピソードを読む。
func Parse(src *Source) *Episode {
	name := normalizeName(src.Name)
	stripped := decorationPattern.ReplaceAllString(name, " ")
	t := parseTitle(strings.TrimSpace(stripped))

	description := normalizeText(src.Description)
	ep := &Episode{
		Series:            canon(t.work + t.arc),
		Work:              canon(t.work),
		Arc:               canon(t.arc),
		HasSeason:         t.hasSeason,
		Core:              core(t.work + " " + t.arc),
		Number:            t.number,
		Numbering:         t.numbers,
		Subtitle:          canon(t.subtitle),
		UncertainSubtitle: isUncertain(t.subtitle),
		Fingerprint:       fingerprint(description),
		Key:               canon(stripped),
		Special:           hasSpecialMark(name) || hasSpecialMark(description) || t.numbering != numberingSingle,
		Anime:             src.Anime,
	}
	if t.numbering == numberingSeveral {
		// 番組名が複数のエピソードを書いていれば、その 1 つだけに結びついていても、そのエピソードとみなさない。
		ep.Anime = nil
	}
	if t.numbering != numberingSingle {
		// 記述子の話数と概要の話数も、まとめたエピソードの 1 つか、小数を落とした値かもしれないので読まない。
		return ep
	}
	if src.SeriesEpisode != nil && *src.SeriesEpisode > 0 {
		ep.Number = int(*src.SeriesEpisode)
	}
	if ep.Subtitle != "" && !ep.UncertainSubtitle {
		return ep
	}

	summary := description
	if strings.TrimSpace(summary) == "" {
		summary = normalizeText(src.Extended)
	}
	applySummary(ep, readSummary(summary))

	return ep
}

// Captioned は、番組名が字幕付きのマークを含むかどうかを返す。
func Captioned(name string) bool {
	return captionPattern.MatchString(norm(name))
}

// norm は、NFKC で半角に寄せる。囲み文字は括弧の書き方にする。
func norm(s string) string {
	return domain.Normalize(s)
}

// normalizeName は、囲み漢字 (U+1F210〜U+1F23B) を空白にしてから、番組名を半角に寄せ、波ダッシュとダッシュの書き方を揃える (#2039)。
func normalizeName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r >= 0x1F210 && r <= 0x1F23B {
			return ' '
		}

		return r
	}, name)

	return normalizeText(name)
}

// normalizeText は、番組名や概要を半角に寄せ、波ダッシュとダッシュの書き方を揃える (#2039)。
// 局やエピソード、チューナーサーバーで書き方が違うと、同じ作品のエピソードが別のシリーズになり、概要の指紋やサブタイトルも一致しないからである。
//
// NFKC は全角チルダ (U+FF5E) を ~ に、全角ハイフンマイナス (U+FF0D) を - にするが、波ダッシュ (U+301C) とダッシュの類は残す。
// 波ダッシュは、EPGStation (StrUtil.toHalf) と同じく ~ にする。ダッシュの類は - にする。
// 長音符 (U+30FC) は、ダッシュの代わりにも書かれるが、ここでは揃えない。「シーズン」のような語を読む正規表現が当たらなくなるからである。
// 読み終えた後に、比較するための値を作る canon で揃える。
func normalizeText(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '〜':
			return '~'
		case '‐', '‑', '‒', '–', '—', '―', '−':
			return '-'
		default:
			return r
		}
	}, domain.Normalize(s))
}

// canon は、小文字にし、空白をすべて除き、長音符 (U+30FC) を - にする (#2039)。
// 長音符は、ダッシュの代わりにも書かれる (「作品名 ーサブタイトルー」と「作品名 -サブタイトル-」)。canon の値は比較するためだけに使うので、
// 「ストーリー」のような語の長音符も - にしてよい。
func canon(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		if r == 'ー' {
			return '-'
		}

		return r
	}, strings.ToLower(s))
}

// core は、空白と括弧で区切った語のうち、一番長い語を揃えて返す。
func core(s string) string {
	longest := ""
	for _, word := range strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune(coreSeparators, r)
	}) {
		word = canon(word)
		if utf8.RuneCountInString(word) > utf8.RuneCountInString(longest) {
			longest = word
		}
	}

	return longest
}

func isUncertain(subtitle string) bool {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(subtitle))

	return subtitle != "" && strings.ContainsRune(uncertainMarks, r)
}

// fingerprint は、揃えた概要が MinFingerprintLength 以上の長さならそれを、短ければ空を返す。
func fingerprint(description string) string {
	c := canon(description)
	if utf8.RuneCountInString(c) < MinFingerprintLength {
		return ""
	}

	return c
}

func hasSpecialMark(s string) bool {
	if specialPattern.MatchString(s) {
		return true
	}
	for _, loc := range spPattern.FindAllStringIndex(s, -1) {
		before, _ := utf8.DecodeLastRuneInString(s[:loc[0]])
		after, _ := utf8.DecodeRuneInString(s[loc[1]:])
		if !isLatin(before) && !isLatin(after) {
			return true
		}
	}

	return false
}

func isLatin(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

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

// title は、番組名を分けた部品。
type title struct {
	work      string
	arc       string
	hasSeason bool
	// numbering が numberingSingle でなければ、number は読まず、書いてある話数を numbers に読む。
	numbering numbering
	number    int
	// numbers は、複数の話数か小数の話数を揃えたもの。すべては読み取れなければ空で、subtitle も読まない。
	numbers  string
	subtitle string
}

// parseTitle は、飾りのマークを除いた番組名を、作品名、編、期、話数、サブタイトルに分ける。
func parseTitle(name string) *title {
	if m := framePattern.FindStringIndex(name); m != nil {
		name = strings.TrimSpace(name[m[1]:])
	}
	t := &title{work: "", arc: "", hasSeason: false, numbering: numberingSingle, number: 0, numbers: "", subtitle: ""}
	rest := name
	quoted := false
	if m := leadingQuotePattern.FindStringSubmatch(name); m != nil {
		t.work = m[1] + m[2]
		rest = name[len(m[0]):]
		quoted = true
	}

	// full は、before を先頭に持つ番組名の残り。期のすぐ後ろを見るのに使う。
	var before string
	full := rest
	if m, ok := findTitleNumber(rest); ok {
		before = rest[:m.start]
		t.numbering = m.numbering
		if m.numbering == numberingSingle {
			t.number = m.number
			t.subtitle = trailingSubtitle(rest[m.end:])
		} else {
			t.numbers, t.subtitle = parseNumbers(m.number, rest[m.end:])
		}
	} else {
		full = strings.TrimSpace(trailingFramesPattern.ReplaceAllString(rest, ""))
		before = full
		// 先頭のかぎ括弧は作品名なので、サブタイトルにしない。
		if m := trailingQuotePattern.FindStringSubmatchIndex(full); m != nil && (quoted || m[0] > 0) {
			t.subtitle = submatch(full, m, 1) + submatch(full, m, 2)
			before = full[:m[0]]
		}
	}

	before, season := extractSeason(before, full)
	t.hasSeason = season != ""
	before = strings.TrimSpace(before)
	if quoted {
		t.arc = strings.TrimSpace(before + " " + season)
	} else {
		before, arc := extractArc(before)
		t.work = before
		t.arc = strings.TrimSpace(arc + " " + season)
	}
	if loc := workFramePattern.FindStringIndex(t.work); loc != nil && strings.TrimSpace(t.work[loc[1]:]) != "" {
		t.work = t.work[loc[1]:]
	}
	t.work = strings.TrimSpace(t.work)

	return t
}

// numberMatch は、番組名で読んだ話数と、その位置。
type numberMatch struct {
	start, end int
	number     int
	numbering  numbering
}

// findTitleNumber は、番組名の話数を探す。「#N」「第N話」「第N回」を先に探し、無ければ英語の呼び方を読む。
func findTitleNumber(s string) (*numberMatch, bool) {
	for _, m := range titleNumberPattern.FindAllStringSubmatchIndex(s, -1) {
		digits := submatch(s, m, 1) + submatch(s, m, 2)
		if n, ok := parseDigits(digits); ok {
			return &numberMatch{start: m[0], end: m[1], number: n, numbering: numberingOf(titleNumberPattern, s, m[0], m[1])}, true
		}
	}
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
		if n, ok := parseDigits(s[m[2]:m[3]]); ok {
			return &numberMatch{start: m[0], end: m[1], number: n, numbering: numberingOf(englishNumberPattern, s, m[0], m[1])}, true
		}
	}

	return nil, false
}

// numberingOf は、番組名 s の [start, end) を pattern で話数と読んだとき、その後ろを見て、話数の書き方を返す。
// 複数の話数か小数かを決められない書き方は、1 つの話数とみなさない。取り違えて録り逃すより 1 本多く録るためである。
func numberingOf(pattern *regexp.Regexp, s string, start, end int) numbering {
	after := s[end:]
	if decimalPattern.MatchString(after) {
		return numberingDecimal
	}
	// かぎ括弧の中はサブタイトル、末尾の【…】は枠の名前なので、話数を探さない。
	after = strings.TrimRightFunc(quotePattern.ReplaceAllString(trailingFramesPattern.ReplaceAllString(after, ""), ""), unicode.IsSpace)
	// 同じ書き方で違う数字の話数があれば、複数の話数とする。「#13 第1話」のような、数え方の違う話数の併記は 1 つの話数とする。
	mark := numberMark(s[start:end])
	digits := digitSequence(s[start:end])
	for _, other := range pattern.FindAllString(after, -1) {
		if numberMark(other) == mark && digitSequence(other) != digits {
			return numberingSeveral
		}
	}
	switch {
	case spacedNumberPattern.MatchString(after):
		return numberingSeveral
	case dashedPattern.MatchString(strings.TrimSpace(after)):
		return numberingSingle
	case attachedNumberPattern.MatchString(after):
		return numberingSeveral
	default:
		return numberingSingle
	}
}

// parseNumbers は、最初の話数 first と、その後ろ after から、複数の話数か小数の話数を揃えたものと、サブタイトルを読む。
// 揃えたものは、1 話から 3 話までなら 1~3、1 話と 2 話なら 1,2、小数なら 12.5 とする。間のかぎ括弧はサブタイトルに入れる。
// 書いてある話数をすべて読み取れなければ、どちらも空にする。違う話数の放送を、同じエピソードとみなさないためである。
func parseNumbers(first int, after string) (string, string) {
	decimal := decimalPattern.FindString(after)
	parts := []string{strconv.Itoa(first) + decimal}
	rest := after[len(decimal):]
	quotes := []string{}
	for {
		next, _ := utf8.DecodeRuneInString(rest)
		rest = strings.TrimSpace(rest)
		if q := leadingQuotePattern.FindString(rest); q != "" {
			quotes = append(quotes, q)
			rest = strings.TrimSpace(rest[len(q):])
		}
		m := nextNumberPattern.FindStringSubmatch(rest)
		if m == nil || (m[1] == "" && m[2] == "") {
			// 数字のすぐ後ろに文字か小数点が続けば、「3人」や「2.5」のように、読んだ数字は話数でないかもしれない。
			if unicode.IsLetter(next) || next == '.' {
				return "", ""
			}

			break
		}
		n, ok := parseDigits(m[3])
		if !ok {
			return "", ""
		}
		parts = append(parts, canonicalSeparator(m[1])+strconv.Itoa(n))
		rest = rest[len(m[0]):]
	}
	// 話数が 1 つしか読めないか、離れたところにも話数があれば、読み残している。小数の話数は 1 つだけのときに読む。
	unquoted := quotePattern.ReplaceAllString(rest, "")
	if (len(parts) == 1) != (decimal != "") || titleNumberPattern.MatchString(unquoted) || englishNumberPattern.MatchString(unquoted) {
		return "", ""
	}

	return strings.Join(parts, ""), trailingSubtitle(strings.Join(quotes, "") + rest)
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

// numberMark は、話数の書き方 (「#1」の「#」、「第1話」の「第話」) を返す。
func numberMark(s string) string {
	return strings.ToLower(digitsPattern.ReplaceAllString(s, ""))
}

// submatch は、i 番目の部分一致を返す。一致しなければ空。
func submatch(s string, m []int, i int) string {
	if m[2*i] < 0 {
		return ""
	}

	return s[m[2*i]:m[2*i+1]]
}

// parseDigits は、MaxNumberDigits 桁までの数字を読む。0 は話数とみなさない。
func parseDigits(digits string) (int, bool) {
	if digits == "" || len(digits) > MaxNumberDigits {
		return 0, false
	}
	n, err := strconv.Atoi(digits)
	if err != nil || n <= 0 {
		return 0, false
	}

	return n, true
}

// trailingSubtitle は、話数の後ろからサブタイトルを読む。末尾の【…】の並び (枠の名前) は除き、全体がかぎ括弧 1 つなら括弧を外す。
func trailingSubtitle(after string) string {
	s := strings.TrimSpace(trailingFramesPattern.ReplaceAllString(after, ""))
	if m := wholeQuotePattern.FindStringSubmatch(s); m != nil {
		return m[1] + m[2]
	}

	return s
}

// extractSeason は、before から期を取り出し、期を除いた before と、「第N期」の形にした期を返す。
// 期のすぐ後ろ (rest の中で) が「#」か「第＋数字」か番組名の終わりのときだけ取り出す。
func extractSeason(before, rest string) (string, string) {
	for _, m := range seasonPattern.FindAllStringSubmatchIndex(before, -1) {
		following := strings.TrimSpace(rest[m[1]:])
		if following != "" && !seasonFollowPattern.MatchString(following) {
			continue
		}
		n, ok := parseSeasonNumber(before[m[2]:m[3]])
		if !ok {
			continue
		}

		return before[:m[0]] + " " + before[m[1]:], "第" + strconv.Itoa(n) + before[m[4]:m[5]]
	}

	return before, ""
}

func parseSeasonNumber(s string) (int, bool) {
	if s[0] >= '0' && s[0] <= '9' {
		return parseDigits(s)
	}
	if utf8.RuneCountInString(s) > MaxSeasonKanjiLength {
		return 0, false
	}

	return parseKanji(s)
}

// extractArc は、作品名の末尾の「空白＋『編』で終わる語」を編として取り出す。
func extractArc(before string) (string, string) {
	m := trailingArcPattern.FindStringSubmatchIndex(before)
	if m == nil {
		return before, ""
	}
	word := before[m[2]:m[3]]
	length := utf8.RuneCountInString(word)
	if length < MinArcWordLength || length > MaxArcWordLength {
		return before, ""
	}
	if excludedArcPattern.MatchString(word) {
		return before, ""
	}

	return strings.TrimSpace(before[:m[0]]), word
}

// kanjiDigit は、漢数字 1 文字の値を返す。
func kanjiDigit(r rune) int {
	for i, c := range []rune(kanjiDigits) {
		if c == r {
			return i
		}
	}

	return 0
}

// parseKanji は、漢数字を読む。十と百は位取りとして読み (十八は 18)、位取りのないものは 1 文字ずつ並べて読む (一〇は 10)。
func parseKanji(s string) (int, bool) {
	positional := strings.ContainsAny(s, "十百")
	total, current := 0, -1
	for _, r := range s {
		switch {
		case r == '百' || r == '十':
			unit := 10
			if r == '百' {
				unit = 100
			}
			total += max(current, 1) * unit
			current = -1
		case positional:
			current = kanjiDigit(r)
		default:
			total = total*10 + kanjiDigit(r)
		}
	}
	if current > 0 {
		total += current
	}

	return total, total > 0
}
