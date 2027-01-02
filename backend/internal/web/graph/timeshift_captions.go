package graph

import (
	"context"
	"errors"

	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// searchTimeshiftCaptions は、タイムシフトのバッファの番組を、字幕の文で探す (設計書 5.7、#3277)。
// バッファの番組と同じく、どのロールも探せる。この tenban にタイムシフトのディレクトリがなければ、再生できないので、空を返す。
// 照合は、録画の検索と同じ枠 (searchSlots) で数を抑え、searchTimeout を過ぎたら、条件を絞ってもらうエラーにする。
func (r *Resolver) searchTimeshiftCaptions(
	ctx context.Context, keywords []*model.CaptionKeywordInput, keywordMatch match.KeywordMatch, serviceGlobalID *string,
) (*model.TimeshiftCaptionSearch, error) {
	if _, err := viewer(ctx); err != nil {
		return nil, err
	}
	matcher, err := captionMatcher("keywords", keywords, keywordMatch)
	if err != nil {
		return nil, err
	}
	var serviceID *int64
	if serviceGlobalID != nil {
		id, err := parseServiceGlobalID(*serviceGlobalID)
		if err != nil {
			return nil, err
		}
		serviceID = &id
	}
	if !r.store.HasTimeshiftDir() {
		return &model.TimeshiftCaptionSearch{Results: []*model.TimeshiftCaptionResult{}, Truncated: false}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	release, err := r.acquireSearchSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	found, truncated, err := timeshift.SearchCaptions(ctx, r.db, matcher, serviceID, r.clock.Now())
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, NewError(CodeBadUserInput, "the search took too long; narrow down the conditions")
		}

		return nil, err
	}
	results := make([]*model.TimeshiftCaptionResult, 0, len(found))
	for _, result := range found {
		matches := make([]*model.TimeshiftCaptionMatch, 0, len(result.Matches))
		for _, m := range result.Matches {
			matches = append(matches, &model.TimeshiftCaptionMatch{From: m.From, To: m.To, Text: m.Text})
		}
		results = append(results, &model.TimeshiftCaptionResult{Program: toTimeshiftProgram(result.ServiceID, result.Program), Matches: matches})
	}

	return &model.TimeshiftCaptionSearch{Results: results, Truncated: truncated}, nil
}

// timeshiftServices は、字幕の文で探せるサービスとして、タイムシフトで録っているサービスを返す。
// timeshiftChannels と違って保持時間などの設定を含まないので、どのロールも読める。
func (r *Resolver) timeshiftServices(ctx context.Context) ([]*model.Service, error) {
	if _, err := viewer(ctx); err != nil {
		return nil, err
	}
	if !r.store.HasTimeshiftDir() {
		return []*model.Service{}, nil
	}
	ids, err := timeshift.ServiceIDs(ctx, r.db)
	if err != nil {
		return nil, err
	}

	return r.loadServices(ctx, ids)
}
