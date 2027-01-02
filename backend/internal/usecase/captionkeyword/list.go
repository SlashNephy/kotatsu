package captionkeyword

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/timeshift"
)

// Position は、場面の一覧の中の位置。
type Position struct {
	From time.Time
	ID   uuid.UUID
}

// Query は、場面の一覧の条件。
type Query struct {
	// KeywordID は、絞る字幕キーワード。nil なら、ユーザーのすべての字幕キーワード。
	KeywordID *uuid.UUID
	// Before は、この位置の場面より後ろから返す。nil なら先頭から返す。
	Before *Position
	Limit  int32
	// WithTimeshift は、タイムシフトの場面も返すかどうか。バッファを再生できなければ false にする。
	WithTimeshift bool
}

// Found は、字幕キーワードに一致した字幕の場面 1 つ (設計書 6.6)。From と To は、放送の時刻。
// 録画の場面なら RecordingID を、タイムシフトの場面なら Program と ExpiresAt を持つ。
type Found struct {
	ID        uuid.UUID
	KeywordID uuid.UUID
	ServiceID int64
	// Auto は、録画の音声から自動生成した字幕かどうか。false なら、放送の ARIB 字幕。
	Auto        bool
	From        time.Time
	To          time.Time
	Text        string
	Before      string
	After       string
	RecordingID *uuid.UUID
	Program     *timeshift.PlayableProgram
	// ExpiresAt は、場面のあるチャンクが保持時間を過ぎて、再生できなくなる日時。
	ExpiresAt *time.Time
}

// Scenes は、ユーザー userID の字幕キーワードに一致した場面を、放送の新しい順に query.Limit 件まで返す。
// タイムシフトの場面のうち、再生できないものは飛ばし、その分は後ろから補う。
func Scenes(ctx context.Context, db sqlc.DBTX, userID uuid.UUID, query *Query, now time.Time) ([]*Found, error) {
	if query.Limit <= 0 {
		return []*Found{}, nil
	}
	q := sqlc.New(db)
	params := sqlc.ListCaptionScenesParams{
		UserID: userID, KeywordID: query.KeywordID, WithTimeshift: query.WithTimeshift, BeforeAt: nil, BeforeID: nil, MaxCount: query.Limit,
	}
	if query.Before != nil {
		params.BeforeAt, params.BeforeID = &query.Before.From, &query.Before.ID
	}
	lister := &sceneLister{db: db, now: now, programs: map[int64][]*timeshift.PlayableProgram{}}
	found := make([]*Found, 0, query.Limit)
	for {
		rows, err := q.ListCaptionScenes(ctx, params)
		if err != nil {
			return nil, fmt.Errorf("failed to list the caption scenes: %w", err)
		}
		for i := range rows {
			scene, playable, err := lister.toFound(ctx, &rows[i])
			if err != nil {
				return nil, err
			}
			if playable {
				found = append(found, scene)
			}
			if len(found) == int(query.Limit) {
				return found, nil
			}
		}
		if len(rows) < int(query.Limit) {
			return found, nil
		}
		last := &rows[len(rows)-1]
		params.BeforeAt, params.BeforeID = &last.FromAt, &last.ID
	}
}

// sceneLister は、場面を、再生する録画か番組と結びつける。サービスごとの番組は、1 回だけ読む。
type sceneLister struct {
	db       sqlc.DBTX
	now      time.Time
	programs map[int64][]*timeshift.PlayableProgram
}

// toFound は、DB の場面を Found にする。タイムシフトの場面を再生できなければ、false を返す。
func (l *sceneLister) toFound(ctx context.Context, row *sqlc.ListCaptionScenesRow) (*Found, bool, error) {
	scene := &Found{
		ID: row.ID, KeywordID: row.KeywordID, ServiceID: row.ServiceID, Auto: row.Source == sourceAuto, From: row.FromAt.UTC(), To: row.ToAt.UTC(),
		Text: row.Text, Before: row.TextBefore, After: row.TextAfter, RecordingID: row.RecordingID, Program: nil, ExpiresAt: nil,
	}
	if row.RecordingID != nil {
		return scene, true, nil
	}
	programs, ok := l.programs[row.ServiceID]
	if !ok {
		var err error
		if programs, err = timeshift.PlayablePrograms(ctx, l.db, row.ServiceID, l.now); err != nil {
			return nil, false, fmt.Errorf("service %d: %w", row.ServiceID, err)
		}
		l.programs[row.ServiceID] = programs
	}
	scene.Program = programAt(programs, row.FromAt)
	if row.ChunkEndedAt != nil && row.RetentionSeconds != nil {
		scene.ExpiresAt = new(row.ChunkEndedAt.Add(time.Duration(*row.RetentionSeconds) * time.Second).UTC())
	}

	return scene, scene.Program != nil, nil
}

// programAt は、始まりの順に並んだ programs のうち、時刻 at に放送していて、そこから再生できる番組を返す。なければ nil を返す。
func programAt(programs []*timeshift.PlayableProgram, at time.Time) *timeshift.PlayableProgram {
	for _, program := range programs {
		if !at.Before(program.PlayableFrom) && (program.EndedAt == nil || at.Before(*program.EndedAt)) {
			return program
		}
	}

	return nil
}
