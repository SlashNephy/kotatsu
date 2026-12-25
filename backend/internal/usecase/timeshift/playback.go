package timeshift

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

const (
	// programNoticeLimit は、ストリームを開き直してから、放送中の番組に気づくまでの長さの上限 (付録 A)。EIT[p/f] は繰り返し送られるので、
	// 切れている間に替わった番組にも、開き直してから数秒遅れて気づく。
	programNoticeLimit = 10 * time.Second
	// shortBreak は、番組の境目で途切れても、番組の先頭を録れたとみなす長さの上限 (付録 A)。切れてすぐに開き直せたときの途切れを含む。
	shortBreak = 10 * time.Second
)

// Gap は、バッファの途切れた区間。チューナーを予約に渡したり、録り直すのを待ったりして、チャンクのない時間。
type Gap struct {
	From time.Time
	To   time.Time
}

// PlayableProgram は、バッファから再生できる番組 (設計書 7.2)。
type PlayableProgram struct {
	EventID int64
	// Name は、番組名。mikan が番組の始まりに気づいたときに番組表になければ空。
	Name string
	// StartedAt は、mikan が番組の始まりに気づいた時刻。EndedAt は、終わりに気づいた時刻で、放送中なら nil。
	StartedAt time.Time
	EndedAt   *time.Time
	// PlayableFrom は、再生できる範囲の始まり。番組の先頭のチャンクを破棄したか、録れていなかったら、StartedAt より後になる。
	PlayableFrom time.Time
	// Gaps は、PlayableFrom から番組の終わり (放送中なら今) までの、途切れた区間。始まりの順に並ぶ。
	// チャンクの間の穴と、最後のチャンクの終わりから番組の終わりまでの録れていない部分を含む。
	Gaps []Gap
	// FromStart は、番組の先頭から録れていて、頭から再生できるかどうか。先頭が shortBreak まで欠けていても、録れているとみなす。
	FromStart bool
	// Promoting は、番組を録画に昇格して、バッファから書き込んでいる途中かどうか (#1057)。
	Promoting bool
}

// PlayablePrograms は、サービスのバッファから再生できる番組を、始まりの順に返す。
// サービスをタイムシフトで録っていなければ、バッファは破棄を待つだけなので、空を返す。
func PlayablePrograms(ctx context.Context, db sqlc.DBTX, serviceID int64, now time.Time) ([]*PlayableProgram, error) {
	q := sqlc.New(db)
	exists, err := q.TimeshiftChannelExists(ctx, serviceID)
	if err != nil {
		return nil, fmt.Errorf("failed to check the timeshift channel: %w", err)
	}
	if !exists {
		return []*PlayableProgram{}, nil
	}
	programs, err := q.ListTimeshiftPrograms(ctx, serviceID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the timeshift programs: %w", err)
	}
	chunks, err := q.ListTimeshiftChunksSince(ctx, sqlc.ListTimeshiftChunksSinceParams{ServiceID: serviceID, Since: time.Time{}})
	if err != nil {
		return nil, fmt.Errorf("failed to list the timeshift chunks: %w", err)
	}
	spans := make([]span, 0, len(chunks))
	for i := range chunks {
		end := now
		if chunks[i].EndedAt != nil {
			end = *chunks[i].EndedAt
		}
		spans = append(spans, span{from: chunks[i].StartedAt, to: end})
	}
	// 破棄したチャンクは再生できないが、番組の始まりの前から続けて録っていたかを確認するのに使う。
	pruned, err := q.ListPrunedTimeshiftChunks(ctx, sqlc.ListPrunedTimeshiftChunksParams{ServiceID: serviceID, Since: time.Time{}, Until: now})
	if err != nil {
		return nil, fmt.Errorf("failed to list the pruned timeshift chunks: %w", err)
	}
	recorded := slices.Clone(spans)
	for _, chunk := range pruned {
		recorded = append(recorded, span{from: chunk.StartedAt, to: chunk.EndedAt})
	}
	slices.SortStableFunc(recorded, func(a, b span) int { return a.from.Compare(b.from) })

	promotions, err := q.ListTimeshiftPromotions(ctx, serviceID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the timeshift promotions: %w", err)
	}
	result := playable(mergeRecorded(programs), spans, recorded, now)
	for _, p := range result {
		p.Promoting = promoting(promotions, p)
	}

	return result, nil
}

// recordedProgram は、同じ番組が続けて記録された行をまとめたもの。
type recordedProgram struct {
	sqlc.TimeshiftProgram

	// resumedAt は、まとめた最後の行を記録し始めた時刻。録り直していなければ、番組の始まりと同じ。
	resumedAt time.Time
}

// mergeRecorded は、同じ番組 (イベント ID) が続けて記録された行を、1 つの番組にまとめる。
// mikan を録り直すと、放送中の番組を新しい行に記録し直すので、同じ番組が何行にも分かれる。
// まとめた番組は、最初の行に始まり、最後の行に終わる。番組名は、最後の行の名前を使い、空なら前の行の名前を使う。
func mergeRecorded(programs []sqlc.TimeshiftProgram) []recordedProgram {
	merged := make([]recordedProgram, 0, len(programs))
	for _, program := range programs {
		if n := len(merged); n > 0 && merged[n-1].EventID == program.EventID {
			last := &merged[n-1]
			last.EndedAt = program.EndedAt
			last.resumedAt = program.StartedAt
			if program.Name != "" {
				last.Name = program.Name
			}

			continue
		}
		merged = append(merged, recordedProgram{TimeshiftProgram: program, resumedAt: program.StartedAt})
	}

	return merged
}

// Buffer は、サービスのバッファの、再生できる範囲 (設計書 7.2)。ライブ視聴の画面から、過去へシークするのに使う。
type Buffer struct {
	// From は、最も古いチャンクの始まり。
	From time.Time
	// Gaps は、From から今までの、途切れた区間。始まりの順に並ぶ。今チャンクを書いていなければ、最後のチャンクの終わりから今までも含む。
	Gaps []Gap
}

// PlayableBuffer は、サービスのバッファの再生できる範囲を返す。サービスをタイムシフトで録っていないか、チャンクがなければ、ok を false にする。
func PlayableBuffer(ctx context.Context, db sqlc.DBTX, serviceID int64, now time.Time) (*Buffer, bool, error) {
	q := sqlc.New(db)
	exists, err := q.TimeshiftChannelExists(ctx, serviceID)
	if err != nil {
		return nil, false, fmt.Errorf("failed to check the timeshift channel: %w", err)
	}
	if !exists {
		return nil, false, nil
	}
	chunks, err := q.ListTimeshiftChunksSince(ctx, sqlc.ListTimeshiftChunksSinceParams{ServiceID: serviceID, Since: time.Time{}})
	if err != nil {
		return nil, false, fmt.Errorf("failed to list the timeshift chunks: %w", err)
	}
	if len(chunks) == 0 {
		return nil, false, nil
	}
	buffer := &Buffer{From: chunks[0].StartedAt, Gaps: []Gap{}}
	covered := buffer.From
	for i := range chunks {
		chunk := &chunks[i]
		// 引き継ぎで重なったチャンクは、途切れていない。
		if chunk.StartedAt.After(covered) {
			buffer.Gaps = append(buffer.Gaps, Gap{From: covered, To: chunk.StartedAt})
		}
		end := now
		if chunk.EndedAt != nil {
			end = *chunk.EndedAt
		}
		covered = maxTime(covered, end)
	}
	if now.After(covered) {
		buffer.Gaps = append(buffer.Gaps, Gap{From: covered, To: now})
	}

	return buffer, true, nil
}

// span は、チャンクが録った時間。書いている途中のチャンクは、今まで録れているものとする。
type span struct {
	from, to time.Time
}

// playable は、番組ごとに、番組の時間と重なるチャンクから、再生できる範囲の始まりと途切れた区間を求める。
// recorded は、spans に、もう破棄したチャンクが録った時間を足したもの。どの並びも始まりの順。重なるチャンクがない番組は、再生できないので除く。
//
// 番組の始まりは、mikan が番組の替わりに気づいた時刻である。録り始めたときと、落ちた mikan の後を録り直したときは、
// 放送中の番組を、その時刻から始まる行に記録するので、行の始まりは番組の先頭ではない。番組の替わりに気づいたときは、
// 前の番組を閉じた時刻と同じ時刻で次の番組を始めるので、前の行の終わりと同じ時刻に始まった行だけを、頭から録れたものとする。
// ただし、ストリームが切れている間に番組が替わると、開き直してから気づくので、替わったときに録れていたかも確認する (sawChange)。
func playable(programs []recordedProgram, spans, recorded []span, now time.Time) []*PlayableProgram {
	result := []*PlayableProgram{}
	for i := range programs {
		program := &programs[i]
		end := now
		if program.EndedAt != nil {
			end = *program.EndedAt
		}
		// covered は、番組の時間のうち、チャンクで録れた最も遅い時刻。
		var covered time.Time
		p := &PlayableProgram{
			EventID: program.EventID, Name: program.Name, StartedAt: program.StartedAt, EndedAt: program.EndedAt,
			PlayableFrom: time.Time{}, Gaps: []Gap{}, FromStart: false, Promoting: false,
		}
		for _, s := range spans {
			if !s.to.After(program.StartedAt) || !s.from.Before(end) {
				continue
			}
			from := maxTime(s.from, program.StartedAt)
			if p.PlayableFrom.IsZero() {
				p.PlayableFrom, covered = from, from
			}
			// 引き継ぎで重なったチャンクは、途切れていない。
			if from.After(covered) {
				p.Gaps = append(p.Gaps, Gap{From: covered, To: from})
			}
			covered = maxTime(covered, minTime(s.to, end))
		}
		if p.PlayableFrom.IsZero() {
			continue
		}
		// 最後のチャンクの終わりから番組の終わりまで録れていなければ、そこも途切れた区間にする (#1414)。
		// 放送中の番組で、ストリームが切れている間は、今までが途切れた区間になる。書いている途中のチャンクは今まで録れているので、穴にならない。
		if end.After(covered) {
			p.Gaps = append(p.Gaps, Gap{From: covered, To: end})
		}
		p.FromStart = i > 0 && programs[i-1].EndedAt != nil && programs[i-1].EndedAt.Equal(program.StartedAt) &&
			p.PlayableFrom.Equal(program.StartedAt) && sawChange(recorded, programs[i-1].resumedAt, program.StartedAt)
		result = append(result, p)
	}

	return result
}

// sawChange は、mikan が changedAt に気づいた番組の替わりが、録っている間に起きたとみなせるかどうかを返す。切れている間に起きたかもしれなければ false。
// previous は、前の番組を記録し始めた時刻で、録り直していれば、最後に録り直した後のもの。recorded は、破棄したものも含むチャンクが録った時間で、始まりの順に並ぶ。
//
// changedAt まで続けて録った範囲を求め、shortBreak までの途切れは続いているものとする。その範囲の中で前の番組を記録し始めていたか、
// 範囲の中で programNoticeLimit 以上録れていれば、録っている間に起きたとみなす。
func sawChange(recorded []span, previous, changedAt time.Time) bool {
	// since は、続けて録った範囲の始まり。covered は、録れている最も遅い時刻。
	var since, covered time.Time
	// received は、その範囲の中で録れた長さ。途切れた時間は含まない。
	var received time.Duration
	for _, s := range recorded {
		if s.from.After(changedAt) {
			break
		}
		if s.from.Sub(covered) > shortBreak {
			since, received = s.from, 0
		}
		to := s.to
		if to.After(changedAt) {
			to = changedAt
		}
		received += max(to.Sub(maxTime(covered, s.from)), 0)
		covered = maxTime(covered, s.to)
	}

	return !previous.Before(since) || received >= programNoticeLimit
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}

	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}

	return b
}
