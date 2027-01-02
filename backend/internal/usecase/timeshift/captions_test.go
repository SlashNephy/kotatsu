package timeshift_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
)

// wordOrange と wordKotatsu は、テストで探す語。
const (
	wordOrange  = "みかん"
	wordKotatsu = "こたつ"
)

// TestMatchCaptions は、バッファの番組と、チャンクから取り出した字幕を結びつけ、番組を単位にキーワードを照らすことを確認する (設計書 5.7、#3277)。
func TestMatchCaptions(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	at := func(minutes float64) time.Time { return base.Add(time.Duration(minutes * float64(time.Minute))) }
	program := func(name string, from float64, to *time.Time) *timeshift.PlayableProgram {
		return &timeshift.PlayableProgram{
			EventID: 1, Name: name, StartedAt: at(from), EndedAt: to, PlayableFrom: at(from), Gaps: []timeshift.Gap{}, FromStart: true, Promoting: false,
		}
	}
	caption := func(minutes float64, text string) timeshift.Caption {
		return timeshift.Caption{From: at(minutes), To: at(minutes + 0.05), Text: text}
	}
	first, second := program("前", 0, new(at(30))), program("後", 30, nil)
	// 先頭のチャンクを破棄した番組。
	trimmed := program("前", 0, new(at(30)))
	trimmed.PlayableFrom = at(10)
	all, either := match.KeywordMatchAll, match.KeywordMatchAny

	type hit struct {
		program string
		texts   []string
	}
	tests := []struct {
		name     string
		keywords []string
		match    match.KeywordMatch
		programs []*timeshift.PlayableProgram
		captions []timeshift.Caption
		want     []hit
	}{
		{name: "字幕がない", keywords: []string{wordOrange}, match: all, programs: []*timeshift.PlayableProgram{first}, captions: []timeshift.Caption{}, want: []hit{}},
		{name: "番組がない", keywords: []string{wordOrange}, match: all, programs: []*timeshift.PlayableProgram{}, captions: []timeshift.Caption{caption(1, wordOrange)}, want: []hit{}},
		{
			name: "一致した番組だけを、当たった字幕と返す", keywords: []string{wordOrange}, match: all, programs: []*timeshift.PlayableProgram{first, second},
			captions: []timeshift.Caption{caption(1, wordKotatsu), caption(2, "みかんです"), caption(31, wordKotatsu)}, want: []hit{{program: "前", texts: []string{"みかんです"}}},
		},
		{
			name: "新しい番組を先に返す", keywords: []string{wordOrange}, match: all, programs: []*timeshift.PlayableProgram{first, second},
			captions: []timeshift.Caption{caption(1, "みかん1"), caption(31, "みかん2")},
			want:     []hit{{program: "後", texts: []string{"みかん2"}}, {program: "前", texts: []string{"みかん1"}}},
		},
		{
			name: "番組の替わり目ちょうどの字幕は、次の番組のもの", keywords: []string{wordOrange}, match: all, programs: []*timeshift.PlayableProgram{first, second},
			captions: []timeshift.Caption{caption(30, wordOrange)}, want: []hit{{program: "後", texts: []string{wordOrange}}},
		},
		{
			name: "すべてに一致は、別のチャンクの字幕でも同じ番組ならよい", keywords: []string{wordOrange, wordKotatsu}, match: all, programs: []*timeshift.PlayableProgram{first},
			captions: []timeshift.Caption{caption(1, wordOrange), caption(20, wordKotatsu)}, want: []hit{{program: "前", texts: []string{wordOrange, wordKotatsu}}},
		},
		{
			name: "すべてに一致は、別の番組の字幕では満たさない", keywords: []string{wordOrange, wordKotatsu}, match: all, programs: []*timeshift.PlayableProgram{first, second},
			captions: []timeshift.Caption{caption(1, wordOrange), caption(31, wordKotatsu)}, want: []hit{},
		},
		{
			name: "いずれかに一致", keywords: []string{wordOrange, wordKotatsu}, match: either, programs: []*timeshift.PlayableProgram{first, second},
			captions: []timeshift.Caption{caption(1, wordOrange), caption(31, wordKotatsu)},
			want:     []hit{{program: "後", texts: []string{wordKotatsu}}, {program: "前", texts: []string{wordOrange}}},
		},
		{
			name: "再生できる範囲より前の字幕は照らさない", keywords: []string{wordOrange}, match: all, programs: []*timeshift.PlayableProgram{trimmed},
			captions: []timeshift.Caption{caption(9, "みかん1"), caption(10, "みかん2")}, want: []hit{{program: "前", texts: []string{"みかん2"}}},
		},
		{
			name: "記録のない時間の字幕は返さない", keywords: []string{wordOrange}, match: all, programs: []*timeshift.PlayableProgram{second},
			captions: []timeshift.Caption{caption(1, wordOrange)}, want: []hit{},
		},
		{
			name: "正規化して照らす", keywords: []string{"ミカン"}, match: all, programs: []*timeshift.PlayableProgram{first},
			captions: []timeshift.Caption{caption(1, "ﾐｶﾝ")}, want: []hit{{program: "前", texts: []string{"ﾐｶﾝ"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			keywords := make([]*match.TextKeyword, 0, len(tt.keywords))
			for _, text := range tt.keywords {
				keywords = append(keywords, &match.TextKeyword{Text: text, Regexp: false, CaseSensitive: false})
			}
			matcher, err := match.CompileText(keywords, tt.match)
			require.NoError(t, err)
			results, err := timeshift.MatchCaptions(t.Context(), matcher, 1, tt.programs, tt.captions)
			require.NoError(t, err)
			got := []hit{}
			for _, result := range results {
				texts := []string{}
				for _, m := range result.Matches {
					texts = append(texts, m.Text)
				}
				got = append(got, hit{program: result.Program.Name, texts: texts})
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestMatchCaptionsLimit は、番組ごとに返す字幕を、始まりの順に 20 件までにすることを確認する。
func TestMatchCaptionsLimit(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	program := &timeshift.PlayableProgram{
		EventID: 1, Name: "", StartedAt: base, EndedAt: nil, PlayableFrom: base, Gaps: []timeshift.Gap{}, FromStart: true, Promoting: false,
	}
	captions := make([]timeshift.Caption, 0, 21)
	for i := range 21 {
		captions = append(captions, timeshift.Caption{From: base.Add(time.Duration(i) * time.Second), To: base.Add(time.Duration(i+1) * time.Second), Text: wordOrange})
	}
	matcher, err := match.CompileText([]*match.TextKeyword{{Text: wordOrange, Regexp: false, CaseSensitive: false}}, match.KeywordMatchAll)
	require.NoError(t, err)
	got, err := timeshift.MatchCaptions(t.Context(), matcher, 1, []*timeshift.PlayableProgram{program}, captions)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, captions[:20], got[0].Matches)
}

// TestMatchCaptionsCanceled は、検索の時間の上限を過ぎたら、残りの番組を照らさずにエラーを返すことを確認する。
func TestMatchCaptionsCanceled(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	program := &timeshift.PlayableProgram{
		EventID: 1, Name: "", StartedAt: base, EndedAt: nil, PlayableFrom: base, Gaps: []timeshift.Gap{}, FromStart: true, Promoting: false,
	}
	matcher, err := match.CompileText([]*match.TextKeyword{{Text: wordOrange, Regexp: false, CaseSensitive: false}}, match.KeywordMatchAll)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = timeshift.MatchCaptions(ctx, matcher, 1, []*timeshift.PlayableProgram{program}, []timeshift.Caption{{From: base, To: base.Add(time.Second), Text: wordOrange}})
	require.ErrorIs(t, err, context.Canceled)
}
