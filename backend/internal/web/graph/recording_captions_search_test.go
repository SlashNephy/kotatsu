package graph_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/web/graph"
)

const listRecordingCaptionMatches = `query($first: Int!, $after: String, $filter: RecordingFilter) {
	recordings(first: $first, after: $after, filter: $filter) {
		edges { node { name recordedFrom } captionMatches { source from to text } }
		pageInfo { hasNextPage endCursor }
	} }`

const listRecordingCaptionMatchesInOrder = `query($first: Int!, $after: String, $filter: RecordingFilter, $order: RecordingOrder!) {
	recordings(first: $first, after: $after, filter: $filter, order: $order) {
		edges { node { name recordedFrom } captionMatches { source from to text } }
		pageInfo { hasNextPage endCursor }
	} }`

type captionMatchPage struct {
	Recordings struct {
		Edges []struct {
			Node struct {
				Name         string    `json:"name"`
				RecordedFrom time.Time `json:"recordedFrom"`
			} `json:"node"`
			CaptionMatches []struct {
				Source string    `json:"source"`
				From   time.Time `json:"from"`
				To     time.Time `json:"to"`
				Text   string    `json:"text"`
			} `json:"captionMatches"`
		} `json:"edges"`
		PageInfo struct {
			HasNextPage bool    `json:"hasNextPage"`
			EndCursor   *string `json:"endCursor"`
		} `json:"pageInfo"`
	} `json:"recordings"`
}

func (p *captionMatchPage) names() []string {
	names := make([]string, 0, len(p.Recordings.Edges))
	for _, edge := range p.Recordings.Edges {
		names = append(names, edge.Node.Name)
	}

	return names
}

// texts は、録画ごとに、当たった字幕の文を返す。
func (p *captionMatchPage) texts() map[string][]string {
	out := map[string][]string{}
	for _, edge := range p.Recordings.Edges {
		texts := make([]string, 0, len(edge.CaptionMatches))
		for _, m := range edge.CaptionMatches {
			texts = append(texts, m.Text)
		}
		out[edge.Node.Name] = texts
	}

	return out
}

type captionKeywordVar struct {
	Text          string `json:"text"`
	Regexp        bool   `json:"regexp"`
	CaseSensitive bool   `json:"caseSensitive"`
}

type testCue struct {
	StartMs int64  `json:"startMs"`
	EndMs   int64  `json:"endMs"`
	Text    string `json:"text"`
}

const (
	varCaptionKeywords = "captionKeywords"
	captionHarbor      = "港の朝"
	captionLighthouse  = "灯台の夜"
	captionNone        = "字幕のない録画"
	captionStale       = "古い gram の録画"
	captionRewritten   = "書き直した字幕の録画"
	cueShip            = "ＮＨＫの船が港に着きました"
	cueGull            = "カモメが鳴いています"
	cueLight           = "灯台の光が見えます"
	cuePreview         = "第12話の予告です"
)

// addAutoCaptions は、録画 globalID に自動生成の字幕 cues を書く。fresh なら、字幕を書くときと同じく gram も書き、
// そうでなければ、カラムを知らない古いバイナリが書いた字幕と同じく gram を書かない。
func (f *fixture) addAutoCaptions(t *testing.T, globalID string, cues []testCue, fresh bool) {
	t.Helper()

	f.addAutoCaptionsWithGrams(t, globalID, cues, fresh, nil)
}

// addAutoCaptionsWithGrams は、addAutoCaptions と同じく字幕を書く。staleGrams を渡すと、古いバイナリが字幕を書き直す前の、
// 前の字幕から作った gram が残っている字幕にする。
func (f *fixture) addAutoCaptionsWithGrams(t *testing.T, globalID string, cues []testCue, fresh bool, staleGrams []string) {
	t.Helper()

	_, rawID, err := graph.ParseGlobalID(globalID)
	require.NoError(t, err)
	data, err := json.Marshal(cues)
	require.NoError(t, err)
	var grams []string
	var gramsAt *time.Time
	if fresh {
		texts := make([]string, 0, len(cues))
		for _, c := range cues {
			texts = append(texts, domain.Normalize(c.Text))
		}
		grams, gramsAt = match.TextGrams(texts), new(testNow())
	}
	if staleGrams != nil {
		grams, gramsAt = staleGrams, new(testNow().Add(-time.Hour))
	}
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_auto_captions
		(recording_id, model, generator_version, generated_at, cues, search_grams, search_grams_generated_at)
		VALUES ($1, 'ggml-test.bin', 1, $2, $3, $4, $5)`, rawID, testNow(), data, grams, gramsAt)
	require.NoError(t, err)
}

func (f *fixture) captionMatches(t *testing.T, first int, after *string, filter map[string]any) *captionMatchPage {
	t.Helper()

	var page captionMatchPage
	require.Empty(t, f.query(t, listRecordingCaptionMatches, map[string]any{varFirst: first, varAfter: after, varFilter: filter}, &page))

	return &page
}

// TestRecordingsByCaptionKeywords は、録画を自動生成の字幕の文で絞り、当たった字幕を返すことを確認する (#2214)。
func TestRecordingsByCaptionKeywords(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	// 新しい順に、古い gram の録画、字幕のない録画、灯台の夜、港の朝、書き直した字幕の録画。
	harbor := f.addRecording(t, dir, captionHarbor, "completed", 4*time.Hour)
	lighthouse := f.addRecording(t, dir, captionLighthouse, "completed", 3*time.Hour)
	f.addRecording(t, dir, captionNone, "completed", 2*time.Hour)
	stale := f.addRecording(t, dir, captionStale, "completed", time.Hour)
	f.addAutoCaptions(t, harbor, []testCue{
		{StartMs: 1000, EndMs: 2500, Text: cueShip},
		{StartMs: 3000, EndMs: 4000, Text: cueGull},
	}, true)
	f.addAutoCaptions(t, lighthouse, []testCue{
		{StartMs: 5000, EndMs: 6000, Text: cueLight},
		{StartMs: 7000, EndMs: 8000, Text: cuePreview},
	}, true)
	f.addAutoCaptions(t, stale, []testCue{{StartMs: 0, EndMs: 1000, Text: "港の灯台"}}, false)
	// 古いバイナリが字幕を書き直し、前の字幕の gram (「霧」) が残っている。
	rewritten := f.addRecording(t, dir, captionRewritten, "completed", 5*time.Hour)
	f.addAutoCaptionsWithGrams(t, rewritten, []testCue{{StartMs: 0, EndMs: 1000, Text: "汽笛が聞こえる"}}, false, []string{"霧"})

	literal := func(text string) captionKeywordVar {
		return captionKeywordVar{Text: text, Regexp: false, CaseSensitive: false}
	}
	tests := []struct {
		name   string
		filter map[string]any
		want   map[string][]string
	}{
		{
			// 全角の英字と、大文字と小文字は、番組の検索と同じくそろえる。
			name:   "a literal keyword",
			filter: map[string]any{varCaptionKeywords: []captionKeywordVar{literal("nhkの船")}},
			want:   map[string][]string{captionHarbor: {cueShip}},
		},
		{
			name:   "case sensitive",
			filter: map[string]any{varCaptionKeywords: []captionKeywordVar{{Text: "nhkの船", Regexp: false, CaseSensitive: true}}},
			want:   map[string][]string{},
		},
		{
			name:   "all of the keywords in different captions",
			filter: map[string]any{varCaptionKeywords: []captionKeywordVar{literal("船"), literal("カモメ")}},
			want:   map[string][]string{captionHarbor: {cueShip, cueGull}},
		},
		{
			name:   "one of the keywords is missing",
			filter: map[string]any{varCaptionKeywords: []captionKeywordVar{literal("船"), literal("灯台")}},
			want:   map[string][]string{},
		},
		{
			name: "any of the keywords",
			filter: map[string]any{
				varCaptionKeywords: []captionKeywordVar{literal("カモメ"), literal("予告")}, "captionKeywordMatch": "ANY",
			},
			want: map[string][]string{captionLighthouse: {cuePreview}, captionHarbor: {cueGull}},
		},
		{
			name:   "a regular expression",
			filter: map[string]any{varCaptionKeywords: []captionKeywordVar{{Text: `第\d+話`, Regexp: true, CaseSensitive: false}}},
			want:   map[string][]string{captionLighthouse: {cuePreview}},
		},
		{
			// 必ず含む文字が決まらないので、gram では絞らず、字幕のある録画をすべて照らす。
			name:   "a regular expression without fixed characters",
			filter: map[string]any{varCaptionKeywords: []captionKeywordVar{{Text: `\d\d`, Regexp: true, CaseSensitive: false}}},
			want:   map[string][]string{captionLighthouse: {cuePreview}},
		},
		{
			// gram を書いていない字幕も、候補に残して照らす。
			name:   "captions without the search grams",
			filter: map[string]any{varCaptionKeywords: []captionKeywordVar{literal("灯台")}},
			want:   map[string][]string{captionStale: {"港の灯台"}, captionLighthouse: {cueLight}},
		},
		{
			name:   "captions rewritten after the search grams",
			filter: map[string]any{varCaptionKeywords: []captionKeywordVar{literal("汽笛")}},
			want:   map[string][]string{captionRewritten: {"汽笛が聞こえる"}},
		},
		{
			name: "with the name keywords",
			filter: map[string]any{
				varCaptionKeywords: []captionKeywordVar{literal("灯台")},
				varKeywords:        []keywordVar{{Text: "夜", Regexp: false, CaseSensitive: false, Fields: []string{fieldName}}},
			},
			want: map[string][]string{captionLighthouse: {cueLight}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, f.captionMatches(t, 10, nil, tt.filter).texts())
		})
	}

	t.Run("returns the time of the captions", func(t *testing.T) {
		t.Parallel()

		page := f.captionMatches(t, 10, nil, map[string]any{varCaptionKeywords: []captionKeywordVar{literal("カモメ")}})
		require.Len(t, page.Recordings.Edges, 1)
		edge := page.Recordings.Edges[0]
		require.Len(t, edge.CaptionMatches, 1)
		assert.Equal(t, "AUTO", edge.CaptionMatches[0].Source)
		assert.True(t, edge.Node.RecordedFrom.Add(3*time.Second).Equal(edge.CaptionMatches[0].From))
		assert.True(t, edge.Node.RecordedFrom.Add(4*time.Second).Equal(edge.CaptionMatches[0].To))
	})

	t.Run("pages through the matched recordings", func(t *testing.T) {
		t.Parallel()

		filter := map[string]any{varCaptionKeywords: []captionKeywordVar{literal("灯台")}}
		page := f.captionMatches(t, 1, nil, filter)
		assert.Equal(t, []string{captionStale}, page.names())
		assert.True(t, page.Recordings.PageInfo.HasNextPage)
		next := f.captionMatches(t, 1, page.Recordings.PageInfo.EndCursor, filter)
		assert.Equal(t, []string{captionLighthouse}, next.names())
		assert.False(t, next.Recordings.PageInfo.HasNextPage)
	})

	t.Run("pages through the matched recordings from the oldest", func(t *testing.T) {
		t.Parallel()

		vars := map[string]any{varFirst: 1, varFilter: map[string]any{varCaptionKeywords: []captionKeywordVar{literal("灯台")}}, "order": orderOldestFirst}
		var page captionMatchPage
		require.Empty(t, f.query(t, listRecordingCaptionMatchesInOrder, vars, &page))
		assert.Equal(t, []string{captionLighthouse}, page.names())
		assert.True(t, page.Recordings.PageInfo.HasNextPage)
		vars[varAfter] = page.Recordings.PageInfo.EndCursor
		var next captionMatchPage
		require.Empty(t, f.query(t, listRecordingCaptionMatchesInOrder, vars, &next))
		assert.Equal(t, []string{captionStale}, next.names())
		assert.False(t, next.Recordings.PageInfo.HasNextPage)
	})

	t.Run("returns no captions without the caption keywords", func(t *testing.T) {
		t.Parallel()

		page := f.captionMatches(t, 10, nil, nil)
		require.Len(t, page.Recordings.Edges, 5)
		for _, edge := range page.Recordings.Edges {
			assert.Empty(t, edge.CaptionMatches)
			assert.NotNil(t, edge.CaptionMatches)
		}
	})

	t.Run("rejects an invalid regular expression", func(t *testing.T) {
		t.Parallel()

		rows := []captionKeywordVar{
			{Text: "(", Regexp: true, CaseSensitive: false},
			{Text: "a", Regexp: true, CaseSensitive: false},
			{Text: oversizedPattern, Regexp: true, CaseSensitive: false},
		}
		filter := map[string]any{varCaptionKeywords: rows}
		got := f.query(t, listRecordingCaptionMatches, map[string]any{varFirst: 10, varFilter: filter}, nil)
		assert.Equal(t, []string{codeBadUserInput + ":captionKeywords[0]:captionKeywords[2]"}, got)
	})
}

// TestRecordingCaptionMatchesAreLimited は、録画 1 つについて返す当たった字幕を、始まりの順に 20 件までにすることを確認する (#2214)。
func TestRecordingCaptionMatchesAreLimited(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	recording := f.addRecording(t, dir, captionHarbor, "completed", time.Hour)
	cues := make([]testCue, 0, 25)
	for i := range 25 {
		cues = append(cues, testCue{StartMs: int64(i) * 1000, EndMs: int64(i)*1000 + 500, Text: fmt.Sprintf("カモメ %d", i)})
	}
	f.addAutoCaptions(t, recording, cues, true)

	page := f.captionMatches(t, 10, nil, map[string]any{varCaptionKeywords: []captionKeywordVar{{Text: "カモメ", Regexp: false, CaseSensitive: false}}})
	texts := page.texts()[captionHarbor]
	require.Len(t, texts, 20)
	assert.Equal(t, "カモメ 0", texts[0])
	assert.Equal(t, "カモメ 19", texts[19])
}

// addARIBCaptions は、録画 globalID に、取り出しのジョブと同じく、ARIB 字幕の文 cues と gram を書く。
func (f *fixture) addARIBCaptions(t *testing.T, globalID string, cues []testCue) {
	t.Helper()

	_, rawID, err := graph.ParseGlobalID(globalID)
	require.NoError(t, err)
	data, err := json.Marshal(cues)
	require.NoError(t, err)
	texts := make([]string, 0, len(cues))
	for _, c := range cues {
		texts = append(texts, domain.Normalize(c.Text))
	}
	_, err = f.pool.Exec(t.Context(), `INSERT INTO recording_arib_captions (recording_id, extractor_version, extracted_at, cues, search_grams)
		VALUES ($1, 1, $2, $3, $4)`, rawID, testNow(), data, match.TextGrams(texts))
	require.NoError(t, err)
}

// captionSources は、録画ごとに、当たった字幕の種類と文を返す。
func (p *captionMatchPage) captionSources() map[string][]string {
	out := map[string][]string{}
	for _, edge := range p.Recordings.Edges {
		found := make([]string, 0, len(edge.CaptionMatches))
		for _, m := range edge.CaptionMatches {
			found = append(found, m.Source+":"+m.Text)
		}
		out[edge.Node.Name] = found
	}

	return out
}

// TestRecordingsByARIBCaptionKeywords は、録画を ARIB 字幕の文でも絞り、字幕の種類ごとに照らすことを確認する (#2217)。
func TestRecordingsByARIBCaptionKeywords(t *testing.T) {
	t.Parallel()

	const (
		aribOnly  = "ARIB 字幕だけの録画"
		bothKinds = "両方の字幕がある録画"
		cueBridge = "橋を渡ります"
		cueRiver  = "川が流れています"
		// cueOnBridge は、ARIB 字幕だけにある、「橋」を含む字幕。
		cueOnBridge = "橋の上から"
	)
	f, dir := newRecordingFixture(t)
	only := f.addRecording(t, dir, aribOnly, "completed", 2*time.Hour)
	both := f.addRecording(t, dir, bothKinds, "completed", time.Hour)
	f.addARIBCaptions(t, only, []testCue{{StartMs: 2000, EndMs: 4000, Text: cueBridge}})
	f.addAutoCaptions(t, both, []testCue{{StartMs: 5000, EndMs: 6000, Text: cueBridge}}, true)
	f.addARIBCaptions(t, both, []testCue{
		{StartMs: 1000, EndMs: 3000, Text: cueOnBridge},
		{StartMs: 8000, EndMs: 9000, Text: cueRiver},
	})

	literal := func(text string) captionKeywordVar {
		return captionKeywordVar{Text: text, Regexp: false, CaseSensitive: false}
	}
	tests := []struct {
		name     string
		keywords []captionKeywordVar
		want     map[string][]string
	}{
		{
			name:     "ARIB 字幕だけの録画も探せる",
			keywords: []captionKeywordVar{literal("渡ります")},
			want:     map[string][]string{bothKinds: {"AUTO:" + cueBridge}, aribOnly: {"ARIB:" + cueBridge}},
		},
		{
			name:     "必ず含む文字が決まらない正規表現でも、両方の種類の字幕を探す",
			keywords: []captionKeywordVar{{Text: "(渡|流)", Regexp: true, CaseSensitive: false}},
			want:     map[string][]string{bothKinds: {"AUTO:" + cueBridge, "ARIB:" + cueRiver}, aribOnly: {"ARIB:" + cueBridge}},
		},
		{
			name:     "両方の種類で一致したら、当たった字幕を始まりの順にまとめる",
			keywords: []captionKeywordVar{literal("橋")},
			want: map[string][]string{
				bothKinds: {"ARIB:" + cueOnBridge, "AUTO:" + cueBridge},
				aribOnly:  {"ARIB:" + cueBridge},
			},
		},
		{
			// 「渡ります」は自動生成の字幕に、「川」は ARIB 字幕にしかない。
			name:     "種類にまたがるキーワードには一致しない",
			keywords: []captionKeywordVar{literal("渡ります"), literal("川")},
			want:     map[string][]string{},
		},
		{
			// ARIB 字幕は「橋」と「川」の両方に一致するが、自動生成の字幕は「橋」にしか一致しないので、自動生成の字幕は返さない。
			name:     "一致しなかった種類の字幕は返さない",
			keywords: []captionKeywordVar{literal("橋"), literal("川")},
			want:     map[string][]string{bothKinds: {"ARIB:" + cueOnBridge, "ARIB:" + cueRiver}},
		},
		{
			name:     "同じ種類の別々の字幕にあれば一致する",
			keywords: []captionKeywordVar{literal("橋の上"), literal("川")},
			want:     map[string][]string{bothKinds: {"ARIB:" + cueOnBridge, "ARIB:" + cueRiver}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			page := f.captionMatches(t, 10, nil, map[string]any{varCaptionKeywords: tt.keywords})
			assert.Equal(t, tt.want, page.captionSources())
		})
	}

	t.Run("pages through the recordings matched by the ARIB captions from the oldest", func(t *testing.T) {
		t.Parallel()

		vars := map[string]any{varFirst: 1, varFilter: map[string]any{varCaptionKeywords: []captionKeywordVar{literal("渡ります")}}, "order": orderOldestFirst}
		var page captionMatchPage
		require.Empty(t, f.query(t, listRecordingCaptionMatchesInOrder, vars, &page))
		assert.Equal(t, map[string][]string{aribOnly: {"ARIB:" + cueBridge}}, page.captionSources())
		assert.True(t, page.Recordings.PageInfo.HasNextPage)
	})

	t.Run("returns the time of the ARIB captions", func(t *testing.T) {
		t.Parallel()

		page := f.captionMatches(t, 10, nil, map[string]any{varCaptionKeywords: []captionKeywordVar{literal("川")}})
		require.Len(t, page.Recordings.Edges, 1)
		edge := page.Recordings.Edges[0]
		require.Len(t, edge.CaptionMatches, 1)
		assert.True(t, edge.Node.RecordedFrom.Add(8*time.Second).Equal(edge.CaptionMatches[0].From))
		assert.True(t, edge.Node.RecordedFrom.Add(9*time.Second).Equal(edge.CaptionMatches[0].To))
	})
}

// TestRecordingCaptionMatchesAreLimitedAcrossSources は、両方の種類で一致したときも、当たった字幕を種類をまとめて始まりの順に
// 20 件までにすることを確認する (#2217)。
func TestRecordingCaptionMatchesAreLimitedAcrossSources(t *testing.T) {
	t.Parallel()

	f, dir := newRecordingFixture(t)
	recording := f.addRecording(t, dir, captionHarbor, "completed", time.Hour)
	auto := make([]testCue, 0, 15)
	arib := make([]testCue, 0, 15)
	for i := range 15 {
		// 自動生成の字幕は偶数秒、ARIB 字幕は奇数秒に置き、交互に並ぶようにする。
		auto = append(auto, testCue{StartMs: int64(2*i) * 1000, EndMs: int64(2*i)*1000 + 500, Text: fmt.Sprintf("カモメ A%d", i)})
		arib = append(arib, testCue{StartMs: int64(2*i+1) * 1000, EndMs: int64(2*i+1)*1000 + 500, Text: fmt.Sprintf("カモメ B%d", i)})
	}
	f.addAutoCaptions(t, recording, auto, true)
	f.addARIBCaptions(t, recording, arib)

	page := f.captionMatches(t, 10, nil, map[string]any{varCaptionKeywords: []captionKeywordVar{{Text: "カモメ", Regexp: false, CaseSensitive: false}}})
	found := page.captionSources()[captionHarbor]
	require.Len(t, found, 20)
	assert.Equal(t, []string{"AUTO:カモメ A0", "ARIB:カモメ B0", "AUTO:カモメ A1"}, found[:3])
	assert.Equal(t, "ARIB:カモメ B9", found[19])
}
