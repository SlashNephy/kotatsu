package graph

import (
	"context"
	"errors"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/usecase/aribcaption"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// messageARIBCaptionsAdmin は、管理者でない人が ARIB 字幕の文の取り出しを扱おうとしたときのエラーの文。
const messageARIBCaptionsAdmin = "only administrators can extract the ARIB captions of recordings"

// aribCaptionBackfill は、既にある録画の ARIB 字幕の文を取り出す状況を返す (#2218)。
func (r *Resolver) aribCaptionBackfill(ctx context.Context) (*model.ARIBCaptionBackfill, error) {
	if _, _, err := r.administratorActor(ctx, messageARIBCaptionsAdmin); err != nil {
		return nil, err
	}
	recordings, err := aribcaption.Pending(ctx, r.db, false)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(recordings))
	for _, recording := range recordings {
		ids = append(ids, recording.RecordingID)
	}
	queued, err := aribcaption.Queued(ctx, r.db, ids)
	if err != nil {
		return nil, err
	}

	return &model.ARIBCaptionBackfill{Pending: len(recordings), Queued: queued, ExtractorVersion: aribcaption.ExtractorVersion}, nil
}

// extractARIBCaptions は、字幕の文を取り出していないか、取り出し方の古いバージョンで取り出した録画の、取り出すジョブをまとめて入れ、
// 監査ログに残す (#2218)。入れた数を返す。
func (r *Resolver) extractARIBCaptions(ctx context.Context) (int, error) {
	_, actor, err := r.administratorActor(ctx, messageARIBCaptionsAdmin)
	if err != nil {
		return 0, err
	}
	if r.jobs == nil {
		return 0, errors.New("the job client is not configured")
	}

	return aribcaption.ExtractPending(ctx, r.db, r.jobs, r.recorder, actor)
}
