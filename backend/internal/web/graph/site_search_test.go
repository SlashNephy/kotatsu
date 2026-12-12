package graph_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
)

// testProgramWord は、こたつテスト1 のテスト番組の名前に含む語。
const testProgramWord = "テスト番組"

const siteSearchQuery = `query($query: String!, $first: Int!) {
	siteSearch(query: $query) {
		query
		programs(first: $first) { edges { node { name } } pageInfo { hasNextPage } }
		recordings(first: $first) { edges { node { name } } pageInfo { hasNextPage } }
		rules(first: $first) { nodes { name } totalCount }
		watchRules(first: $first) { nodes { name } totalCount }
		reservations(first: $first) { nodes { name } totalCount }
		watchReservations(first: $first) { nodes { program { name } } totalCount }
	}
}`

type siteSearchNamed struct {
	Name string `json:"name"`
}

type siteSearchConnection struct {
	Edges []struct {
		Node siteSearchNamed `json:"node"`
	} `json:"edges"`
	PageInfo struct {
		HasNextPage bool `json:"hasNextPage"`
	} `json:"pageInfo"`
}

func (c *siteSearchConnection) names() []string {
	names := make([]string, 0, len(c.Edges))
	for _, edge := range c.Edges {
		names = append(names, edge.Node.Name)
	}

	return names
}

type siteSearchList struct {
	Nodes      []siteSearchNamed `json:"nodes"`
	TotalCount int               `json:"totalCount"`
}

func (l *siteSearchList) names() []string {
	names := make([]string, 0, len(l.Nodes))
	for _, node := range l.Nodes {
		names = append(names, node.Name)
	}

	return names
}

type siteSearchResult struct {
	SiteSearch struct {
		Query             string               `json:"query"`
		Programs          siteSearchConnection `json:"programs"`
		Recordings        siteSearchConnection `json:"recordings"`
		Rules             siteSearchList       `json:"rules"`
		WatchRules        siteSearchList       `json:"watchRules"`
		Reservations      siteSearchList       `json:"reservations"`
		WatchReservations struct {
			Nodes []struct {
				Program siteSearchNamed `json:"program"`
			} `json:"nodes"`
			TotalCount int `json:"totalCount"`
		} `json:"watchReservations"`
	} `json:"siteSearch"`
}

func (r *siteSearchResult) watchReservationNames() []string {
	names := make([]string, 0, len(r.SiteSearch.WatchReservations.Nodes))
	for _, node := range r.SiteSearch.WatchReservations.Nodes {
		names = append(names, node.Program.Name)
	}

	return names
}

// nameKeywords は、語ごとに、番組名で照合するキーワードを作る。画面の番組の検索と録画の一覧に、同じ語を渡したときの条件。
func nameKeywords(words ...string) []keywordInput {
	keywords := make([]keywordInput, 0, len(words))
	for _, word := range words {
		keywords = append(keywords, keywordInput{Text: word, Regexp: false, CaseSensitive: false, Fields: []string{fieldName}})
	}

	return keywords
}

// TestSiteSearch は、ヘッダーの検索が、番組、録画、録画のルール、視聴ルール、録画予約、視聴予約を、同じ語でまとめて探すことを確認する。
// 番組と録画は、それぞれの画面に、語ごとに番組名のキーワードを渡したときと同じものを返す (設計書 10.3)。
func TestSiteSearch(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	f.addRecording(t, dir, episode1, "completed", 3*time.Hour)
	f.addRecording(t, dir, "みかん紀行", "completed", 2*time.Hour)
	f.addRecording(t, dir, episode2, "completed", time.Hour)
	// どのルールも EPG の番組には一致しない。ルールが予約を作り、録画予約の結果が変わらないようにする。
	for _, input := range []ruleInput{
		{Name: "ＮＥＫＯ 特集", Conditions: ruleConditionsInput{conditionsInput: conditionsInput{Keywords: nameKeywords("ねこ")}}},
		{Name: "いぬ", Memo: "こたつ 特集のメモ", Conditions: ruleConditionsInput{conditionsInput: conditionsInput{Keywords: nameKeywords("いぬ")}}},
		{Name: "うさぎ", Conditions: ruleConditionsInput{conditionsInput: conditionsInput{Keywords: nameKeywords("こたつ特集")}}},
	} {
		f.createTestRule(t, input)
	}
	_, codes := f.createWatchRule(t, "こたつテスト1 テスト番組")
	require.Empty(t, codes)
	f.createProgramReservation(t, 6)
	f.createProgramReservation(t, 7)
	_, codes = f.setWatch(t, 8, true)
	require.Empty(t, codes)

	search := func(t *testing.T, q string, first int) *siteSearchResult {
		t.Helper()

		var got siteSearchResult
		require.Empty(t, f.query(t, siteSearchQuery, map[string]any{varQuery: q, varFirst: first}, &got))

		return &got
	}

	t.Run("番組と録画は、それぞれの画面と同じ結果を返す", func(t *testing.T) {
		t.Parallel()

		got := search(t, " テスト番組　6 ", 3)
		assert.Equal(t, "テスト番組　6", got.SiteSearch.Query)

		var programs searchResult
		require.Empty(t, f.query(t, searchQuery, map[string]any{
			varConditions: conditionsInput{Keywords: nameKeywords(testProgramWord, "6")}, varFirst: 3,
		}, &programs))
		require.NotEmpty(t, programs.names())
		assert.Equal(t, programs.names(), got.SiteSearch.Programs.names())
		assert.Equal(t, programs.SearchPrograms.PageInfo.HasNextPage, got.SiteSearch.Programs.PageInfo.HasNextPage)

		recordings := search(t, "こたつ特集", 1)
		page := f.recordings(t, 1, nil, map[string]any{"keywords": nameKeywords("こたつ特集")})
		assert.Equal(t, []string{episode2}, recordings.SiteSearch.Recordings.names())
		assert.Equal(t, page.names(), recordings.SiteSearch.Recordings.names())
		assert.True(t, recordings.SiteSearch.Recordings.PageInfo.HasNextPage)
	})

	t.Run("ほかの種類は、正規化した語のすべてを含むものを返す", func(t *testing.T) {
		t.Parallel()

		tests := []struct {
			name              string
			query             string
			first             int
			rules             []string
			ruleCount         int
			watchRules        []string
			reservations      []string
			watchReservations []string
		}{
			{
				name: "全角と大文字は、NFKC と小文字にそろえる", query: "Neko", first: 5,
				rules: []string{"ＮＥＫＯ 特集"}, ruleCount: 1,
				watchRules: []string{}, reservations: []string{}, watchReservations: []string{},
			},
			{
				name: "ルールはメモと条件のキーワードでも当たり、数は first を超えて数える", query: "こたつ 特集", first: 1,
				rules: []string{"いぬ"}, ruleCount: 2,
				watchRules: []string{}, reservations: []string{}, watchReservations: []string{},
			},
			{
				name: "予約と視聴予約は番組名で当たる", query: testProgramWord, first: 5,
				rules: []string{}, ruleCount: 0,
				watchRules:        []string{"こたつテスト1 テスト番組"},
				reservations:      []string{programName(6), programName(7)},
				watchReservations: []string{programName(8)},
			},
			{
				name: "すべての語を含むものだけを返す", query: "テスト番組 7", first: 5,
				rules: []string{}, ruleCount: 0,
				watchRules: []string{}, reservations: []string{programName(7)}, watchReservations: []string{},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()

				got := search(t, tt.query, tt.first)
				assert.Equal(t, tt.rules, got.SiteSearch.Rules.names())
				assert.Equal(t, tt.ruleCount, got.SiteSearch.Rules.TotalCount)
				assert.Equal(t, tt.watchRules, got.SiteSearch.WatchRules.names())
				assert.Equal(t, tt.reservations, got.SiteSearch.Reservations.names())
				assert.Equal(t, len(tt.reservations), got.SiteSearch.Reservations.TotalCount)
				assert.Equal(t, tt.watchReservations, got.watchReservationNames())
			})
		}
	})

	t.Run("視聴ルールと視聴予約は、ほかのユーザーのものを返さない", func(t *testing.T) {
		t.Parallel()

		other := f.as(t, "child", domain.RoleViewer)
		var got siteSearchResult
		require.Empty(t, other.query(t, siteSearchQuery, map[string]any{varQuery: testProgramWord, varFirst: 5}, &got))
		assert.Empty(t, got.SiteSearch.WatchRules.Nodes)
		assert.Empty(t, got.SiteSearch.WatchReservations.Nodes)
		assert.Equal(t, []string{programName(6), programName(7)}, got.SiteSearch.Reservations.names())
	})

	t.Run("空の語と長すぎる語は受け付けない", func(t *testing.T) {
		t.Parallel()

		for _, q := range []string{" 　", strings.Repeat("あ", 101)} {
			assert.Equal(t, []string{codeBadUserInput}, f.query(t, siteSearchQuery, map[string]any{varQuery: q, varFirst: 5}, nil), q)
		}
	})
}
