package timeshift

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/match"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/aribcaption"
)

const (
	// captionMatchLimit は、番組 1 つについて返す、当たった字幕の数の上限 (付録 A)。録画の字幕の検索と同じ値にする。
	captionMatchLimit = 20
	// CaptionResultLimit は、字幕の文で探したときに返す番組の数の上限 (付録 A)。
	CaptionResultLimit = 100
)

// Caption は、バッファに出た ARIB 字幕 1 つ。From と To は、放送の時刻。
type Caption struct {
	From time.Time
	To   time.Time
	Text string
}

// CaptionResult は、字幕の文が一致した、バッファの番組 (#3277)。
type CaptionResult struct {
	ServiceID int64
	Program   *PlayableProgram
	// Matches は、どれかのキーワードを含む字幕。始まりの順に captionMatchLimit 件まで。
	Matches []Caption
}

// ServiceIDs は、タイムシフトで録っているサービスの ID を、チャンネル種別の並び順、サービス ID の順に返す。視聴している間だけ録っているものも含む。
func ServiceIDs(ctx context.Context, db sqlc.DBTX) ([]int64, error) {
	ids, err := sqlc.New(db).ListTimeshiftServiceIDs(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list the timeshift services: %w", err)
	}

	return ids, nil
}

// SearchCaptions は、タイムシフトのバッファの番組を、ARIB 字幕の文で探し、始まりの新しい順に CaptionResultLimit 件まで返す (設計書 5.7、#3277)。
// serviceID が nil なら、タイムシフトで録っているすべてのサービスから探す。上限を超えて返さなかった番組があるかも返す。
func SearchCaptions(ctx context.Context, db sqlc.DBTX, matcher *match.TextMatcher, serviceID *int64, now time.Time) ([]*CaptionResult, bool, error) {
	chunks, err := aribcaption.TimeshiftCues(ctx, db, serviceID)
	if err != nil {
		return nil, false, err
	}
	captions := map[int64][]Caption{}
	for _, chunk := range chunks {
		for _, cue := range chunk.Cues {
			captions[chunk.ServiceID] = append(captions[chunk.ServiceID], Caption{From: chunk.StartedAt.Add(cue.Start), To: chunk.StartedAt.Add(cue.End), Text: cue.Text})
		}
	}
	results := []*CaptionResult{}
	for id, found := range captions {
		programs, err := PlayablePrograms(ctx, db, id, now)
		if err != nil {
			return nil, false, fmt.Errorf("service %d: %w", id, err)
		}
		matched, err := MatchCaptions(ctx, matcher, id, programs, found)
		if err != nil {
			return nil, false, fmt.Errorf("service %d: %w", id, err)
		}
		results = append(results, matched...)
	}
	slices.SortFunc(results, func(a, b *CaptionResult) int {
		if c := b.Program.StartedAt.Compare(a.Program.StartedAt); c != 0 {
			return c
		}

		return cmp.Compare(a.ServiceID, b.ServiceID)
	})
	if len(results) > CaptionResultLimit {
		return results[:CaptionResultLimit], true, nil
	}

	return results, false, nil
}

// MatchCaptions は、サービス serviceID の番組 programs のうち、字幕の文が matcher に一致するものを、始まりの新しい順に返す。
// programs も captions も、始まりの順に並べて渡す。キーワードは番組を単位に照らす。チャンクは一定の長さで区切っただけなので、単位にしない。
// 字幕は、始まりの時刻に放送していた番組のものとする。再生できる範囲の外の字幕は、押しても再生できないので照らさない。
// 照合は DB を読まないので、番組ごとに ctx を確認し、打ち切られていたらエラーを返す。
func MatchCaptions(ctx context.Context, matcher *match.TextMatcher, serviceID int64, programs []*PlayableProgram, captions []Caption) ([]*CaptionResult, error) {
	results := []*CaptionResult{}
	for _, program := range slices.Backward(programs) {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("canceled while matching the captions: %w", err)
		}
		texts, within := []string{}, []Caption{}
		for _, caption := range captions {
			if caption.From.Before(program.PlayableFrom) || (program.EndedAt != nil && !caption.From.Before(*program.EndedAt)) {
				continue
			}
			texts, within = append(texts, domain.Normalize(caption.Text)), append(within, caption)
		}
		if !matcher.Match(texts) {
			continue
		}
		matches := []Caption{}
		for i, text := range texts {
			if len(matches) == captionMatchLimit {
				break
			}
			if matcher.Contains(text) {
				matches = append(matches, within[i])
			}
		}
		results = append(results, &CaptionResult{ServiceID: serviceID, Program: program, Matches: matches})
	}

	return results, nil
}
