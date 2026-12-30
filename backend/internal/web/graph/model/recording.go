package model

import (
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/usecase/drama"
)

// Recording は録画 (設計書 5.5、8.2)。サービスは、リゾルバで dataloader から引く。
type Recording struct {
	ID                       string                         `json:"id"`
	ReservationID            *string                        `json:"reservationId,omitempty"`
	EventID                  *int                           `json:"eventId,omitempty"`
	Name                     string                         `json:"name"`
	Description              string                         `json:"description"`
	Extended                 []*ExtendedItem                `json:"extended"`
	StartAt                  time.Time                      `json:"startAt"`
	EndAt                    time.Time                      `json:"endAt"`
	State                    domain.RecordingState          `json:"state"`
	FailureReason            *domain.RecordingFailureReason `json:"failureReason,omitempty"`
	Protected                bool                           `json:"protected"`
	Drops                    int64                          `json:"drops"`
	Errors                   int64                          `json:"errors"`
	Scrambled                int64                          `json:"scrambled"`
	ScrambleWarning          bool                           `json:"scrambleWarning"`
	ScrambledRatio           *float64                       `json:"scrambledRatio,omitempty"`
	Gaps                     []*RecordingGap                `json:"gaps"`
	Audios                   []*ProgramAudio                `json:"audios"`
	Genres                   []*Genre                       `json:"genres"`
	RuleName                 *string                        `json:"ruleName,omitempty"`
	ProgramLost              bool                           `json:"programLost"`
	BroadcastStartedAt       *time.Time                     `json:"broadcastStartedAt,omitempty"`
	BroadcastEndedAt         *time.Time                     `json:"broadcastEndedAt,omitempty"`
	NotBroadcast             bool                           `json:"notBroadcast"`
	ReplacedProgramName      *string                        `json:"replacedProgramName,omitempty"`
	CutOffAt                 *time.Time                     `json:"cutOffAt,omitempty"`
	RecordedFrom             time.Time                      `json:"recordedFrom"`
	RecordedUntil            *time.Time                     `json:"recordedUntil,omitempty"`
	Tags                     []*Tag                         `json:"tags"`
	Files                    []*RecordingFile               `json:"files"`
	WatchPositionMs          *int64                         `json:"watchPositionMs,omitempty"`
	Watched                  bool                           `json:"watched"`
	ThumbnailURL             *string                        `json:"thumbnailUrl,omitempty"`
	PreviewURL               *string                        `json:"previewUrl,omitempty"`
	StreamURL                string                         `json:"streamUrl"`
	JikkyoCommentsURL        string                         `json:"jikkyoCommentsUrl"`
	JikkyoOtherCommentsURL   string                         `json:"jikkyoOtherCommentsUrl"`
	JikkyoNicologCommentsURL string                         `json:"jikkyoNicologCommentsUrl"`
	TvtplayChapterURL        string                         `json:"tvtplayChapterUrl"`
	// ServiceKey は、Mirakurun のサービス ID。スキーマには出さない。
	ServiceKey int64 `json:"-"`
	// VideoResolution は、録画を始めたときの番組の映像の解像度。分からなければ nil。スキーマには出さず、videoFormat のリゾルバーで使う。
	VideoResolution *string `json:"-"`
	// ImageSegmentID は、代表画像とプレビュー画像を置くセグメントのファイルの ID (thumbnail.ImageSegment)。なければ uuid.Nil()。
	// スキーマには出さず、watchFrame のリゾルバーで preview.json を読むのに使う。
	ImageSegmentID uuid.UUID `json:"-"`
	// RuleKey は、録画を始めたときに一致していたルールの ID。スキーマには出さず、rule のリゾルバーで取得する。
	RuleKey *uuid.UUID `json:"-"`
	// FailureDetailText は、失敗した理由に至ったエラーの本文 (#1467)。failureDetail のリゾルバーが、管理者にだけ返す。
	FailureDetailText *string `json:"-"`
	// StreamStructureJSON は、録画した TS のストリームの構成の JSON (ts.StreamStructure、#2790)。記録がなければ nil。
	// スキーマには出さず、StreamStructure で読む。
	StreamStructureJSON []byte `json:"-"`
}

var (
	_ Node                 = new(Recording)
	_ ContinueWatchingItem = new(Recording)
)

func (Recording) IsNode() {}

// IsContinueWatchingItem は、録画を、続きから見るの 1 件 (ContinueWatchingItem) にする (#2297)。
func (Recording) IsContinueWatchingItem() {}

// WorkTitle は、外部のサービスで作品を探すのに使う作品名 (#1650)。gqlgen が Recording.workTitle に使う。
// IsNode と同じく値のレシーバーにする (ポインタと混ぜると recvcheck に当たる)。
func (r Recording) WorkTitle() string {
	return domain.WorkTitle(r.Name)
}

// DramaTitleKey は、TMDB で作品を探す作品名のキー (#1651)。gqlgen が Recording.dramaTitleKey に使う。
func (r Recording) DramaTitleKey() string {
	return drama.TitleKeyOf(r.Name)
}
