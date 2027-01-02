package graph

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/usecase/captionkeyword"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

const (
	// captionKeywordType と captionSceneType は、CaptionKeyword と CaptionScene の ID に付ける型の名前。
	captionKeywordType = "CaptionKeyword"
	captionSceneType   = "CaptionScene"
	// maxCaptionScenes は、1 回に返す字幕の場面の数の上限。
	maxCaptionScenes = 100
)

// captionSceneCursor は、字幕の場面の一覧のカーソル。
type captionSceneCursor struct {
	From time.Time `json:"f"`
	ID   uuid.UUID `json:"i"`
}

func parseCaptionKeywordID(globalID string) (uuid.UUID, error) {
	return parseTypedID(globalID, captionKeywordType, "invalid caption keyword ID")
}

// captionKeywordError は、字幕キーワードの操作のエラーを、エラーコードを持つエラーにする。
func captionKeywordError(err error) error {
	switch {
	case errors.Is(err, captionkeyword.ErrNotFound):
		return NewError(CodeNotFound, "caption keyword not found")
	case errors.Is(err, captionkeyword.ErrTooMany):
		return NewError(CodeConflict, fmt.Sprintf("at most %d caption keywords can be created", captionkeyword.MaxPerUser))
	case errors.Is(err, captionkeyword.ErrInvalid):
		return NewError(CodeBadUserInput, err.Error())
	default:
		return err
	}
}

// toCaptionKeyword は、字幕キーワードを GraphQL の型にする。対象のサービスは、ローダーでまとめて引く。
func (r *Resolver) toCaptionKeyword(ctx context.Context, keyword *captionkeyword.Keyword) (*model.CaptionKeyword, error) {
	services, err := r.loadServices(ctx, keyword.ServiceIDs)
	if err != nil {
		return nil, err
	}

	return &model.CaptionKeyword{
		ID:            GlobalID(captionKeywordType, keyword.ID.String()),
		Text:          keyword.Text,
		Regexp:        keyword.Regexp,
		CaseSensitive: keyword.CaseSensitive,
		Services:      services,
		CreatedAt:     keyword.CreatedAt,
		UpdatedAt:     keyword.UpdatedAt,
	}, nil
}

// captionKeyword は、ログイン中のユーザーの字幕キーワードを取得する。ほかのユーザーのものは見つからないことにする。
func (r *Resolver) captionKeyword(ctx context.Context, globalID string) (*model.CaptionKeyword, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	keywordID, err := parseCaptionKeywordID(globalID)
	if err != nil {
		return nil, err
	}
	found, err := captionkeyword.Get(ctx, r.db, principal.UserID, keywordID)
	if err != nil {
		return nil, captionKeywordError(err)
	}

	return r.toCaptionKeyword(ctx, found)
}

// listCaptionKeywords は、ログイン中のユーザーの字幕キーワードを、作った順に返す。
func (r *Resolver) listCaptionKeywords(ctx context.Context) ([]*model.CaptionKeyword, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	keywords, err := captionkeyword.List(ctx, r.db, principal.UserID)
	if err != nil {
		return nil, err
	}
	// 字幕キーワードごとに引かないよう、すべての対象のサービスを先にまとめて引き、ローダーに残す。
	serviceIDs := []int64{}
	for _, keyword := range keywords {
		serviceIDs = append(serviceIDs, keyword.ServiceIDs...)
	}
	if _, err := r.loadServices(ctx, serviceIDs); err != nil {
		return nil, err
	}
	models := make([]*model.CaptionKeyword, 0, len(keywords))
	for _, keyword := range keywords {
		converted, err := r.toCaptionKeyword(ctx, keyword)
		if err != nil {
			return nil, err
		}
		models = append(models, converted)
	}

	return models, nil
}

// saveCaptionKeyword は、ログイン中のユーザーの字幕キーワードを作るか (globalID が nil)、内容を input で置き換える。
// 字幕キーワードは自分のものなので、視聴者ロールのユーザーも使える (設計書 9.7)。
func (r *Resolver) saveCaptionKeyword(ctx context.Context, globalID *string, input *model.CaptionKeywordSettingsInput) (*model.CaptionKeyword, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	in := &captionkeyword.Input{Text: input.Text, Regexp: input.Regexp, CaseSensitive: input.CaseSensitive, ServiceIDs: make([]int64, 0, len(input.ServiceIds))}
	for _, raw := range input.ServiceIds {
		serviceID, err := parseServiceGlobalID(raw)
		if err != nil {
			return nil, err
		}
		in.ServiceIDs = append(in.ServiceIDs, serviceID)
	}
	var saved *captionkeyword.Keyword
	if globalID == nil {
		saved, err = captionkeyword.Create(ctx, r.db, r.clock, principal.UserID, in)
	} else {
		keywordID, parseErr := parseCaptionKeywordID(*globalID)
		if parseErr != nil {
			return nil, parseErr
		}
		saved, err = captionkeyword.Update(ctx, r.db, r.clock, principal.UserID, keywordID, in)
	}
	if err != nil {
		return nil, captionKeywordError(err)
	}

	return r.toCaptionKeyword(ctx, saved)
}

// deleteCaptionKeyword は、ログイン中のユーザーの字幕キーワードを、場面ごと消す。
func (r *Resolver) deleteCaptionKeyword(ctx context.Context, globalID string) (string, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return "", err
	}
	keywordID, err := parseCaptionKeywordID(globalID)
	if err != nil {
		return "", err
	}
	if err := captionkeyword.Delete(ctx, r.db, r.clock, principal.UserID, keywordID); err != nil {
		return "", captionKeywordError(err)
	}

	return globalID, nil
}

// listCaptionScenes は、ログイン中のユーザーの字幕キーワードに一致した場面を、放送の新しい順に first 件まで返す (設計書 6.6)。
func (r *Resolver) listCaptionScenes(ctx context.Context, first int, after, keywordGlobalID *string) (*model.CaptionSceneConnection, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	if first < 1 || first > maxCaptionScenes {
		return nil, NewError(CodeBadUserInput, fmt.Sprintf("first must be between 1 and %d", maxCaptionScenes))
	}
	// 次のページがあるかを知るため、1 件多く読む。この tenban にタイムシフトのディレクトリがなければ、バッファは再生できない。
	query := &captionkeyword.Query{KeywordID: nil, Before: nil, Limit: int32(first + 1), WithTimeshift: r.store.HasTimeshiftDir()}
	if keywordGlobalID != nil {
		keywordID, err := parseCaptionKeywordID(*keywordGlobalID)
		if err != nil {
			return nil, err
		}
		query.KeywordID = &keywordID
	}
	if after != nil {
		var cursor captionSceneCursor
		if err := DecodeCursor(*after, &cursor); err != nil {
			return nil, NewError(CodeBadUserInput, "invalid cursor")
		}
		query.Before = &captionkeyword.Position{From: cursor.From, ID: cursor.ID}
	}
	found, err := captionkeyword.Scenes(ctx, r.db, principal.UserID, query, r.clock.Now())
	if err != nil {
		return nil, err
	}
	hasNext := len(found) > first
	found = found[:min(len(found), first)]
	edges, err := r.captionSceneEdges(ctx, found)
	if err != nil {
		return nil, err
	}
	info := &model.PageInfo{HasNextPage: hasNext, HasPreviousPage: after != nil, StartCursor: nil, EndCursor: nil}
	if len(edges) > 0 {
		info.StartCursor, info.EndCursor = &edges[0].Cursor, &edges[len(edges)-1].Cursor
	}

	return &model.CaptionSceneConnection{Edges: edges, PageInfo: info}, nil
}

// captionSceneEdges は、場面に、字幕キーワードと録画を付けて GraphQL の型にする。読んでいる間に消えた字幕キーワードと録画の場面は飛ばす。
func (r *Resolver) captionSceneEdges(ctx context.Context, found []*captionkeyword.Found) ([]*model.CaptionSceneEdge, error) {
	keywords, err := r.listCaptionKeywords(ctx)
	if err != nil {
		return nil, err
	}
	keywordByID := make(map[string]*model.CaptionKeyword, len(keywords))
	for _, keyword := range keywords {
		keywordByID[keyword.ID] = keyword
	}
	ids := []uuid.UUID{}
	for _, scene := range found {
		if scene.RecordingID != nil {
			ids = append(ids, *scene.RecordingID)
		}
	}
	rows, err := r.queries.ListRecordingsByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to get the recordings: %w", err)
	}
	recordings, err := r.recordingModels(ctx, rows)
	if err != nil {
		return nil, err
	}
	recordingByID := make(map[string]*model.Recording, len(recordings))
	for _, recording := range recordings {
		recordingByID[recording.ID] = recording
	}
	edges := make([]*model.CaptionSceneEdge, 0, len(found))
	for _, scene := range found {
		keyword, ok := keywordByID[GlobalID(captionKeywordType, scene.KeywordID.String())]
		if !ok {
			continue
		}
		node := &model.CaptionScene{
			ID: GlobalID(captionSceneType, scene.ID.String()), Keyword: keyword, Source: model.CaptionSourceArib, From: scene.From, To: scene.To,
			Text: scene.Text, TextBefore: scene.Before, TextAfter: scene.After, Recording: nil, TimeshiftProgram: nil, ExpiresAt: scene.ExpiresAt,
		}
		if scene.Auto {
			node.Source = model.CaptionSourceAuto
		}
		if scene.RecordingID != nil {
			node.Recording, ok = recordingByID[GlobalID(recordingType, scene.RecordingID.String())]
			if !ok {
				continue
			}
		} else {
			node.TimeshiftProgram = toTimeshiftProgram(scene.ServiceID, scene.Program)
		}
		cursor, err := EncodeCursor(captionSceneCursor{From: scene.From, ID: scene.ID})
		if err != nil {
			return nil, err
		}
		edges = append(edges, &model.CaptionSceneEdge{Cursor: cursor, Node: node})
	}

	return edges, nil
}

// broadcastPlayback は、サービスの時刻 at の放送を再生する先を返す (設計書 6.6)。どのロールも視聴できるので、ログインだけを確認する。
func (r *Resolver) broadcastPlayback(ctx context.Context, serviceGlobalID string, at time.Time) (*model.BroadcastPlayback, error) {
	if _, err := viewer(ctx); err != nil {
		return nil, err
	}
	serviceID, err := parseServiceGlobalID(serviceGlobalID)
	if err != nil {
		return nil, err
	}
	recordingID, program, err := captionkeyword.PlaybackAt(ctx, r.db, serviceID, at, r.clock.Now(), r.store.HasTimeshiftDir())
	if err != nil {
		return nil, err
	}
	playback := &model.BroadcastPlayback{Recording: nil, TimeshiftProgram: nil}
	if recordingID != nil {
		if playback.Recording, err = r.recording(ctx, *recordingID); err != nil {
			return nil, err
		}
	}
	if program != nil {
		playback.TimeshiftProgram = toTimeshiftProgram(serviceID, program)
	}

	return playback, nil
}
