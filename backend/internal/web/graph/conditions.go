package graph

import (
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// toConditions は、GraphQL の番組の条件を、照合の条件にする。条件の検証は match が行う。
func toConditions(in *model.ProgramConditionsInput) (*match.Conditions, error) {
	services, err := parseServiceGlobalIDs(in.Services)
	if err != nil {
		return nil, err
	}
	excludeServices, err := parseServiceGlobalIDs(in.ExcludeServices)
	if err != nil {
		return nil, err
	}

	conditions := &match.Conditions{
		Keywords:           toKeywords(in.Keywords),
		KeywordMatch:       in.KeywordMatch,
		ExcludeKeywords:    toKeywords(in.ExcludeKeywords),
		ChannelTypes:       nonNil(in.ChannelTypes),
		ServiceIDs:         services,
		ExcludeServiceIDs:  excludeServices,
		Genres:             toGenres(in.Genres),
		ExcludeGenres:      toGenres(in.ExcludeGenres),
		TimeRanges:         toTimeRanges(in.TimeRanges),
		MinDurationSeconds: in.MinDurationSeconds,
		MaxDurationSeconds: in.MaxDurationSeconds,
		FreeOnly:           in.FreeOnly != nil && *in.FreeOnly,
		Marks:              nonNil(in.Marks),
		ExcludeMarks:       nonNil(in.ExcludeMarks),
	}
	// 誤りはそのまま返す。BAD_USER_INPUT にするのは、エラーの表し方 (domainError) が決める。
	// キーワードの行の誤り (#2545) を、extensions に入れるため。
	if err := conditions.ValidateInput(); err != nil {
		return nil, err
	}

	return conditions, nil
}

// parseServiceGlobalIDs は、サービスのグローバル ID の並びを、Mirakurun のサービス ID の並びにする。
func parseServiceGlobalIDs(globalIDs []string) ([]int64, error) {
	ids := make([]int64, 0, len(globalIDs))
	for _, globalID := range globalIDs {
		id, err := parseServiceGlobalID(globalID)
		if err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}

	return ids, nil
}

// keywordMatchOf は、保存した条件の照合のしかたを返す。項目を足す前に保存した条件では空なので、すべてに一致するとみなす。
func keywordMatchOf(in match.KeywordMatch) match.KeywordMatch {
	if in == "" {
		return match.KeywordMatchAll
	}

	return in
}

func toKeywords(in []*model.KeywordInput) []*match.Keyword {
	keywords := make([]*match.Keyword, 0, len(in))
	for _, k := range in {
		keywords = append(keywords, &match.Keyword{Text: k.Text, Regexp: k.Regexp, CaseSensitive: k.CaseSensitive, Fields: nonNil(k.Fields)})
	}

	return keywords
}

func toGenres(in []*model.GenreInput) []*match.Genre {
	genres := make([]*match.Genre, 0, len(in))
	for _, g := range in {
		genres = append(genres, &match.Genre{Lv1: g.Lv1, Lv2: g.Lv2})
	}

	return genres
}

func toTimeRanges(in []*model.TimeRangeInput) []*match.TimeRange {
	ranges := make([]*match.TimeRange, 0, len(in))
	for _, r := range in {
		ranges = append(ranges, &match.TimeRange{Weekdays: nonNil(r.Weekdays), StartMinute: r.StartMinute, DurationMinutes: r.DurationMinutes})
	}

	return ranges
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}

	return s
}
