package graph

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
	"github.com/SlashNephy/kotatsu/internal/usecase/watch"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

const (
	// maxSiteSearchQuery は、ヘッダーの検索の語の長さ (文字数) の上限。
	maxSiteSearchQuery = 100
	// maxSiteSearchResults は、ヘッダーの検索で、種類ごとに一度に返す件数の上限。
	maxSiteSearchResults = 100
	// siteSearchReservationRange は、ヘッダーの検索で探す録画予約の期間。今から、この長さの間に重なる予約を探す。
	siteSearchReservationRange = 366 * 24 * time.Hour
	// siteSearchReservationLimit は、ヘッダーの検索で読む録画予約の数。予約の一覧で一度に読める数の上限と同じ。
	siteSearchReservationLimit = 1000
)

// siteSearch は、ヘッダーの検索を始める (設計書 10.3)。種類ごとの結果は、SiteSearch のフィールドのリゾルバが探す。
func (r *Resolver) siteSearch(ctx context.Context, q string) (*model.SiteSearch, error) {
	if _, err := viewer(ctx); err != nil {
		return nil, err
	}
	q = strings.TrimSpace(q)
	if utf8.RuneCountInString(q) > maxSiteSearchQuery {
		return nil, NewError(CodeBadUserInput, fmt.Sprintf("query must be at most %d characters", maxSiteSearchQuery))
	}
	words := siteSearchWords(q)
	if len(words) == 0 {
		return nil, NewError(CodeBadUserInput, "query must not be empty")
	}

	// 番組と録画のほかは、ルールの一覧の絞り込み (画面の searchWords) と同じく、正規化してから区切る。
	return &model.SiteSearch{Query: q, Words: words, NormalizedWords: strings.Fields(normalizeForSiteSearch(q))}, nil
}

// siteSearchWords は、検索の語を、空白 (全角の空白を含む) で区切った語にする。空の語は破棄する。
// 正規化はしない。番組と録画は照合の関数が正規化する。
func siteSearchWords(q string) []string {
	return strings.Fields(q)
}

// normalizeForSiteSearch は、ルールの一覧の絞り込み (画面の normalizeForSearch) と同じく、NFKC にして小文字にそろえる。
// ルールの一覧で同じ語で絞ったときと、同じルールを返すためである。
func normalizeForSiteSearch(s string) string {
	return strings.ToLower(norm.NFKC.String(s))
}

// containsAllWords は、haystack が words のすべてを含むかどうか。haystack は正規化しないで、words は正規化して渡す。
func containsAllWords(haystack string, words []string) bool {
	normalized := normalizeForSiteSearch(haystack)
	for _, word := range words {
		if !strings.Contains(normalized, word) {
			return false
		}
	}

	return true
}

// siteSearchKeywords は、語ごとに、番組名で照合するキーワードを作る。画面の番組の検索と録画の一覧に、同じ語を渡したときと同じ照合になる。
func siteSearchKeywords(words []string) []*model.KeywordInput {
	keywords := make([]*model.KeywordInput, 0, len(words))
	for _, word := range words {
		keywords = append(keywords, &model.KeywordInput{Text: word, Regexp: false, CaseSensitive: false, Fields: []match.Field{match.FieldName}})
	}

	return keywords
}

func checkSiteSearchFirst(first int) error {
	if first < 1 || first > maxSiteSearchResults {
		return NewError(CodeBadUserInput, fmt.Sprintf("first must be between 1 and %d", maxSiteSearchResults))
	}

	return nil
}

// siteSearchPrograms は、これから放送する番組を、番組の検索と同じく探す。
func (r *Resolver) siteSearchPrograms(ctx context.Context, s *model.SiteSearch, first int) (*model.ProgramConnection, error) {
	if err := checkSiteSearchFirst(first); err != nil {
		return nil, err
	}
	conditions := &model.ProgramConditionsInput{
		Keywords: siteSearchKeywords(s.Words), KeywordMatch: match.KeywordMatchAll, ExcludeKeywords: nil, ChannelTypes: nil,
		Services: nil, ExcludeServices: nil, Genres: nil, ExcludeGenres: nil, TimeRanges: nil,
		MinDurationSeconds: nil, MaxDurationSeconds: nil, FreeOnly: nil, Marks: nil, ExcludeMarks: nil,
	}

	return r.searchPrograms(ctx, conditions, nil, first, nil)
}

// siteSearchRecordings は、録画を録画の一覧と同じく探し、新しい順に返す。
func (r *Resolver) siteSearchRecordings(ctx context.Context, s *model.SiteSearch, first int) (*model.RecordingConnection, error) {
	if err := checkSiteSearchFirst(first); err != nil {
		return nil, err
	}
	keywordMatch := match.KeywordMatchAll
	filter := &model.RecordingFilter{
		Keywords: siteSearchKeywords(s.Words), KeywordMatch: &keywordMatch, TagIds: nil, States: nil, ServiceIds: nil,
		Keyword: nil, ExcludeKeywords: nil, CaptionKeywords: nil, CaptionKeywordMatch: nil, Since: nil, Until: nil, RuleID: nil, Genres: nil,
	}

	return r.listRecordings(ctx, first, nil, filter, model.RecordingOrderNewestFirst)
}

// siteSearchRules は、名前、メモ、条件のキーワードに語のすべてを含む録画のルールを、作った順に返す。
func (r *Resolver) siteSearchRules(ctx context.Context, s *model.SiteSearch, first int) (*model.SiteSearchRules, error) {
	if err := checkSiteSearchFirst(first); err != nil {
		return nil, err
	}
	rules, err := r.rules.List(ctx, r.db)
	if err != nil {
		return nil, err
	}
	found := make([]*rule.Rule, 0, len(rules))
	for _, rl := range rules {
		if containsAllWords(strings.Join(append([]string{rl.Name, rl.Memo}, keywordTexts(rl.Conditions)...), "\n"), s.NormalizedWords) {
			found = append(found, rl)
		}
	}
	nodes, err := toRules(ctx, found[:min(len(found), first)]...)
	if err != nil {
		return nil, err
	}

	return &model.SiteSearchRules{Nodes: nodes, TotalCount: len(found)}, nil
}

// siteSearchWatchRules は、名前か条件のキーワードに語のすべてを含む、ログイン中のユーザーの視聴ルールを、作った順に返す。
func (r *Resolver) siteSearchWatchRules(ctx context.Context, s *model.SiteSearch, first int) (*model.SiteSearchWatchRules, error) {
	if err := checkSiteSearchFirst(first); err != nil {
		return nil, err
	}
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	rules, err := watch.ListRules(ctx, r.db, principal.UserID)
	if err != nil {
		return nil, err
	}
	nodes := make([]*model.WatchRule, 0, min(len(rules), first))
	total := 0
	for _, rl := range rules {
		if !containsAllWords(strings.Join(append([]string{rl.Name}, keywordTexts(rl.Conditions)...), "\n"), s.NormalizedWords) {
			continue
		}
		total++
		if len(nodes) < first {
			nodes = append(nodes, toWatchRule(rl))
		}
	}

	return &model.SiteSearchWatchRules{Nodes: nodes, TotalCount: total}, nil
}

// keywordTexts は、条件の含めるキーワードの文を返す。
func keywordTexts(conditions *match.Conditions) []string {
	if conditions == nil {
		return []string{}
	}
	texts := make([]string, 0, len(conditions.Keywords))
	for _, keyword := range conditions.Keywords {
		texts = append(texts, keyword.Text)
	}

	return texts
}

// siteSearchReservations は、今からの録画予約 (録画中を含む) のうち、番組名に語のすべてを含むものを、開始時刻の順に返す。
func (r *Resolver) siteSearchReservations(ctx context.Context, s *model.SiteSearch, first int) (*model.SiteSearchReservations, error) {
	if err := checkSiteSearchFirst(first); err != nil {
		return nil, err
	}
	now := r.clock.Now()
	reservations, err := r.queries.ListReservations(ctx, &query.ReservationListQuery{
		From: now, To: now.Add(siteSearchReservationRange), States: nil, Kinds: nil, Enabled: nil, RuleID: nil,
		AfterStartAt: nil, AfterID: nil, Limit: siteSearchReservationLimit,
	})
	if err != nil {
		return nil, err
	}
	found := make([]*domain.Reservation, 0, len(reservations))
	for _, reservation := range reservations {
		if containsAllWords(reservation.Name, s.NormalizedWords) {
			found = append(found, reservation)
		}
	}
	nodes, err := toReservations(ctx, found[:min(len(found), first)]...)
	if err != nil {
		return nil, err
	}

	return &model.SiteSearchReservations{Nodes: nodes, TotalCount: len(found)}, nil
}

// siteSearchWatchReservations は、ログイン中のユーザーの視聴予約のうち、番組名に語のすべてを含むものを、放送の早い順に返す。
func (r *Resolver) siteSearchWatchReservations(ctx context.Context, s *model.SiteSearch, first int) (*model.SiteSearchWatchReservations, error) {
	if err := checkSiteSearchFirst(first); err != nil {
		return nil, err
	}
	reservations, err := r.listWatchReservations(ctx)
	if err != nil {
		return nil, err
	}
	nodes := make([]*model.WatchReservation, 0, min(len(reservations), first))
	total := 0
	for _, reservation := range reservations {
		if !containsAllWords(reservation.Program.Name, s.NormalizedWords) {
			continue
		}
		total++
		if len(nodes) < first {
			nodes = append(nodes, reservation)
		}
	}

	return &model.SiteSearchWatchReservations{Nodes: nodes, TotalCount: total}, nil
}
