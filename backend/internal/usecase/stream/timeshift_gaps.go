package stream

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
)

// KeptGaps は、サービスのバッファの途切れた区間 gaps (始まりの順) のそれぞれについて、配信が再生の時間に残している長さを、
// gaps と同じ順に返す (#3417)。録画の KeptGaps と同じく、残した途切れは区間の長さ、除いた途切れは 0 にする。
// バッファの途切れは、いつもチャンクの間にあるので、手前と後のチャンクのインデックスだけを読んで決める。
// 残りうるほど短い途切れがなければ、何も読まない。
func (s *TimeshiftSource) KeptGaps(ctx context.Context, serviceID int64, gaps []Gap) ([]time.Duration, error) {
	kept := make([]time.Duration, len(gaps))
	first := slices.IndexFunc(gaps, func(gap Gap) bool { return mayKeep(&gap, gap.From) })
	if first < 0 {
		return kept, nil
	}
	// 途切れの始まりちょうどに終わったチャンクも読むので、DB の時刻の最小の単位である 1 マイクロ秒だけ前から読む。
	chunks, err := sqlc.New(s.db).ListTimeshiftChunksSince(ctx, sqlc.ListTimeshiftChunksSinceParams{
		ServiceID: serviceID, Since: gaps[first].From.Add(-time.Microsecond),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list the timeshift chunks: %w", err)
	}
	for i := first; i < len(gaps); i++ {
		gap := &gaps[i]
		if !mayKeep(gap, gap.From) {
			continue
		}
		prev := slices.IndexFunc(chunks, func(chunk sqlc.ListTimeshiftChunksSinceRow) bool {
			return chunk.EndedAt != nil && chunk.EndedAt.Equal(gap.From)
		})
		next := slices.IndexFunc(chunks, func(chunk sqlc.ListTimeshiftChunksSinceRow) bool { return chunk.StartedAt.Equal(gap.To) })
		// 番組の終わりまでや、今までの途切れには、後のチャンクがない。
		if prev < 0 || next < 0 {
			continue
		}
		chained, err := s.chained(chunks[prev].ID, chunks[next].ID)
		if err != nil {
			return nil, err
		}
		if chained {
			kept[i] = gap.To.Sub(gap.From)
		}
	}

	return kept, nil
}

// ErrTimeshiftIndex は、チャンクのインデックスを読めなかったことを表す。
var ErrTimeshiftIndex = errors.New("failed to read the index of the timeshift chunk")

// KeepsGapsAround は、startedAt から endedAt まで録ったチャンク chunkID の、手前と後の途切れを、配信が再生の時間に残しているかどうかを返す。
// 途切れていないか、隣のチャンクがなければ false。チャンクを破棄するときに、破棄した後の位置を求めるために記録する (#3417)。
// インデックスを読めなければ、読めた側の結果と、ErrTimeshiftIndex を返す。
func (s *TimeshiftSource) KeepsGapsAround(ctx context.Context, serviceID int64, chunkID uuid.UUID, startedAt, endedAt time.Time) (bool, bool, error) {
	// 途切れの長さがちょうど ts.MaxKeyframeInterval の隣のチャンクも読むので、DB の時刻の最小の単位である 1 マイクロ秒だけ広げる。
	reach := ts.MaxKeyframeInterval + time.Microsecond
	chunks, err := sqlc.New(s.db).ListTimeshiftChunksBetween(ctx, sqlc.ListTimeshiftChunksBetweenParams{
		ServiceID: serviceID, FromAt: startedAt.Add(-reach), ToAt: endedAt.Add(reach),
	})
	if err != nil {
		return false, false, fmt.Errorf("failed to list the timeshift chunks: %w", err)
	}
	prev, next := neighbors(chunks, chunkID, startedAt, endedAt)
	// 片方のインデックスを読めなくても、もう片方の途切れは確認する。
	before, after := false, false
	var beforeErr, afterErr error
	if prev != nil && mayKeep(&Gap{From: *prev.EndedAt, To: startedAt}, *prev.EndedAt) {
		before, beforeErr = s.chained(prev.ID, chunkID)
	}
	if next != nil && mayKeep(&Gap{From: endedAt, To: next.StartedAt}, endedAt) {
		after, afterErr = s.chained(chunkID, next.ID)
	}

	return before, after, errors.Join(beforeErr, afterErr)
}

// neighbors は、startedAt から endedAt まで録ったチャンク chunkID と途切れを挟む、手前と後の最も近いチャンクを、chunks (始まりの順) から返す。
// チャンクの端をまたいで録っているチャンクがあれば、その側は途切れていないので nil にする。
func neighbors(chunks []sqlc.ListTimeshiftChunksBetweenRow, chunkID uuid.UUID, startedAt, endedAt time.Time) (*sqlc.ListTimeshiftChunksBetweenRow, *sqlc.ListTimeshiftChunksBetweenRow) {
	var prev, next *sqlc.ListTimeshiftChunksBetweenRow
	coversStart, coversEnd := false, false
	for i := range chunks {
		chunk := &chunks[i]
		switch {
		case chunk.ID == chunkID:
		case chunk.EndedAt != nil && !chunk.EndedAt.After(startedAt):
			if prev == nil || chunk.EndedAt.After(*prev.EndedAt) {
				prev = chunk
			}
		case !chunk.StartedAt.Before(endedAt):
			if next == nil {
				next = chunk
			}
		default:
			coversStart = coversStart || chunk.StartedAt.Before(startedAt)
			coversEnd = coversEnd || chunk.EndedAt == nil || chunk.EndedAt.After(endedAt)
		}
	}
	if coversStart {
		prev = nil
	}
	if coversEnd {
		next = nil
	}

	return prev, next
}

// chained は、チャンク prev の最後の I フレームと、チャンク next の最初の I フレームを、配信がつながっているとみなすかどうかを返す。
func (s *TimeshiftSource) chained(prev, next uuid.UUID) (bool, error) {
	before, err := s.streamer.readIndex(kago.IndexLocation(prev))
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrTimeshiftIndex, err)
	}
	after, err := s.streamer.readIndex(kago.IndexLocation(next))
	if err != nil {
		return false, fmt.Errorf("%w: %w", ErrTimeshiftIndex, err)
	}

	return chainedIndexes(before, after), nil
}

// chainedIndexes は、続くチャンクのインデックス prev と next の間を、配信がつながっているとみなすかどうかを返す。
// walk と同じく、PTS の差が ts.MaxKeyframeInterval 以下なら、間の時間を再生の時間に残す。インデックスがなければ、残さない。
func chainedIndexes(prev, next []ts.IndexEntry) bool {
	if len(prev) == 0 || len(next) == 0 {
		return false
	}
	_, ok := chainedInterval(prev[len(prev)-1].PTS, next[0].PTS)

	return ok
}

// keptBetween は、続くチャンク prev と next の間の途切れを、配信が再生の時間に残しているかどうかを返す。prev は書き終えたチャンクに限る。
func keptBetween(prev, next *segment) bool {
	return mayKeep(&Gap{From: *prev.endedAt, To: next.startedAt}, *prev.endedAt) && chainedIndexes(prev.index, next.index)
}
