package anime

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/episode"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/syobocal"
)

const (
	// SourceTitle は、番組名を解析して結びつけたエピソードのソース。
	SourceTitle = "title"
	// SourceSyobocalTitles は、しょぼいカレンダーのタイトルの一覧の取り込み元の名前 (anime_imports.source)。
	SourceSyobocalTitles = "syobocal_titles"
	// titleOverlap は、タイトルの一覧を前に取り込んだときより、どれだけ前から更新されたタイトルを取り込み直すか。
	// しょぼいカレンダーの更新日時と、問い合わせた時刻のずれで、更新を取りこぼさないようにする。
	titleOverlap = 24 * time.Hour
)

var (
	// leadingMarks と trailingMarks は、番組名の前後に付く、[新] や [字] のようなマーク。
	leadingMarks  = regexp.MustCompile(`^(?:\[[^\[\]]{1,3}\]\s*)+`)
	trailingMarks = regexp.MustCompile(`(?:\s*\[[^\[\]]{1,3}\])+$`)
	// 番組名の話数の書き方。TVTestAnnictRecorder と同じく、作品名の後に「#1」や「#1-#2」と書くものに加え、「第1話」も読む。
	// どれも作品名、始まりの話数、区切り、終わりの話数、残りの順に取り出す。
	multipleHashEpisodes  = regexp.MustCompile(`^(.+?)\s*#([0-9]+(?:\.[0-9]+)?)(\s*[-・~～〜]\s*#?)([0-9]+(?:\.[0-9]+)?)(.*)$`)
	multipleKanjiEpisodes = regexp.MustCompile(`^(.+?)\s*第([0-9]+(?:\.[0-9]+)?)話(\s*[-・~～〜]\s*第)([0-9]+(?:\.[0-9]+)?)話(.*)$`)
	singleHashEpisode     = regexp.MustCompile(`^(.+?)\s*#([0-9]+(?:\.[0-9]+)?)()()(.*)$`)
	singleKanjiEpisode    = regexp.MustCompile(`^(.+?)\s*第([0-9]+(?:\.[0-9]+)?)話()()(.*)$`)
	// rangeWords は「#」を省いた後ろの数字に続けば、その数字が話数の範囲の終わりだと分かる語。
	rangeWords = regexp.MustCompile(`^(?:(?:話|回)(?:連続|まとめ)|(?:話|回)?(?:一挙|連続放送|まとめ))`)
	// bracketed は、括弧で囲んだ部分。閉じていなければ、終わりまでとする。
	bracketed = regexp.MustCompile(`[「『【\[(<〈《〔][^」』】\])>〉》〕]*[」』】\])>〉》〕]?`)
	// subtitlePattern は、話数の後に「」で書いたサブタイトル。
	subtitlePattern = regexp.MustCompile(`^\s*「([^」]+)」`)
)

// ParsedTitle は、番組名から読み取った作品名と話数。
type ParsedTitle struct {
	// Title は、作品名。
	Title string
	// CountStart と CountEnd は、話数の範囲。1 話だけなら同じ値。
	CountStart float64
	CountEnd   float64
	// Subtitle は、話数の後に「」で書いたサブタイトル。なければ空。
	Subtitle string
}

// ParseTitle は、しょぼいカレンダーで引けない番組 (アニメ専門チャンネルのリピート放送など) の番組名から、作品名と話数を読み取る (設計書 3.8)。
// 話数が書かれていなければ、ok は false。
func ParseTitle(name string) (*ParsedTitle, bool) {
	normalized := episode.FoldKanjiNumber(domain.FoldEpisodeSharp(stripMarks(name)))
	// 先に、複数のエピソードをまとめた書き方を試す。
	for _, pattern := range []*regexp.Regexp{multipleHashEpisodes, multipleKanjiEpisodes, singleHashEpisode, singleKanjiEpisode} {
		match := pattern.FindStringSubmatch(normalized)
		if match == nil {
			continue
		}
		if pattern == multipleHashEpisodes && !strings.HasSuffix(match[3], "#") && !endsRange(match[3], match[5]) {
			continue
		}
		title := strings.TrimSpace(trailingMarks.ReplaceAllString(match[1], ""))
		start, end := parseCount(match[2]), parseCount(match[4])
		if title == "" || start == nil {
			continue
		}
		if end == nil || *end < *start {
			end = start
		}
		parsed := &ParsedTitle{Title: title, CountStart: *start, CountEnd: *end, Subtitle: ""}
		if sub := subtitlePattern.FindStringSubmatch(match[5]); sub != nil {
			parsed.Subtitle = strings.TrimSpace(sub[1])
		}

		return parsed, true
	}

	return nil, false
}

// endsRange は、「#5～10」のように「#」を省いた後ろの数字が、話数の範囲の終わりかどうかを返す。separator は数字の前の区切り、rest は数字の後ろ。
// 「#5 ～10年目の約束～」のような、数字で始まるサブタイトルを範囲と取り違えると、見ていないエピソードまで外部のサービスに記録する。
// そこで、範囲だと分かるときだけ true を返し、決められなければ false を返す (設計書 3.8)。
func endsRange(separator, rest string) bool {
	if closesSubtitle(strings.TrimSpace(separator), rest) {
		return false
	}
	if rangeWords.MatchString(rest) {
		return true
	}
	tail, counted := rest, false
	for _, counter := range []string{"話", "回"} {
		if after, ok := strings.CutPrefix(rest, counter); ok {
			tail, counted = after, true
		}
	}
	if tail == "" {
		return true
	}
	next, _ := utf8.DecodeRuneInString(tail)
	if !unicode.IsSpace(next) {
		// 「100%」「10:30」「3-B」「3・2・1」のように、記号の後ろまでがサブタイトルのことがあるので、範囲の後ろに書く括弧と飾りの記号だけを認める。
		return strings.ContainsRune("「『【[(<〈《〔~★☆◆◇■□●○▼▽▲△♪※", next)
	}
	// 「#5 ～10 years」のように、区切りの前を空けて書いた番組名では、区切りからサブタイトルが始まることがある。
	// 数字の後ろに空白を挟んで文字が続けば、どちらか決められない。
	word := strings.TrimSpace(tail)
	first, _ := utf8.DecodeRuneInString(word)
	spaced := strings.TrimLeftFunc(separator, unicode.IsSpace) != separator
	text := unicode.IsLetter(first) || unicode.IsDigit(first)

	return counted || !spaced || !text || rangeWords.MatchString(word)
}

// closesSubtitle は、区切り separator と同じ記号が、残り rest でサブタイトルを閉じているかどうかを返す (「～10 years～」など)。
// 範囲の後ろのサブタイトルも同じ記号で囲むことがあるので (「#1～3 ～はじまりの日～」)、記号が奇数個のときだけ、閉じているとする。
// 括弧の中の記号と、「A-BOY」や「F-15」のように語の途中にあるハイフンは数えない。波ダッシュとダッシュの書き方は、番組名の正規化でそろえてある。
func closesSubtitle(separator, rest string) bool {
	if separator != "-" && separator != "~" {
		return false
	}
	count := 0
	runes := []rune(bracketed.ReplaceAllString(rest, " "))
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for i, r := range runes {
		if string(r) != separator {
			continue
		}
		inWord := i > 0 && i+1 < len(runes) && isWord(runes[i-1]) && isWord(runes[i+1])
		if separator != "-" || !inWord {
			count++
		}
	}

	return count%2 == 1
}

// stripMarks は、番組名を NFKC で正規化し、前後の [新] や [字] のようなマークを除く。
func stripMarks(name string) string {
	return strings.TrimSpace(trailingMarks.ReplaceAllString(leadingMarks.ReplaceAllString(domain.Normalize(name), ""), ""))
}

// TitleKey は、作品名を検索するキーを返す。NFKC で正規化し、空白を除き、小文字にする。
func TitleKey(title string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}

		return unicode.ToLower(r)
	}, domain.Normalize(title))
}

// Series は、番組のシリーズの記述子の話数と、再放送かどうか (#1311)。
type Series struct {
	Episode int32
	Repeat  bool
}

// seriesOf は、DB のカラムから Series を返す。話数がなければ nil を返す。
func seriesOf(episode *int32, repeat pgtype.Bool) *Series {
	if episode == nil || *episode <= 0 {
		return nil
	}

	return &Series{Episode: *episode, Repeat: repeat.Valid && repeat.Bool}
}

// titleEpisodes は、番組名 name を解析したエピソードを返す。作品名から作品 (TID) と話数のずれを決められれば (resolveTitle)、
// その TID を付け、話数をずらす。番組名に話数が書かれていなければ、シリーズの記述子の話数 series を使い (#1311)、
// マークを除いた番組名を作品名とする。番組名の話数とシリーズの記述子の話数が食い違えば、番組名の話数を使う。
// 番組名は人が書くので、記述子より誤りに気付かれやすい。どちらにも話数がなければ、空の一覧を返す。
func titleEpisodes(ctx context.Context, db sqlc.DBTX, name string, series *Series) ([]*Episode, error) {
	var seriesEpisode *int32
	if series != nil {
		seriesEpisode = &series.Episode
	}
	parsed, ok := titleOf(name, seriesEpisode)
	if !ok {
		return []*Episode{}, nil
	}
	rerun := slices.Contains(domain.Marks(name), "再") || (series != nil && series.Repeat)
	episode := &Episode{
		Source: SourceTitle, TID: nil, PID: nil, CountStart: new(parsed.CountStart), CountEnd: new(parsed.CountEnd),
		Subtitle: nil, First: false, Last: false, Rerun: rerun,
	}
	if parsed.Subtitle != "" {
		episode.Subtitle = new(parsed.Subtitle)
	}
	link, ok, err := resolveTitle(ctx, sqlc.New(db), TitleKey(parsed.Title))
	if err != nil {
		return nil, err
	}
	if !ok {
		return []*Episode{episode}, nil
	}
	if start, end, ok := link.shift(episode.CountStart, episode.CountEnd); ok {
		episode.TID = new(link.tid)
		episode.CountStart, episode.CountEnd = start, end
	}

	return []*Episode{episode}, nil
}

//go:generate go tool mockgen -typed -destination=mock_title_fetcher_test.go -package=anime_test . TitleFetcher

// TitleFetcher は、しょぼいカレンダーのタイトルの一覧を取得する。*syobocal.Client が満たす。
type TitleFetcher interface {
	TitleLookup(ctx context.Context, since time.Time) ([]*syobocal.Title, error)
}

var _ TitleFetcher = new(syobocal.Client)

// importTitles は、しょぼいカレンダーのタイトルの一覧を取り込み、取り込んだタイトルの数を返す。
// 前に取り込んだときより後に更新されたタイトルだけを取得する。初めてなら、すべてのタイトルを 1 回の問い合わせで取得する。
func (i *Importer) importTitles(ctx context.Context) (int, error) {
	q := sqlc.New(i.db)
	since := time.Time{}
	last, err := q.GetSyobocalTitlesLastUpdate(ctx)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return 0, fmt.Errorf("failed to read the syobocal titles: %w", err)
	case last != nil:
		since = last.Add(-titleOverlap)
	}
	titles, err := i.titles.TitleLookup(ctx, since)
	if err != nil {
		return 0, err
	}
	var count int32
	err = pgx.BeginFunc(ctx, i.db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		for _, title := range titles {
			if title.TID <= 0 || title.Title == "" {
				continue
			}
			var lastUpdate *time.Time
			if !title.LastUpdate.IsZero() {
				lastUpdate = new(title.LastUpdate)
			}
			if err := q.UpsertSyobocalTitle(ctx, sqlc.UpsertSyobocalTitleParams{
				Tid: title.TID, Title: title.Title, TitleKey: TitleKey(title.Title), LastUpdate: lastUpdate,
			}); err != nil {
				return fmt.Errorf("failed to save a syobocal title: %w", err)
			}
		}
		if count, err = q.CountSyobocalTitles(ctx); err != nil {
			return fmt.Errorf("failed to count the syobocal titles: %w", err)
		}

		return q.RecordAnimeImport(ctx, sqlc.RecordAnimeImportParams{Source: SourceSyobocalTitles, Etag: nil, Now: i.clock.Now(), ItemCount: count})
	})
	if err != nil {
		return 0, err
	}

	return int(count), nil
}
