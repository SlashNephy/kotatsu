package match_test

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/stretchr/testify/assert"
	"pgregory.net/rapid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/match"
)

// trialsPerProgram は、番組 1 つに対して試すキーワードや条件の数。番組を作り直すより安いので、既定の 100 回でも多くの組み合わせを試せる。
const trialsPerProgram = 5

// textFragments は、番組の文字列とキーワードを作る断片。種類を絞って、キーワードが番組に当たりやすくする。
// 大文字と小文字の組が 3 つ以上の文字にわたるもの (k と K と U+212A、σ と ς と Σ など)、全角と半角、囲み文字、
// 波ダッシュとダッシュの類、文字をまたいで合成される濁点を含める。
func textFragments() []string {
	return []string{
		"猫", "島", "の", "か", "\u3099", "ｶ", "ﾞ",
		"a", "A", "ａ", "Ａ", "k", "K", "\u212A", "s", "S", "ſ", "σ", "ς", "Σ", "ß", "ẞ", "в", "ᲀ",
		"1", "１", "#", " ", "　", "\n", "~", "～", "〜", "-", "－", "—", "ー",
		"🈟", "[新]", "［新］", "【再】", "(字)",
	}
}

func drawText(t *rapid.T, label string, minimum, maximum int) string {
	return strings.Join(rapid.SliceOfN(rapid.SampledFrom(textFragments()), minimum, maximum).Draw(t, label), "")
}

// drawPart は、text のひと続きの部分を返す。text が空なら、断片から作る。
func drawPart(t *rapid.T, label, text string) string {
	runes := []rune(text)
	if len(runes) == 0 {
		return drawText(t, label, 1, 3)
	}
	from := rapid.IntRange(0, len(runes)-1).Draw(t, label+"From")
	to := rapid.IntRange(from+1, min(len(runes), from+4)).Draw(t, label+"To")

	return string(runes[from:to])
}

// drawKeywordText は、文字どおりのキーワードの文字列を作る。半分は番組の文字列から取り、当たる場合も当たらない場合も出るようにする。
// 番組の文字列から取るときは、大文字と小文字を替えることもある。
func drawKeywordText(t *rapid.T, label string, p *match.Program) string {
	if !rapid.Bool().Draw(t, label+"FromProgram") {
		return drawText(t, label, 1, 3)
	}
	part := drawPart(t, label, rapid.SampledFrom([]string{p.Name, p.Description, p.Extended}).Draw(t, label+"Source"))
	if rapid.Bool().Draw(t, label+"Fold") {
		return strings.Map(unicode.SimpleFold, part)
	}

	return part
}

// drawPattern は、番組 p に当たることのある正規表現を組み立てる。入れ子の深さは depth までにする。
func drawPattern(t *rapid.T, p *match.Program, depth int) string {
	// quoted は、文字どおりの文字列。番組に当たりやすくするため、多めに出す。
	const quoted = "quoted"
	kinds := []string{quoted, quoted, quoted, "class", "position"}
	if depth > 0 {
		kinds = append(kinds, "concat", "alternate", "alternate", "repeat", "flags", "flags")
	}
	switch rapid.SampledFrom(kinds).Draw(t, "kind") {
	case "class":
		return rapid.SampledFrom([]string{".", "[ak]", "[^a]", "[ぁ-ん]", `\d`, `\s`, "(?s:.)"}).Draw(t, "class")
	case "position":
		return rapid.SampledFrom([]string{"^", "$", `\b`, `\B`, `\A`, `\z`, "(?m:^)", "(?m:$)", ""}).Draw(t, "position")
	case "concat":
		return drawPattern(t, p, depth-1) + drawPattern(t, p, depth-1)
	case "alternate":
		return "(" + drawPattern(t, p, depth-1) + "|" + drawPattern(t, p, depth-1) + ")"
	case "repeat":
		quantifier := rapid.SampledFrom([]string{"?", "*", "+", "{0,2}", "{1,2}", "{2}", "+?"}).Draw(t, "quantifier")

		return "(?:" + drawPattern(t, p, depth-1) + ")" + quantifier
	case "flags":
		return rapid.SampledFrom([]string{"(?i:", "(?-i:"}).Draw(t, "flags") + drawPattern(t, p, depth-1) + ")"
	default:
		return regexp.QuoteMeta(drawKeywordText(t, "quotedText", p))
	}
}

func drawFields(t *rapid.T, label string) []match.Field {
	return rapid.SliceOfNDistinct(rapid.SampledFrom(match.FieldValues()), 1, 3, rapid.ID).Draw(t, label)
}

func drawKeyword(t *rapid.T, label string, p *match.Program) *match.Keyword {
	k := &match.Keyword{
		Regexp: rapid.Bool().Draw(t, label+"Regexp"), CaseSensitive: rapid.Bool().Draw(t, label+"CaseSensitive"), Fields: drawFields(t, label+"Fields"),
	}
	if k.Regexp {
		k.Text = drawPattern(t, p, 2)
	}
	if k.Text == "" {
		k.Regexp, k.Text = false, drawKeywordText(t, label, p)
	}

	return k
}

func drawKeywords(t *rapid.T, label string, p *match.Program) []*match.Keyword {
	return drawList(t, label, 1, 3, func(t *rapid.T) *match.Keyword { return drawKeyword(t, label, p) })
}

// drawList は、draw で作った要素を、minimum 個から maximum 個まで並べる。
func drawList[V any](t *rapid.T, label string, minimum, maximum int, draw func(t *rapid.T) V) []V {
	return rapid.SliceOfN(rapid.Custom(draw), minimum, maximum).Draw(t, label)
}

func drawServiceID(t *rapid.T) int64 {
	return rapid.SampledFrom([]int64{serviceGR, serviceGRSub, serviceBS}).Draw(t, "service")
}

func drawGenre(t *rapid.T) *match.Genre {
	genre := &match.Genre{Lv1: rapid.IntRange(0, 2).Draw(t, "lv1")}
	if rapid.Bool().Draw(t, "hasLv2") {
		genre.Lv2 = new(rapid.IntRange(0, 2).Draw(t, "lv2"))
	}

	return genre
}

func drawTimeRange(t *rapid.T) *match.TimeRange {
	const minutesPerDay = 24 * 60

	return &match.TimeRange{
		Weekdays:    rapid.SliceOfNDistinct(rapid.IntRange(0, 6), 1, 3, rapid.ID).Draw(t, "weekdays"),
		StartMinute: rapid.IntRange(0, minutesPerDay-1).Draw(t, "startMinute"),
		// 日付をまたぐ短い範囲も、最長の 1 週間も出るようにする。
		DurationMinutes: rapid.OneOf(rapid.IntRange(1, 12*60), rapid.IntRange(1, 7*minutesPerDay)).Draw(t, "durationMinutes"),
	}
}

// drawStartAt は、2 週間の中の開始時刻を、秒の単位で返す。照合するタイムゾーンに直すことも確認するよう、UTC で表す。
func drawStartAt(t *rapid.T) time.Time {
	const secondsPerTwoWeeks = 14 * 24 * 60 * 60

	return time.Date(2026, 10, 10, 0, 0, 0, 0, time.UTC).Add(time.Duration(rapid.IntRange(0, secondsPerTwoWeeks-1).Draw(t, "startAt")) * time.Second)
}

func drawProgram(t *rapid.T) *match.ProgramInput {
	return &match.ProgramInput{
		ServiceID:   drawServiceID(t),
		SharedFrom:  rapid.SampledFrom([]int64{0, serviceGR}).Draw(t, "sharedFrom"),
		ChannelType: rapid.SampledFrom([]string{channelGR, channelBS}).Draw(t, "channelType"),
		Name:        drawText(t, "name", 0, 8),
		Description: drawText(t, "description", 0, 8),
		Extended:    map[string]string{drawText(t, "heading", 0, 2): drawText(t, "body", 0, 6)},
		Genres:      drawList(t, "programGenres", 0, 2, drawGenre),
		StartAt:     drawStartAt(t),
		Duration:    time.Duration(rapid.IntRange(0, 4).Draw(t, "duration")) * time.Second,
		IsFree:      rapid.Bool().Draw(t, "isFree"),
	}
}

func drawMark(t *rapid.T) string {
	return rapid.SampledFrom([]string{"新", "再", "字", "終"}).Draw(t, "mark")
}

// drawConditions は、検証を通る条件を作る。多くの項目を埋めると、どの番組にも一致しなくなるので、項目は 3 回に 1 回だけ埋める。
func drawConditions(t *rapid.T, p *match.Program) *match.Conditions {
	c := &match.Conditions{
		KeywordMatch: rapid.SampledFrom([]match.KeywordMatch{"", match.KeywordMatchAll, match.KeywordMatchAny}).Draw(t, "keywordMatch"),
	}
	drawChannelType := func(t *rapid.T) string {
		return rapid.SampledFrom([]string{channelGR, channelBS}).Draw(t, "channelType")
	}
	for _, item := range []struct {
		name string
		fill func()
	}{
		{"keywords", func() { c.Keywords = drawKeywords(t, "keywords", p) }},
		{"excludeKeywords", func() { c.ExcludeKeywords = drawKeywords(t, "excludeKeywords", p) }},
		{"channelTypes", func() { c.ChannelTypes = []string{drawChannelType(t)} }},
		{"serviceIds", func() { c.ServiceIDs = drawList(t, "serviceIds", 1, 2, drawServiceID) }},
		{"excludeServiceIds", func() { c.ExcludeServiceIDs = drawList(t, "excludeServiceIds", 1, 2, drawServiceID) }},
		{"genres", func() { c.Genres = drawList(t, "genres", 1, 3, drawGenre) }},
		{"excludeGenres", func() { c.ExcludeGenres = drawList(t, "excludeGenres", 1, 2, drawGenre) }},
		{"timeRanges", func() { c.TimeRanges = drawList(t, "timeRanges", 1, 3, drawTimeRange) }},
		{"minDurationSeconds", func() { c.MinDurationSeconds = new(rapid.IntRange(0, 2).Draw(t, "minDurationSeconds")) }},
		{"maxDurationSeconds", func() { c.MaxDurationSeconds = new(rapid.IntRange(2, 4).Draw(t, "maxDurationSeconds")) }},
		{"freeOnly", func() { c.FreeOnly = true }},
		{"marks", func() { c.Marks = drawList(t, "marks", 1, 3, drawMark) }},
		{"excludeMarks", func() { c.ExcludeMarks = drawList(t, "excludeMarks", 1, 2, drawMark) }},
	} {
		if rapid.IntRange(0, 2).Draw(t, item.name+"Filled") == 2 {
			item.fill()
		}
	}

	return c
}

// jst は、夏時間のないタイムゾーン。
func jst() *time.Location {
	return time.FixedZone("JST", 9*60*60)
}

func matches(t *rapid.T, c *match.Conditions, p *match.Program) bool {
	matcher, err := match.Compile(c, jst())
	if err != nil {
		t.Fatalf("failed to compile %+v: %v", c, err)
	}

	return matcher.Match(p)
}

// TestMatchRegexpAgreesWithRegexpProperty は、どんな正規表現でも、前段の絞り込みを通した照合が、標準の regexp だけの照合と
// 同じ結果になることを確認する (設計書 3.5、#852)。
func TestMatchRegexpAgreesWithRegexpProperty(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		p := match.NewProgram(&match.ProgramInput{Name: drawText(t, "name", 0, 8)})
		for range trialsPerProgram {
			// 空の正規表現は検証が拒むので、空の組にする。
			pattern := cmp.Or(drawPattern(t, p, 3), "()")
			caseSensitive := rapid.Bool().Draw(t, "caseSensitive")
			reference := pattern
			if !caseSensitive {
				reference = "(?i)" + pattern
			}

			want := regexp.MustCompile(reference).MatchString(p.Name)
			got := matches(t, &match.Conditions{Keywords: []*match.Keyword{
				{Text: pattern, Regexp: true, CaseSensitive: caseSensitive, Fields: []match.Field{match.FieldName}},
			}}, p)
			if got != want {
				t.Fatalf("%q on %q: got %t, want %t", reference, p.Name, got, want)
			}
		}
	})
}

// TestMatchLiteralAgreesWithRegexpProperty は、文字どおりのキーワードを文字列の検索で探しても (#530)、同じ文字列を正規表現で探したときと
// 同じ結果になることを確認する。大文字と小文字を区別しない照合が、(?i) と同じ文字の組を同じ文字とみなすことも確認する。
func TestMatchLiteralAgreesWithRegexpProperty(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		p := match.NewProgram(drawProgram(t))
		for range trialsPerProgram {
			text := drawKeywordText(t, "keyword", p)
			literal := &match.Keyword{Text: text, Regexp: false, CaseSensitive: rapid.Bool().Draw(t, "caseSensitive"), Fields: drawFields(t, "fields")}
			// 正規表現は正規化しないので、文字どおりのキーワードと同じく正規化してから渡す。
			quoted := &match.Keyword{
				Text: regexp.QuoteMeta(domain.Normalize(text)), Regexp: true, CaseSensitive: literal.CaseSensitive, Fields: literal.Fields,
			}

			got := matches(t, &match.Conditions{Keywords: []*match.Keyword{literal}}, p)
			want := matches(t, &match.Conditions{Keywords: []*match.Keyword{quoted}}, p)
			if got != want {
				t.Fatalf("%+v on %+v: got %t, but the regular expression %q got %t", literal, p, got, quoted.Text, want)
			}
		}
	})
}

// TestMatchIgnoresWidthProperty は、番組名とキーワードのどちらを全角で書いても、照合の結果が変わらないことを確認する (設計書 3.5)。
func TestMatchIgnoresWidthProperty(t *testing.T) {
	t.Parallel()

	// 全角の英数字と記号 (U+FF01 から U+FF5E) は、ASCII の文字と同じ順に並ぶ。
	widen := func(s string) string {
		return strings.Map(func(r rune) rune {
			switch {
			case r == ' ':
				return '\u3000'
			case r > ' ' && r <= '~':
				return r - '!' + '！'
			default:
				return r
			}
		}, s)
	}
	rapid.Check(t, func(t *rapid.T) {
		name := drawText(t, "name", 0, 8)
		program := match.NewProgram(&match.ProgramInput{Name: name})
		wide := match.NewProgram(&match.ProgramInput{Name: widen(name)})
		text := drawKeywordText(t, "keyword", program)
		caseSensitive := rapid.Bool().Draw(t, "caseSensitive")
		conditions := func(text string) *match.Conditions {
			return &match.Conditions{Keywords: []*match.Keyword{
				{Text: text, Regexp: false, CaseSensitive: caseSensitive, Fields: []match.Field{match.FieldName}},
			}}
		}

		want := matches(t, conditions(text), program)
		if got := matches(t, conditions(widen(text)), program); got != want {
			t.Fatalf("%q on %q: got %t with the full-width keyword, want %t", text, name, got, want)
		}
		if got := matches(t, conditions(text), wide); got != want {
			t.Fatalf("%q on %q: got %t with the full-width name, want %t", text, name, got, want)
		}
	})
}

// TestRequiredGramsKeepMatchesProperty は、条件に一致する番組の gram が、条件のキーワードの gram をすべて含むこと、
// つまり、番組の検索がインデックスの絞り込みで一致する番組を落とさないことを確認する (設計書 3.5、#966)。
func TestRequiredGramsKeepMatchesProperty(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		p := match.NewProgram(drawProgram(t))
		grams := match.SearchGrams(p.Name, p.Description, p.Extended)
		for range trialsPerProgram {
			c := &match.Conditions{
				Keywords:     drawKeywords(t, "keywords", p),
				KeywordMatch: rapid.SampledFrom(match.KeywordMatchValues()).Draw(t, "keywordMatch"),
			}
			if !matches(t, c, p) {
				continue
			}
			for _, gram := range match.RequiredGrams(c) {
				if !slices.Contains(grams, gram) {
					t.Fatalf("%+v matches, but the required gram %q is not in the grams of the program %q", p, gram, grams)
				}
			}
		}
	})
}

// TestTextRequiredGramsKeepMatchesProperty は、キーワードに一致する文の集まり (録画の字幕) の gram が、
// 絞り込みに使う gram をすべて含むことを確認する (設計書 3.5、#2214)。
func TestTextRequiredGramsKeepMatchesProperty(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		texts := drawList(t, "texts", 1, 3, func(t *rapid.T) string { return domain.Normalize(drawText(t, "text", 0, 6)) })
		p := &match.Program{Name: texts[0], Description: texts[len(texts)-1]}
		drawn := drawKeywords(t, "keywords", p)
		keywords := make([]*match.TextKeyword, 0, len(drawn))
		for _, k := range drawn {
			keywords = append(keywords, &match.TextKeyword{Text: k.Text, Regexp: k.Regexp, CaseSensitive: k.CaseSensitive})
		}
		matcher, err := match.CompileText(keywords, rapid.SampledFrom(match.KeywordMatchValues()).Draw(t, "keywordMatch"))
		if err != nil {
			t.Fatalf("failed to compile the keywords: %v", err)
		}
		if !matcher.Match(texts) {
			return
		}
		grams := match.TextGrams(texts)
		for _, gram := range matcher.RequiredGrams() {
			if !slices.Contains(grams, gram) {
				t.Fatalf("%q matches, but the required gram %q is not in the grams %q", texts, gram, grams)
			}
		}
	})
}

// TestMatchCombinesConditionsProperty は、条件の全体の結果が、項目を 1 つずつ別の条件にした結果を、設計書 4.2 のとおりに
// 組み合わせたものになることを確認する。含める項目はすべてを満たし、除く項目はどれにも当たらない番組だけに一致する。
// 1 つの番組を多くの条件と照合しても、照合の間に保存する畳んだ文字列で結果が変わらないことも確認する。
func TestMatchCombinesConditionsProperty(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		in := drawProgram(t)
		p := match.NewProgram(in)
		for range trialsPerProgram {
			c := drawConditions(t, p)
			single := func(c *match.Conditions) bool { return matches(t, c, p) }
			keyword := func(k *match.Keyword) bool { return single(&match.Conditions{Keywords: []*match.Keyword{k}}) }
			genre := func(g *match.Genre) bool { return single(&match.Conditions{Genres: []*match.Genre{g}}) }
			mark := func(m string) bool { return single(&match.Conditions{Marks: []string{m}}) }

			// included は、含める条件。すべて満たす必要がある。
			included := []bool{
				single(&match.Conditions{FreeOnly: c.FreeOnly}),
				single(&match.Conditions{MinDurationSeconds: c.MinDurationSeconds}),
				single(&match.Conditions{MaxDurationSeconds: c.MaxDurationSeconds}),
				len(c.Genres) == 0 || slices.ContainsFunc(c.Genres, genre),
				len(c.Marks) == 0 || slices.ContainsFunc(c.Marks, mark),
				len(c.TimeRanges) == 0 || slices.ContainsFunc(c.TimeRanges, func(r *match.TimeRange) bool {
					return single(&match.Conditions{TimeRanges: []*match.TimeRange{r}})
				}),
				// チャンネル種別とサービスは、どちらかに含まれればよい。
				len(c.ChannelTypes)+len(c.ServiceIDs) == 0 ||
					slices.ContainsFunc(c.ChannelTypes, func(channelType string) bool {
						return single(&match.Conditions{ChannelTypes: []string{channelType}})
					}) ||
					slices.ContainsFunc(c.ServiceIDs, func(id int64) bool { return single(&match.Conditions{ServiceIDs: []int64{id}}) }),
			}
			if c.KeywordMatch == match.KeywordMatchAny {
				included = append(included, len(c.Keywords) == 0 || slices.ContainsFunc(c.Keywords, keyword))
			} else {
				for _, k := range c.Keywords {
					included = append(included, keyword(k))
				}
			}
			excluded := slices.ContainsFunc(c.ExcludeKeywords, keyword) || slices.ContainsFunc(c.ExcludeGenres, genre) ||
				slices.ContainsFunc(c.ExcludeMarks, mark) ||
				slices.ContainsFunc(c.ExcludeServiceIDs, func(id int64) bool { return !single(&match.Conditions{ExcludeServiceIDs: []int64{id}}) })

			want := !slices.Contains(included, false) && !excluded
			if got := matches(t, c, match.NewProgram(in)); got != want {
				t.Fatalf("%+v on %+v: got %t, want %t", c, in, got, want)
			}
		}
	})
}

// TestMatchTimeRangesProperty は、曜日と時間帯の照合が、実際の日付ごとに範囲の始まりと終わりの時刻を並べて探した結果と
// 同じになることを確認する (設計書 4.2)。日付と週をまたぐ範囲も含む。
func TestMatchTimeRangesProperty(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		start := drawStartAt(t)
		r := drawTimeRange(t)
		// 半分は、範囲の始まりか終わりの、1 秒前から 1 秒後までにする。
		if rapid.Bool().Draw(t, "atBoundary") {
			day := start.In(jst())
			start = time.Date(day.Year(), day.Month(), day.Day()-int(day.Weekday())+r.Weekdays[0], 0, r.StartMinute, 0, 0, jst())
			if rapid.Bool().Draw(t, "atEnd") {
				start = start.Add(time.Duration(r.DurationMinutes) * time.Minute)
			}
			start = start.Add(time.Duration(rapid.IntRange(-1, 1).Draw(t, "seconds")) * time.Second).UTC()
		}

		want := false
		local := start.In(jst())
		// 範囲は最長で 1 週間なので、7 日前に始まったものまで見る。
		for daysAgo := range 8 {
			from := time.Date(local.Year(), local.Month(), local.Day()-daysAgo, 0, r.StartMinute, 0, 0, jst())
			until := from.Add(time.Duration(r.DurationMinutes) * time.Minute)
			if slices.Contains(r.Weekdays, int(from.Weekday())) && !start.Before(from) && start.Before(until) {
				want = true
			}
		}

		got := matches(t, &match.Conditions{TimeRanges: []*match.TimeRange{r}}, match.NewProgram(&match.ProgramInput{StartAt: start}))
		if got != want {
			t.Fatalf("%+v at %s: got %t, want %t", r, local, got, want)
		}
	})
}

// TestEncodeRoundTripProperty は、保存して読み直した条件が、元の条件と同じになることを確認する (設計書 8.3)。
func TestEncodeRoundTripProperty(t *testing.T) {
	t.Parallel()

	rapid.Check(t, func(t *rapid.T) {
		c := drawConditions(t, match.NewProgram(drawProgram(t)))
		encoded, err := match.Encode(c)
		if err != nil {
			t.Fatalf("failed to encode %+v: %v", c, err)
		}
		decoded, err := match.Decode(encoded)
		if err != nil {
			t.Fatalf("failed to decode %s: %v", encoded, err)
		}
		if !assert.ObjectsAreEqual(c, decoded) {
			t.Fatalf("%s: got %+v after decoding, want %+v", encoded, decoded, c)
		}
	})
}
