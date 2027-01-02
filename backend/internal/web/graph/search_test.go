package graph_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/lib/id"
)

const searchQuery = `query($conditions: ProgramConditionsInput!, $archive: ArchiveRangeInput, $first: Int!, $after: String) {
	searchPrograms(conditions: $conditions, archive: $archive, first: $first, after: $after) {
		edges { cursor node { id name archived startAt service { name channelType { type } } } }
		pageInfo { hasNextPage hasPreviousPage endCursor }
	}
}`

type searchResult struct {
	SearchPrograms struct {
		Edges []struct {
			Node struct {
				ID       string    `json:"id"`
				Name     string    `json:"name"`
				Archived bool      `json:"archived"`
				StartAt  time.Time `json:"startAt"`
				Service  struct {
					Name string `json:"name"`
				} `json:"service"`
			} `json:"node"`
		} `json:"edges"`
		PageInfo struct {
			HasNextPage     bool    `json:"hasNextPage"`
			HasPreviousPage bool    `json:"hasPreviousPage"`
			EndCursor       *string `json:"endCursor"`
		} `json:"pageInfo"`
	} `json:"searchPrograms"`
}

func (r *searchResult) names() []string {
	names := make([]string, 0, len(r.SearchPrograms.Edges))
	for _, edge := range r.SearchPrograms.Edges {
		names = append(names, edge.Node.Name)
	}

	return names
}

type keywordInput struct {
	Text          string   `json:"text"`
	Regexp        bool     `json:"regexp"`
	CaseSensitive bool     `json:"caseSensitive"`
	Fields        []string `json:"fields"`
}

type genreInput struct {
	Lv1 int  `json:"lv1"`
	Lv2 *int `json:"lv2,omitempty"`
}

type conditionsInput struct {
	Keywords        []keywordInput `json:"keywords,omitempty"`
	KeywordMatch    string         `json:"keywordMatch,omitempty"`
	ExcludeKeywords []keywordInput `json:"excludeKeywords,omitempty"`
	ChannelTypes    []string       `json:"channelTypes,omitempty"`
	Services        []string       `json:"services,omitempty"`
	ExcludeServices []string       `json:"excludeServices,omitempty"`
	Genres          []genreInput   `json:"genres,omitempty"`
	ExcludeGenres   []genreInput   `json:"excludeGenres,omitempty"`
}

// programName は、こたつテスト1 の eventId の番組の名前を返す。
func programName(eventID int) string {
	return fmt.Sprintf("こたつテスト1 テスト番組 %d", eventID)
}

// subProgramName は、こたつテスト1 のサブチャンネルの eventId の番組の名前を返す。
func subProgramName(eventID int) string {
	return fmt.Sprintf("こたつテスト1 サブ テスト番組 %d", eventID)
}

type archiveInput struct {
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
}

// searchVariables は、searchPrograms の query の変数を作る。
func searchVariables(conditions conditionsInput, archive *archiveInput, first int, after *string) map[string]any {
	variables := map[string]any{varConditions: conditions, varFirst: first, varAfter: after}
	if archive != nil {
		variables["archive"] = archive
	}

	return variables
}

// oversizedPattern は、短くても、展開すると大きさの上限を超える正規表現 (設計書 3.5)。
const oversizedPattern = ".{0,1000}.{0,1000}.{0,1000}"

func keyword(text string, regexp bool) keywordInput {
	return keywordInput{Text: text, Regexp: regexp, CaseSensitive: false, Fields: []string{fieldName}}
}

func TestSearchPrograms(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	services := f.serviceIDs(t)
	// other5 は、こたつテスト2 と こたつテスト3 の、eventId 5 の番組の名前。
	other5 := []string{"こたつテスト2 テスト番組 5", "こたつテスト3 テスト番組 5"}

	tests := []struct {
		name       string
		conditions conditionsInput
		want       []string
	}{
		{
			// 開始時刻が同じなら、サービス ID (networkId × 100000 + serviceId) の順。BS の networkId は地上波より小さい。
			name:       "regular expression across services in start time order",
			conditions: conditionsInput{Keywords: []keywordInput{keyword("テスト番組 5$", true)}},
			want: []string{
				"こたつ BS テスト番組 5", programName(5), subProgramName(5), other5[0], other5[1],
			},
		},
		{
			name:       "full-width keyword matches after NFKC",
			conditions: conditionsInput{Keywords: []keywordInput{keyword("こたつテスト１　テスト番組　１４", false)}},
			want:       []string{programName(14)},
		},
		{
			name:       "channel type",
			conditions: conditionsInput{Keywords: []keywordInput{keyword("テスト番組 1[0-1]$", true)}, ChannelTypes: []string{"BS"}},
			want:       []string{"こたつ BS テスト番組 10", "こたつ BS テスト番組 11"},
		},
		{
			name: "exclude keyword",
			conditions: conditionsInput{
				Keywords: []keywordInput{keyword("テスト番組 5$", true)}, ExcludeKeywords: []keywordInput{keyword("サブ|BS", true)},
			},
			want: []string{programName(5), other5[0], other5[1]},
		},
		{
			name: "exclude service within the channel type",
			conditions: conditionsInput{
				Keywords: []keywordInput{keyword("テスト番組 5$", true)}, ChannelTypes: []string{"GR"},
				ExcludeServices: []string{services["こたつテスト2"]},
			},
			want: []string{programName(5), subProgramName(5), other5[1]},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got searchResult
			require.Empty(t, f.query(t, searchQuery, searchVariables(tt.conditions, nil, 50, nil), &got))
			assert.Equal(t, tt.want, got.names())
			assert.False(t, got.SearchPrograms.PageInfo.HasNextPage)
		})
	}
}

// TestSearchProgramsPagination は、カーソルで続きのページを取得できることを確認する。
func TestSearchProgramsPagination(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	conditions := conditionsInput{Keywords: []keywordInput{keyword("^こたつテスト1 テスト番組", true)}}

	pages := [][]string{}
	var after *string
	for {
		var got searchResult
		require.Empty(t, f.query(t, searchQuery, searchVariables(conditions, nil, 5, after), &got))
		pages = append(pages, got.names())
		assert.Equal(t, after != nil, got.SearchPrograms.PageInfo.HasPreviousPage)
		if !got.SearchPrograms.PageInfo.HasNextPage {
			break
		}
		after = got.SearchPrograms.PageInfo.EndCursor
	}

	// こたつテスト1 の番組は 14 件あるが、1 と 2 はテストの時刻より前に終わっているので返さない。
	// 残りの 12 件は、5 件、5 件、2 件に分かれる。
	require.Len(t, pages, 3)
	assert.Equal(t, []int{5, 5, 2}, []int{len(pages[0]), len(pages[1]), len(pages[2])})
	assert.Equal(t, programName(3), pages[0][0])
	assert.Equal(t, programName(14), pages[2][1])
}

// TestSearchArchivedPrograms は、過去の番組を、期間を指定したときだけ検索することを確認する (設計書 3.4)。
func TestSearchArchivedPrograms(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	for _, daysAgo := range []int{5, 40} {
		start := testNow().Add(-time.Duration(daysAgo) * 24 * time.Hour)
		_, err := f.pool.Exec(t.Context(), `INSERT INTO program_archives (
			service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
			name_normalized, description_normalized, extended, genres, related_items, created_at, updated_at, archived_at
		) SELECT id, 9000, 0, $1, $2, false, true, '過去の番組', '', '過去の番組', '', '{}', '[]', '[]', $1, $1, $2
		FROM services WHERE name = 'こたつテスト1'`, start, start.Add(30*time.Minute))
		require.NoError(t, err)
	}
	conditions := conditionsInput{Keywords: []keywordInput{keyword("過去の番組", false)}}

	tests := []struct {
		name    string
		archive *archiveInput
		want    int
	}{
		{name: "without archive", archive: nil, want: 0},
		{name: "default range is the last 30 days", archive: &archiveInput{}, want: 1},
		{name: "explicit range", archive: &archiveInput{From: testNow().Add(-60 * 24 * time.Hour).Format(time.RFC3339)}, want: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got searchResult
			require.Empty(t, f.query(t, searchQuery, searchVariables(conditions, tt.archive, 50, nil), &got))
			require.Len(t, got.SearchPrograms.Edges, tt.want)
			for _, edge := range got.SearchPrograms.Edges {
				assert.True(t, edge.Node.Archived)
				assert.Equal(t, "こたつテスト1", edge.Node.Service.Name)

				// アーカイブの番組も、ID で引ける。
				var node struct {
					Node struct {
						Name     string `json:"name"`
						Archived bool   `json:"archived"`
					} `json:"node"`
				}
				require.Empty(t, f.query(t, `query($id: ID!) { node(id: $id) { ... on Program { name archived } } }`, map[string]any{"id": edge.Node.ID}, &node))
				assert.Equal(t, "過去の番組", node.Node.Name)
				assert.True(t, node.Node.Archived)
			}
		})
	}
}

// TestSearchArchivedProgramsByExtended は、アーカイブの番組の詳細を、正規化したカラムで探せることを確認する。
// カラムをコピーする前に移したアーカイブ (カラムが NULL) は、上流の詳細から正規化して探す (#852)。
func TestSearchArchivedProgramsByExtended(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name               string
		extendedNormalized *string
	}{
		{name: "with the normalized column", extendedNormalized: new("出演者\nABC太郎\n")},
		{name: "moved before the column", extendedNormalized: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			f.syncEPG(t)
			start := testNow().Add(-5 * 24 * time.Hour)
			_, err := f.pool.Exec(t.Context(), `INSERT INTO program_archives (
				service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
				name_normalized, description_normalized, extended_normalized, extended, genres, related_items, created_at, updated_at, archived_at
			) SELECT id, 9000, 0, $1, $2, false, true, '過去の番組', '', '過去の番組', '', $3, '{"出演者": "ＡＢＣ太郎"}', '[]', '[]', $1, $1, $2
			FROM services WHERE name = 'こたつテスト1'`, start, start.Add(30*time.Minute), tt.extendedNormalized)
			require.NoError(t, err)

			conditions := conditionsInput{Keywords: []keywordInput{{Text: actorKeyword, Regexp: false, CaseSensitive: false, Fields: []string{fieldExtended}}}}
			var got searchResult
			require.Empty(t, f.query(t, searchQuery, searchVariables(conditions, &archiveInput{}, 50, nil), &got))
			assert.Equal(t, []string{"過去の番組"}, got.names())
		})
	}
}

func TestSearchProgramsRejectsInvalidInput(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	tests := []struct {
		name      string
		variables map[string]any
		want      string
	}{
		// 正規表現の誤りは、画面が誤っている行に理由を出せるよう、どの一覧の何番目かも返す (#2545)。
		{
			name:      "invalid regular expression",
			variables: searchVariables(conditionsInput{Keywords: []keywordInput{keyword("(", true)}}, nil, 10, nil),
			want:      codeBadUserInput + ":keywords[0]",
		},
		{
			name: "invalid regular expressions in both lists",
			variables: searchVariables(conditionsInput{
				Keywords:        []keywordInput{keyword("ニュース", false), keyword("[", true)},
				ExcludeKeywords: []keywordInput{keyword("(", true)},
			}, nil, 10, nil),
			want: codeBadUserInput + ":keywords[1]:excludeKeywords[0]",
		},
		{
			name: "too large regular expressions in both lists",
			variables: searchVariables(conditionsInput{
				Keywords:        []keywordInput{keyword("ニュース", false), keyword(oversizedPattern, true)},
				ExcludeKeywords: []keywordInput{keyword(oversizedPattern, true)},
			}, nil, 10, nil),
			want: codeBadUserInput + ":keywords[1]:excludeKeywords[0]",
		},
		{name: "too many results", variables: searchVariables(conditionsInput{}, nil, 101, nil), want: codeBadUserInput},
		{name: "invalid cursor", variables: searchVariables(conditionsInput{}, nil, 10, new("bogus")), want: codeBadUserInput},
		{name: "empty archive range", variables: searchVariables(conditionsInput{}, &archiveInput{From: noon, To: noon}, 10, nil), want: codeBadUserInput},
		{name: "invalid service", variables: searchVariables(conditionsInput{Services: []string{id.New().String()}}, nil, 10, nil), want: codeBadUserInput},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, []string{tt.want}, f.query(t, searchQuery, tt.variables, nil))
		})
	}
}

// TestSearchProgramsReadsAllCandidates は、一致する番組が少なくても、候補を最後まで照合して 1 回で返し、
// 続きがないときは hasNextPage を false にすることを確認する。
func TestSearchProgramsReadsAllCandidates(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)

	tests := []struct {
		name       string
		conditions conditionsInput
		want       int
	}{
		// 地上波のサービスの eventId 14 の番組は、候補の最後のほうにある。
		{name: "候補の最後のほうに一致する", conditions: conditionsInput{Keywords: []keywordInput{keyword("テスト番組 14$", true)}}, want: 5},
		{name: "どれにも一致しない", conditions: conditionsInput{Keywords: []keywordInput{keyword("存在しない番組", false)}}, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got searchResult
			require.Empty(t, f.query(t, searchQuery, searchVariables(tt.conditions, nil, 50, nil), &got))
			assert.Len(t, got.names(), tt.want)
			assert.False(t, got.SearchPrograms.PageInfo.HasNextPage)
		})
	}
}

// TestSearchProgramsByGenre は、ジャンルの包含と除外で絞り込めることを確認する。
func TestSearchProgramsByGenre(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	// eventId 5 をアニメ (大分類 7)、6 をアニメの中分類 1 にする。
	_, err := f.pool.Exec(t.Context(), `UPDATE programs SET genres = '[{"lv1":7,"lv2":0,"un1":15,"un2":15}]' WHERE event_id = 5`)
	require.NoError(t, err)
	_, err = f.pool.Exec(t.Context(), `UPDATE programs SET genres = '[{"lv1":7,"lv2":1,"un1":15,"un2":15}]' WHERE event_id = 6`)
	require.NoError(t, err)
	base := []keywordInput{keyword("^こたつテスト1 テスト番組 [4-7]$", true)}

	tests := []struct {
		name       string
		conditions conditionsInput
		want       []string
	}{
		{
			name:       "major genre",
			conditions: conditionsInput{Keywords: base, Genres: []genreInput{{Lv1: 7}}},
			want:       []string{programName(5), programName(6)},
		},
		{
			name:       "minor genre",
			conditions: conditionsInput{Keywords: base, Genres: []genreInput{{Lv1: 7, Lv2: new(1)}}},
			want:       []string{programName(6)},
		},
		{
			name:       "excluded major genre",
			conditions: conditionsInput{Keywords: base, ExcludeGenres: []genreInput{{Lv1: 7}}},
			want:       []string{programName(4), programName(7)},
		},
		{
			name:       "excluded minor genre",
			conditions: conditionsInput{Keywords: base, ExcludeGenres: []genreInput{{Lv1: 7, Lv2: new(0)}}},
			want:       []string{programName(4), programName(6), programName(7)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got searchResult
			require.Empty(t, f.query(t, searchQuery, searchVariables(tt.conditions, nil, 50, nil), &got))
			assert.Equal(t, tt.want, got.names())
		})
	}
}

// TestSearchProgramsNarrowsKeywordsInSQL は、SQL でキーワードを粗く絞っても、照合関数と同じ番組が見つかることを確認する。
// LIKE の記号は文字どおりに扱い、大文字と小文字は、区別するかどうかの指定に従う。
func TestSearchProgramsNarrowsKeywordsInSQL(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	const name = `Kotatsu 100%_OFF \ 特番`
	// まだ終わっていない番組の名前にする。いちばん遅く始まる番組を使う。
	// 番組の検索の gram (#966) は、同期で作るものなので空にし、gram を埋める前の番組として、LIKE の絞り込みを確認する。
	_, err := f.pool.Exec(t.Context(), `UPDATE programs SET name = $1, name_normalized = $1, search_grams = NULL
		WHERE (service_id, event_id) = (SELECT service_id, event_id FROM programs ORDER BY start_at DESC, service_id, event_id LIMIT 1)`, name)
	require.NoError(t, err)

	tests := []struct {
		name          string
		text          string
		caseSensitive bool
		want          int
	}{
		{name: "パーセントとアンダースコアを文字どおりに含む", text: "100%_OFF", caseSensitive: false, want: 1},
		{name: "アンダースコアは任意の 1 文字に一致しない", text: "100%xOFF", caseSensitive: false, want: 0},
		{name: "パーセントは任意の文字列に一致しない", text: "100%OFF", caseSensitive: false, want: 0},
		{name: "バックスラッシュを文字どおりに含む", text: `\ 特番`, caseSensitive: false, want: 1},
		{name: "大文字と小文字を区別しない", text: "kotatsu", caseSensitive: false, want: 1},
		{name: "大文字と小文字を区別する", text: "kotatsu", caseSensitive: true, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			conditions := conditionsInput{Keywords: []keywordInput{{Text: tt.text, Regexp: false, CaseSensitive: tt.caseSensitive, Fields: []string{fieldName}}}}
			var got searchResult
			require.Empty(t, f.query(t, searchQuery, searchVariables(conditions, nil, 50, nil), &got))
			assert.Len(t, got.names(), tt.want)
		})
	}
}

// TestSearchProgramsFoldsCaseLikeMatcher は、大文字と小文字を区別しないキーワードを、SQL で粗く絞っても、
// 照合関数 (unicode.SimpleFold でたどれる文字を同じとみなす) が一致とみなす番組を落とさないことを確認する (#2382)。
// ς と σ と Σ は照合関数では同じ文字だが、PostgreSQL の ILIKE は ς と σ を別の文字とみなす。
func TestSearchProgramsFoldsCaseLikeMatcher(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	// まだ終わっていない番組のうち、遅く始まる 2 つの名前にする。片方は gram を埋め、もう片方は gram を埋める前の番組 (NULL) にする。
	const filled, unfilled = "テストς 1", "テストς 2"
	for i, name := range []string{filled, unfilled} {
		var grams []string
		if name == filled {
			grams = match.SearchGrams(name, "", "")
		}
		_, err := f.pool.Exec(t.Context(), `UPDATE programs SET name = $1, name_normalized = $1, search_grams = $2
			WHERE (service_id, event_id) = (SELECT service_id, event_id FROM programs ORDER BY start_at DESC, service_id, event_id OFFSET $3 LIMIT 1)`,
			name, grams, i)
		require.NoError(t, err)
	}

	tests := []struct {
		name    string
		keyword keywordInput
		want    []string
	}{
		{name: "小文字の σ", keyword: keywordInput{Text: "σ", Regexp: false, CaseSensitive: false, Fields: []string{fieldName}}, want: []string{filled, unfilled}},
		{name: "大文字の Σ", keyword: keywordInput{Text: "Σ", Regexp: false, CaseSensitive: false, Fields: []string{fieldName}}, want: []string{filled, unfilled}},
		{
			name:    "大文字と小文字のない文字と混ぜる",
			keyword: keywordInput{Text: "テストΣ", Regexp: false, CaseSensitive: false, Fields: []string{fieldName}},
			want:    []string{filled, unfilled},
		},
		{name: "正規表現と同じ範囲", keyword: keywordInput{Text: "σ", Regexp: true, CaseSensitive: false, Fields: []string{fieldName}}, want: []string{filled, unfilled}},
		{name: "区別するなら σ に一致しない", keyword: keywordInput{Text: "σ", Regexp: false, CaseSensitive: true, Fields: []string{fieldName}}, want: []string{}},
		{name: "区別するなら ς に一致する", keyword: keywordInput{Text: "ς", Regexp: false, CaseSensitive: true, Fields: []string{fieldName}}, want: []string{filled, unfilled}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			conditions := conditionsInput{Keywords: []keywordInput{tt.keyword}}
			var got searchResult
			require.Empty(t, f.query(t, searchQuery, searchVariables(conditions, nil, 50, nil), &got))
			assert.ElementsMatch(t, tt.want, got.names())
		})
	}
}

// TestSearchProgramsExcludesEndedPrograms は、アーカイブへ移す前の、放送の終わった番組を、
// 過去の放送を含めないときは返さず、含めるときは期間で絞って返すことを確認する。
func TestSearchProgramsExcludesEndedPrograms(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	// 1 つの番組を、2 時間前に終わったことにする。まだ programs に残っている。
	const name = "終わったばかりの番組"
	// 番組の検索の gram (#966) は、書き換えた番組名に合わせて作り直す。
	_, err := f.pool.Exec(t.Context(), `UPDATE programs SET name = $1, name_normalized = $1, search_grams = $4, start_at = $2, end_at = $3
		WHERE (service_id, event_id) = (SELECT service_id, event_id FROM programs ORDER BY start_at, service_id, event_id LIMIT 1)`,
		name, testNow().Add(-3*time.Hour), testNow().Add(-2*time.Hour), match.SearchGrams(name, "", ""))
	require.NoError(t, err)
	conditions := conditionsInput{Keywords: []keywordInput{keyword(name, false)}}

	tests := []struct {
		name    string
		archive *archiveInput
		want    int
	}{
		{name: "過去の放送を含めない", archive: nil, want: 0},
		{name: "過去の放送を含める", archive: &archiveInput{}, want: 1},
		{name: "期間の外", archive: &archiveInput{From: testNow().Add(-48 * time.Hour).Format(time.RFC3339), To: testNow().Add(-24 * time.Hour).Format(time.RFC3339)}, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got searchResult
			require.Empty(t, f.query(t, searchQuery, searchVariables(conditions, tt.archive, 50, nil), &got))
			assert.Len(t, got.names(), tt.want)
		})
	}
}

// TestSearchProgramsSkipsNonMediaServices は、映像も音声も流さないサービス (データ放送など) の番組を返さず、
// 映像のサービスの番組は返すことを確認する。
func TestSearchProgramsSkipsNonMediaServices(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)

	tests := []struct {
		name        string
		serviceID   int64
		serviceType int
		want        int
	}{
		{name: "データ放送のサービス", serviceID: 9999901, serviceType: 0xC0, want: 0},
		{name: "映像のサービス", serviceID: 9999902, serviceType: 0x01, want: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			// まだ終わっていない番組の時間に、そのサービスの番組を、サービスごとに別の名前で置く。
			name := "種別を確かめる番組 " + tt.name
			_, err := f.pool.Exec(t.Context(), `INSERT INTO services (id, network_id, sid, name, name_normalized, service_type, channel_type, channel,
				remote_control_key_id, logo_id, created_at, updated_at)
				SELECT $1::bigint, network_id, $1::bigint % 100000, $2::text, $2::text, $3::bigint, channel_type, channel, remote_control_key_id, logo_id, created_at, updated_at
				FROM services LIMIT 1`, tt.serviceID, tt.name, tt.serviceType)
			require.NoError(t, err)
			_, err = f.pool.Exec(t.Context(), `INSERT INTO programs (service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free,
				name, description, name_normalized, description_normalized, extended, genres, related_items, created_at, updated_at)
				SELECT $1, 1, 0, start_at, end_at, false, true, $2, '', $2, '', '{}', '[]', '[]', created_at, updated_at
				FROM programs ORDER BY start_at DESC LIMIT 1`, tt.serviceID, name)
			require.NoError(t, err)

			var got searchResult
			conditions := conditionsInput{Keywords: []keywordInput{keyword(name, false)}}
			require.Empty(t, f.query(t, searchQuery, searchVariables(conditions, nil, 50, nil), &got))
			assert.Len(t, got.names(), tt.want)
		})
	}
}

// TestSearchProgramsOmitsSharedEvents は、サブチャンネルが元のサービスと同じ番組を流している (イベント共有) とき、
// 元の番組も一致していれば、サブチャンネルの番組を返さないことを確認する。ページをまたいでも省く。
func TestSearchProgramsOmitsSharedEvents(t *testing.T) {
	t.Parallel()

	const (
		// こたつテスト1 (0x0400) とそのサブチャンネル (0x0401) の、Mirakurun のサービス ID。
		mainKey = 0x7FE0*100000 + 0x0400
		subKey  = 0x7FE0*100000 + 0x0401
	)
	main5, sub5 := programName(5), subProgramName(5)
	main6, sub6 := programName(6), "こたつテスト1 サブ テスト番組 6"

	tests := []struct {
		name    string
		keyword string
		first   int
		// excludeMain なら、元のサービス (こたつテスト1) を除外するサービスに入れる。
		excludeMain bool
		want        []string
	}{
		{name: "元の番組も一致すれば、サブチャンネルの番組を省く", keyword: "^こたつテスト1 (サブ )?テスト番組 5$", first: 50, want: []string{main5}},
		{name: "元の番組が一致しなければ、サブチャンネルの番組を残す", keyword: "^こたつテスト1 サブ テスト番組 5$", first: 50, want: []string{sub5}},
		{name: "共有していない番組は、どちらも返す", keyword: "^こたつテスト1 (サブ )?テスト番組 6$", first: 50, want: []string{main6, sub6}},
		{name: "ページをまたいでも省く", keyword: "^こたつテスト1 (サブ )?テスト番組 [56]$", first: 1, want: []string{main5, main6, sub6}},
		{
			// 共有していないサブチャンネルの番組は、元のサービスを除外しても残す (#899)。
			name: "元のサービスを除外すれば、同じ番組を流しているサブチャンネルの番組も除く", keyword: "^こたつテスト1 (サブ )?テスト番組 [56]$", first: 50,
			excludeMain: true, want: []string{sub6},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			f.syncEPG(t)
			// eventId 5 の番組だけ、サブチャンネルがメインと同じ番組を流していることにする。
			for key, items := range map[int64]string{
				mainKey: `[{"type":"shared","serviceId":1024,"eventId":5},{"type":"shared","serviceId":1025,"eventId":5}]`,
				subKey:  `[{"type":"shared","serviceId":1024,"eventId":5}]`,
			} {
				_, err := f.pool.Exec(t.Context(), `UPDATE programs SET related_items = $1 WHERE service_id = $2 AND event_id = 5`, items, key)
				require.NoError(t, err)
			}

			conditions := conditionsInput{Keywords: []keywordInput{keyword(tt.keyword, true)}}
			if tt.excludeMain {
				conditions.ExcludeServices = []string{f.serviceIDs(t)["こたつテスト1"]}
			}
			found := []string{}
			var after *string
			for {
				var got searchResult
				require.Empty(t, f.query(t, searchQuery, searchVariables(conditions, nil, tt.first, after), &got))
				found = append(found, got.names()...)
				if !got.SearchPrograms.PageInfo.HasNextPage {
					break
				}
				after = got.SearchPrograms.PageInfo.EndCursor
			}
			assert.Equal(t, tt.want, found)
		})
	}
}

// TestSearchProgramsOmitsSharedEventsAmongThreeServices は、3 つのサービスで流す同じ番組を、ルールの照合 (rule.pickSharedEvents) と
// 同じく、関連をたどって 1 つに絞ることを確認する (#2304)。元のサービスの番組が条件で外れても、残りの 2 つから 1 つだけを返す。
func TestSearchProgramsOmitsSharedEventsAmongThreeServices(t *testing.T) {
	t.Parallel()

	const (
		// こたつテスト1 (0x0400)、そのサブチャンネル (0x0401)、テストで足す 2 つめのサブチャンネル (0x0402) の、Mirakurun のサービス ID。
		mainKey = 0x7FE0*100000 + 0x0400
		subKey  = 0x7FE0*100000 + 0x0401
		sub2Key = 0x7FE0*100000 + 0x0402
		// mutual は、3 つの番組が互いにほかの 2 つを挙げる関連。地上波の記述子のない同じ番組に、同期で足す関連と同じ形にする。
		mainMutual = `[{"type":"shared","serviceId":1025,"eventId":5},{"type":"shared","serviceId":1026,"eventId":5}]`
		subMutual  = `[{"type":"shared","serviceId":1024,"eventId":5},{"type":"shared","serviceId":1026,"eventId":5}]`
		sub2Mutual = `[{"type":"shared","serviceId":1024,"eventId":5},{"type":"shared","serviceId":1025,"eventId":5}]`
	)
	main5, sub5, sub25 := programName(5), "こたつテスト1 サブ テスト番組 5", "こたつテスト1 サブ2 テスト番組 5"

	tests := []struct {
		name    string
		related map[int64]string
		keyword string
		first   int
		want    []string
	}{
		{
			name:    "3 つとも一致すれば、サービス ID の最も小さい番組だけを返す",
			related: map[int64]string{mainKey: mainMutual, subKey: subMutual, sub2Key: sub2Mutual},
			keyword: "^こたつテスト1 (サブ2? )?テスト番組 5$", first: 50,
			want: []string{main5},
		},
		{
			name:    "元の番組が外れれば、残りの 2 つのうち、サービス ID の小さい番組だけを返す",
			related: map[int64]string{mainKey: mainMutual, subKey: subMutual, sub2Key: sub2Mutual},
			keyword: "^こたつテスト1 サブ2? テスト番組 5$", first: 50,
			want: []string{sub5},
		},
		{
			// 2 ページめは、1 ページめで返したサブチャンネルの番組を見て、2 つめのサブチャンネルの番組を省く。
			name:    "元の番組が外れても、ページをまたいで省く",
			related: map[int64]string{mainKey: mainMutual, subKey: subMutual, sub2Key: sub2Mutual},
			keyword: "^こたつテスト1 (サブ2? テスト番組 5|テスト番組 6)$", first: 1,
			want: []string{sub5, programName(6)},
		},
		{
			// ルールの照合と同じく、残した番組が挙げる番組だけを省く。省いた番組が挙げる番組は省かない。
			name: "関連が鎖になっていれば、省いた番組が挙げる番組は残す",
			related: map[int64]string{
				mainKey: `[{"type":"shared","serviceId":1025,"eventId":5}]`,
				subKey:  `[{"type":"shared","serviceId":1024,"eventId":5},{"type":"shared","serviceId":1026,"eventId":5}]`,
				sub2Key: `[{"type":"shared","serviceId":1025,"eventId":5}]`,
			},
			keyword: "^こたつテスト1 (サブ2? )?テスト番組 5$", first: 50,
			want: []string{main5, sub25},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, nil)
			f.syncEPG(t)
			// こたつテスト1 と同じ TS に、サブチャンネルをもう 1 つ足し、eventId 5 の番組を流させる。
			_, err := f.pool.Exec(t.Context(), `INSERT INTO services SELECT (jsonb_populate_record(s, jsonb_build_object(
				'id', $1::bigint, 'sid', $1::bigint % 100000, 'name', 'こたつテスト1 サブ2', 'name_normalized', 'こたつテスト1 サブ2'))).*
				FROM services s WHERE s.id = $2`, sub2Key, subKey)
			require.NoError(t, err)
			_, err = f.pool.Exec(t.Context(), `INSERT INTO programs SELECT (jsonb_populate_record(p, jsonb_build_object(
				'service_id', $1::bigint, 'name', $3::text, 'name_normalized', $3::text, 'search_grams', NULL::text))).*
				FROM programs p WHERE p.service_id = $2 AND p.event_id = 5`, sub2Key, subKey, sub25)
			require.NoError(t, err)
			for key, items := range tt.related {
				_, err := f.pool.Exec(t.Context(), `UPDATE programs SET related_items = $1 WHERE service_id = $2 AND event_id = 5`, items, key)
				require.NoError(t, err)
			}

			conditions := conditionsInput{Keywords: []keywordInput{keyword(tt.keyword, true)}}
			found := []string{}
			var after *string
			for {
				var got searchResult
				require.Empty(t, f.query(t, searchQuery, searchVariables(conditions, nil, tt.first, after), &got))
				found = append(found, got.names()...)
				if !got.SearchPrograms.PageInfo.HasNextPage {
					break
				}
				after = got.SearchPrograms.PageInfo.EndCursor
			}
			assert.Equal(t, tt.want, found)
		})
	}
}

// TestSearchProgramsKeywordMatch は、含めるキーワードを、すべてに一致か、いずれかに一致かで照合することを確認する。
func TestSearchProgramsKeywordMatch(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	// SQL で粗く絞るキーワード (正規表現でないもの) で確認する。
	keywords := []keywordInput{keyword(programName(5), false), keyword(programName(6), false)}

	tests := []struct {
		name         string
		keywordMatch string
		want         []string
	}{
		{name: "既定はすべてに一致", keywordMatch: "", want: []string{}},
		{name: "すべてに一致", keywordMatch: "ALL", want: []string{}},
		{name: "いずれかに一致", keywordMatch: keywordMatchAny, want: []string{programName(5), programName(6)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			conditions := conditionsInput{Keywords: keywords, KeywordMatch: tt.keywordMatch, ChannelTypes: []string{"GR"}}
			var got searchResult
			require.Empty(t, f.query(t, searchQuery, searchVariables(conditions, nil, 50, nil), &got))
			assert.Equal(t, tt.want, got.names())
		})
	}
}

// fieldExtended は、キーワードで詳細を探す項目。actorKeyword は、出演者で探すキーワード。specialName と aibouName は、gram で探すテストの番組名。
const (
	fieldExtended = "EXTENDED"
	actorKeyword  = "abc太郎"
	specialName   = "ＮＨＫスペシャル　猫の島"
	aibouName     = "相棒 season2"
)

// TestSearchProgramsByGrams は、番組の検索の gram (#966) で候補を絞っても、照合関数が一致とみなす番組を落とさないことを確認する。
// gram を埋めていない番組 (NULL) も、候補に残して照合する。
func TestSearchProgramsByGrams(t *testing.T) {
	t.Parallel()

	f := newFixture(t, nil)
	f.syncEPG(t)
	start := testNow().Add(-5 * 24 * time.Hour)
	archives := []struct {
		eventID           int
		name, description string
		extended          string // 出演者
		filled            bool
	}{
		{eventID: 9001, name: specialName, description: "島の猫を訪ねる", extended: "", filled: true},
		{eventID: 9002, name: aibouName, description: "ＡＢＣ太郎が出演", extended: "ＸＹＺ花子", filled: true},
		{eventID: 9003, name: "猫の旅", description: "", extended: "", filled: false},
	}
	for i, archive := range archives {
		name, description := domain.Normalize(archive.name), domain.Normalize(archive.description)
		var grams []string
		if archive.filled {
			grams = match.SearchGrams(name, description, "出演者\n"+domain.Normalize(archive.extended)+"\n")
		}
		at := start.Add(time.Duration(i) * time.Hour)
		_, err := f.pool.Exec(t.Context(), `INSERT INTO program_archives (
			service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
			name_normalized, description_normalized, extended_normalized, extended, genres, related_items, search_grams, created_at, updated_at, archived_at
		) SELECT id, $1, 0, $2, $3, false, true, $4, $5, $6, $7, $9, jsonb_build_object('出演者', $10::text), '[]', '[]', $8, $2, $2, $3
		FROM services WHERE name = 'こたつテスト1'`, archive.eventID, at, at.Add(30*time.Minute), archive.name, archive.description, name, description, grams,
			"出演者\n"+domain.Normalize(archive.extended)+"\n", archive.extended)
		require.NoError(t, err)
	}

	nameOnly := []string{fieldName}
	const fieldDescription = "DESCRIPTION"
	nameAndDescription := []string{fieldName, fieldDescription}
	tests := []struct {
		name    string
		keyword keywordInput
		want    []string
	}{
		{
			name:    "漢字 1 文字。gram を埋めていない番組も探す",
			keyword: keywordInput{Text: "猫", Regexp: false, CaseSensitive: false, Fields: nameOnly},
			want:    []string{specialName, "猫の旅"},
		},
		{
			name:    "大文字と小文字、全角と半角の違い",
			keyword: keywordInput{Text: "nhk", Regexp: false, CaseSensitive: false, Fields: nameOnly},
			want:    []string{specialName},
		},
		{
			name:    "概要だけに一致する",
			keyword: keywordInput{Text: actorKeyword, Regexp: false, CaseSensitive: false, Fields: nameAndDescription},
			want:    []string{aibouName},
		},
		{
			name:    "番組名だけを見るときは、概要に一致しても返さない",
			keyword: keywordInput{Text: actorKeyword, Regexp: false, CaseSensitive: false, Fields: nameOnly},
			want:    []string{},
		},
		{
			name:    "詳細だけに一致する",
			keyword: keywordInput{Text: "xyz花子", Regexp: false, CaseSensitive: false, Fields: []string{fieldName, fieldExtended}},
			want:    []string{aibouName},
		},
		{
			name:    "正規表現",
			keyword: keywordInput{Text: `season\d`, Regexp: true, CaseSensitive: false, Fields: nameOnly},
			want:    []string{aibouName},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			conditions := conditionsInput{Keywords: []keywordInput{tt.keyword}}
			var got searchResult
			require.Empty(t, f.query(t, searchQuery, searchVariables(conditions, &archiveInput{}, 50, nil), &got))
			assert.Equal(t, tt.want, got.names())
		})
	}
}
