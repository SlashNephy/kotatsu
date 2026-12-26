package episode

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// digitsPattern は、数字の並び。
var digitsPattern = regexp.MustCompile(`[0-9]+`)

// serialNumberPattern は、帯ドラマの番組名の、括弧で囲んだ回数。
var serialNumberPattern = regexp.MustCompile(`\(([0-9]+)\)`)

// digitSequence は、文字列の中の数字の並びを返す。
func digitSequence(s string) string {
	return strings.Join(digitsPattern.FindAllString(s, -1), ",")
}

// SameSeries は、2 つのエピソードのシリーズが同じかどうかを返す。
// 期を持つ側と、編を書かない側は同じとみない。期を書かない番組名は 1 期のエピソードかもしれないので、2 期を録り逃すより 1 本多く録る。
func SameSeries(a, b *Episode) bool {
	if a.Series == b.Series {
		return true
	}

	return a.Work != "" && a.Work == b.Work && ((a.Arc == "" && !b.HasSeason) || (b.Arc == "" && !a.HasSeason))
}

// subtitlesConflict は、確かなサブタイトルどうしが食い違っているかどうかを返す。
func subtitlesConflict(a, b *Episode) bool {
	return a.Subtitle != "" && b.Subtitle != "" && !a.UncertainSubtitle && !b.UncertainSubtitle && a.Subtitle != b.Subtitle
}

// summaryMatches は、2 つのエピソードの概要が一致するかどうかを返す。
func summaryMatches(a, b *Episode) bool {
	switch {
	case a.Number == 0 || a.Number != b.Number:
		return false
	case a.Fingerprint == "" || a.Fingerprint != b.Fingerprint:
		return false
	case subtitlesConflict(a, b):
		return false
	case a.Series != b.Series && digitSequence(a.Series) != digitSequence(b.Series):
		// 期の数字が違う別シリーズが、同じ番組紹介を持つことがある。
		return false
	}

	return SameSeries(a, b) || (a.Series != "" && b.Series != "" && (strings.Contains(a.Series, b.Series) || strings.Contains(b.Series, a.Series)))
}

// sameAnime は、両方にしょぼいカレンダーの作品と話数があれば、それで同じエピソードかを決める。2 つ目の値は、決まったかどうか。
// 複数の話数を書いた番組名どうしは、作品か話数が違えば違うエピソードとし、同じなら決めない。番組名が同じ別の期の放送を、取り違えないためである。
func sameAnime(a, b *Episode) (bool, bool) {
	if differentAnime(a, b) {
		return false, true
	}
	if a.Anime == nil || b.Anime == nil {
		return false, false
	}

	return *a.Anime == *b.Anime, true
}

// irregularAnime は、複数の話数か小数の話数を書いた番組名の放送が結びついた、しょぼいカレンダーの作品と話数を返す。なければ nil。
func (e *Episode) irregularAnime() *Anime {
	switch {
	case e.Several:
		return e.SeveralAnime
	case e.Decimal:
		return e.Anime
	default:
		return nil
	}
}

// differentAnime は、複数の話数か小数の話数を書いた番組名どうしで、しょぼいカレンダーの作品か話数が違うかどうかを返す。
func differentAnime(a, b *Episode) bool {
	x, y := a.irregularAnime(), b.irregularAnime()

	return x != nil && y != nil && *x != *y
}

// Same は、2 つのエピソードが同じかどうかを返す。
func Same(a, b *Episode) bool {
	if same, decided := sameAnime(a, b); decided {
		return same
	}
	// 片方だけがしょぼいカレンダーのエピソードに結びついたときは、番組名でエピソードが分かる側どうしだけを比較する。
	// 話数もサブタイトルも読めない側を番組名の規則で比較すると、シリーズが同じだけで、どのエピソードとも同じになる。
	if !a.knownByTitle() || !b.knownByTitle() {
		return false
	}
	switch {
	case a.Number != b.Number || a.Numbering != b.Numbering:
		return false
	case a.Arc != "" && b.Arc != "" && a.Arc != b.Arc:
		return false
	case a.Numbering != "":
		// 話数の後ろには「一挙放送」のような、エピソードを見分けない語も来るので、一致してもシリーズ名の違いを緩めない。
		return SameSeries(a, b) && !subtitlesConflict(a, b)
	case summaryMatches(a, b):
		return true
	case a.Subtitle == "" || b.Subtitle == "":
		return SameSeries(a, b)
	case a.Subtitle != b.Subtitle:
		return (a.UncertainSubtitle || b.UncertainSubtitle) && SameSeries(a, b)
	case SameSeries(a, b):
		return true
	}

	// サブタイトルが一致してシリーズ名が違うときは、片方の芯がもう片方のシリーズ名に含まれ、シリーズ名の中の数字の並びが同じなら、
	// 同じエピソードとする。数字が違えば、週のサブタイトルが同じ帯ドラマの別の回 (「作品(51)第11週」と「作品(52)第11週」) かもしれない。
	return (coreContained(a, b) || coreContained(b, a)) && digitSequence(a.Series) == digitSequence(b.Series)
}

// numbered は、話数か話数の並びか、シリーズ名の中の括弧で囲んだ回数「作品(51)第11週」が読めたかどうかを返す。
// 括弧の中の西暦は、年ごとの番組名「作品(2026)」で、エピソードを見分けないので、回数とみなさない。
func (e *Episode) numbered() bool {
	if e.Number > 0 || e.Numbering != "" {
		return true
	}
	for _, m := range serialNumberPattern.FindAllStringSubmatch(e.Series, -1) {
		if n, ok := parseDigits(m[1]); ok && (n < minYear || n > maxYear) {
			return true
		}
	}

	return false
}

// needsOverlap は、Same が同じとした 2 つのエピソードを、放送の時間が重なるときだけ同じエピソードとみなすかどうかを返す。
// 話数も回数もなく、サブタイトルだけが一致する番組は、毎日同じサブタイトルで流れる別のエピソードかもしれないので、同時に流れるものだけをまとめる。
func needsOverlap(a, b *Episode) bool {
	_, decided := sameAnime(a, b)

	return !decided && !a.numbered() && !b.numbered()
}

func coreContained(a, b *Episode) bool {
	return utf8.RuneCountInString(a.Core) >= MinCoreLength && strings.Contains(b.Series, a.Core)
}

// certainlySame は、2 つのエピソードが確かに同じかどうかを返す。まとめ方の最初に、推移的につなぐのに使う。
func certainlySame(a, b *Episode) bool {
	if same, decided := sameAnime(a, b); decided {
		return same
	}
	// 片方だけがしょぼいカレンダーのエピソードに結びついたときは、番組名でエピソードが分かる側どうしだけを比較する。
	// 話数もサブタイトルも読めない側を番組名の規則で比較すると、シリーズが同じだけで、どのエピソードとも同じになる。
	if !a.knownByTitle() || !b.knownByTitle() {
		return false
	}
	// 話数がなければ、時間の重なる組だけが同じエピソードなので、推移的につながない。間の放送を介して、重ならない放送をまとめないためである。
	if a.Number != b.Number || a.Numbering != b.Numbering || needsOverlap(a, b) {
		return false
	}
	switch {
	case summaryMatches(a, b):
		return true
	case a.Subtitle != "" && a.Subtitle == b.Subtitle:
		// 話数の並びの後ろには「一挙放送」のような、エピソードを見分けない語も来る。編を書かない放送を介して別の編をつながないよう、
		// シリーズ名も一致するときだけにする。
		return Same(a, b) && (a.Numbering == "" || a.Series == b.Series)
	case a.Subtitle == "":
		return (b.Subtitle == "" || b.UncertainSubtitle) && a.Series == b.Series
	case b.Subtitle == "":
		return a.UncertainSubtitle && a.Series == b.Series
	}

	return false
}

// weeklyKey は、概要の指紋の数字の並びを同じ記号に置き換えたもの。話数の数字だけを差し替える紹介文をまとめる。
func weeklyKey(fingerprint string) string {
	return digitsPattern.ReplaceAllString(fingerprint, "#")
}

// numberKey は、話数の種類を数えるための、話数か話数の並びを返す。書いてある話数をすべては読み取れなければ、番組名で代える。話数がなければ空。
func (e *Episode) numberKey() string {
	switch {
	case e.Number > 0:
		return strconv.Itoa(e.Number)
	case e.Numbering != "":
		return e.Numbering
	case e.Several || e.Decimal:
		return e.Key
	default:
		return ""
	}
}

// SuppressWeeklySummaries は、毎週同じ概要 (番組紹介) を、関わるエピソードの概要の指紋から除く。
// 同じキーの中で話数 (複数の話数や小数の話数も) が 2 種類以上あれば、その概要はエピソードを見分けないので使わない。episodes の指紋を書き換える。
func SuppressWeeklySummaries(episodes []*Episode) {
	numbers := map[string]map[string]bool{}
	for _, ep := range episodes {
		number := ep.numberKey()
		if ep.Fingerprint == "" || number == "" {
			continue
		}
		key := weeklyKey(ep.Fingerprint)
		if numbers[key] == nil {
			numbers[key] = map[string]bool{}
		}
		numbers[key][number] = true
	}
	for _, ep := range episodes {
		if ep.Fingerprint != "" && len(numbers[weeklyKey(ep.Fingerprint)]) >= 2 {
			ep.Fingerprint = ""
		}
	}
}
