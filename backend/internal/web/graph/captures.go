package graph

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/capture"
	"github.com/SlashNephy/kotatsu/internal/usecase/filelib"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

const (
	// captureType は、Capture の ID に付ける型の名前。
	captureType = "Capture"
	// maxCaptures は、キャプチャを 1 回に返す件数の上限。
	maxCaptures = 200
)

// CaptureID は、キャプチャ captureID の GraphQL の ID を返す。キャプチャを受け取る API (captureapi) が、応答に使う。
func CaptureID(captureID uuid.UUID) string {
	return GlobalID(captureType, captureID.String())
}

// ParseRecordingID は、録画の GraphQL の ID を、録画の ID にする。録画の ID でなければエラーを返す。
// 画面は録画を GraphQL の ID で持つので、キャプチャを受け取る API (captureapi) が、撮った録画を取得するのに使う。
func ParseRecordingID(globalID string) (uuid.UUID, error) {
	return parseTypedID(globalID, recordingType, "invalid recording ID")
}

// ParseLibraryFileID は、ライブラリのファイルのグローバル ID を、ファイルの ID とライブラリのファイルの参照にする (#2931)。
// キャプチャを残すとき (captureapi) に、撮ったファイルを読むのに使う。
func ParseLibraryFileID(globalID string) (string, filelib.Ref, error) {
	typeName, raw, err := ParseGlobalID(globalID)
	if err != nil || typeName != libraryFileType {
		return "", filelib.Ref{}, errInvalidLibraryFileID
	}
	fileID, encoded, _ := strings.Cut(raw, libraryFileIDSeparator)
	ref, ok := filelib.DecodeRef(encoded)
	if !ok || fileID == "" {
		return "", filelib.Ref{}, errInvalidLibraryFileID
	}

	return fileID, ref, nil
}

// errInvalidLibraryFileID は、ライブラリのファイルのグローバル ID として読めないことを表す。
var errInvalidLibraryFileID = errors.New("invalid library file ID")

// captureCursor は、キャプチャのページを送るカーソル。最後に返したキャプチャを残した日時と ID。
type captureCursor struct {
	CreatedAt time.Time `json:"createdAt"`
	ID        uuid.UUID `json:"id"`
}

// listCaptures は、ログイン中のユーザーのキャプチャを、残した新しい順に first 件まで返す。
func (r *Resolver) listCaptures(ctx context.Context, first int, after, keyword *string) (*model.CaptureConnection, error) {
	// identify は、この一覧の中で、同じライブラリのファイルを 1 回だけ読む (#2931)。
	identify := newLibraryIdentifier(r.librarySource)
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	if first < 1 || first > maxCaptures {
		return nil, NewError(CodeBadUserInput, fmt.Sprintf("first must be between 1 and %d", maxCaptures))
	}
	// 次のページがあるかを知るため、1 件多く読む。
	listQuery := &query.CaptureListQuery{Keyword: "", Before: nil, Limit: int32(first + 1)}
	if keyword != nil {
		listQuery.Keyword = *keyword
	}
	if after != nil {
		var cursor captureCursor
		if err := DecodeCursor(*after, &cursor); err != nil {
			return nil, NewError(CodeBadUserInput, "invalid cursor")
		}
		listQuery.Before = &domain.CapturePosition{CreatedAt: cursor.CreatedAt, ID: cursor.ID}
	}
	captures, err := r.queries.ListCaptures(ctx, principal.UserID, listQuery)
	if err != nil {
		return nil, err
	}
	hasNext := len(captures) > first
	captures = captures[:min(len(captures), first)]
	edges := make([]*model.CaptureEdge, 0, len(captures))
	for _, c := range captures {
		cursor, err := EncodeCursor(captureCursor{CreatedAt: c.CreatedAt, ID: c.ID})
		if err != nil {
			return nil, err
		}
		node := captureOf(c)
		if file := node.LibraryFile; file != nil {
			ref := filelib.Ref{Library: file.Library, Path: file.Path}
			file.Identify = func(ctx context.Context) (string, bool) { return identify.get(ctx, ref) }
		}
		edges = append(edges, &model.CaptureEdge{Cursor: cursor, Node: node})
	}
	info := &model.PageInfo{HasNextPage: hasNext, HasPreviousPage: after != nil, StartCursor: nil, EndCursor: nil}
	if len(edges) > 0 {
		info.StartCursor, info.EndCursor = &edges[0].Cursor, &edges[len(edges)-1].Cursor
	}

	return &model.CaptureConnection{Edges: edges, PageInfo: info}, nil
}

// capturesAvailable は、このサーバーでキャプチャを残せるかを返す。
func (r *Resolver) capturesAvailable(ctx context.Context) (bool, error) {
	if _, err := viewer(ctx); err != nil {
		return false, err
	}

	return r.captures.Available(), nil
}

// deleteCapture は、ログイン中のユーザーのキャプチャを、画像ごと消す。
func (r *Resolver) deleteCapture(ctx context.Context, globalID string) (string, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return "", err
	}
	captureID, err := parseTypedID(globalID, captureType, "invalid capture ID")
	if err != nil {
		return "", err
	}
	err = r.captures.Delete(ctx, r.db, principal.UserID, captureID)
	switch {
	case errors.Is(err, capture.ErrNotFound):
		return "", NewError(CodeNotFound, "capture not found")
	case errors.Is(err, capture.ErrUnavailable):
		return "", NewError(CodeConflict, "captures are unavailable because the data directory is not configured")
	case err != nil:
		return "", err
	}

	return globalID, nil
}

// captureOf は、キャプチャを GraphQL の型にする。
func captureOf(c *domain.Capture) *model.Capture {
	var recordingID *string
	if c.RecordingID != nil {
		recordingID = new(GlobalID(recordingType, c.RecordingID.String()))
	}
	var position *float64
	if c.Position != nil {
		position = new(c.Position.Seconds())
	}
	var libraryFile *model.CaptureLibraryFile
	if f := c.LibraryFile; f != nil {
		libraryFile = &model.CaptureLibraryFile{Library: f.Library, Path: f.Path, FileID: f.FileID, Identify: nil}
	}

	return &model.Capture{
		ID:          CaptureID(c.ID),
		ImageURL:    "/internal/media/captures/" + c.ID.String(),
		ServiceName: c.ServiceName,
		ProgramName: c.ProgramName,
		Caption:     c.Caption,
		RecordingID: recordingID,
		Position:    position,
		LibraryFile: libraryFile,
		BroadcastAt: c.BroadcastAt,
		TakenAt:     c.TakenAt,
		Size:        c.Size,
	}
}

// captureLibraryFileCurrent は、キャプチャを撮ったライブラリのファイルを、今も同じファイルとして再生できるかを返す (#2931)。
// ファイルの大きさと更新日時だけを読み、ファイルを開いてインデックスを作り始めることはしない (Identify)。
// ライブラリを読めない、ファイルがない、書き換えたなど、どれも撮った場面へは移れないので、エラーにせず false を返す。
func (r *Resolver) captureLibraryFileCurrent(ctx context.Context, file *model.CaptureLibraryFile) bool {
	identify := file.Identify
	if identify == nil {
		identifier := newLibraryIdentifier(r.librarySource)
		ref := filelib.Ref{Library: file.Library, Path: file.Path}
		identify = func(ctx context.Context) (string, bool) { return identifier.get(ctx, ref) }
	}
	fileID, ok := identify(ctx)

	return ok && fileID == file.FileID
}

// libraryIdentifier は、ライブラリのファイルの今の ID を、ファイルごとに 1 回だけ読んで保持する。
// キャプチャの一覧は、同じファイルで撮ったものが並ぶので、ファイルの情報 (Google Drive では API) を何度も読まない。
type libraryIdentifier struct {
	source *filelib.Source
	mu     sync.Mutex
	known  map[filelib.Ref]*libraryIdentity
}

// libraryIdentity は、読んだファイルの ID。読めなければ ok が false。
type libraryIdentity struct {
	once   sync.Once
	fileID string
	ok     bool
}

func newLibraryIdentifier(source *filelib.Source) *libraryIdentifier {
	return &libraryIdentifier{source: source, mu: sync.Mutex{}, known: map[filelib.Ref]*libraryIdentity{}}
}

// get は、ファイル ref の今の ID を返す。ライブラリを読めない、ファイルがないなど、読めなければ ok が false。
func (l *libraryIdentifier) get(ctx context.Context, ref filelib.Ref) (string, bool) {
	if l.source == nil {
		return "", false
	}
	l.mu.Lock()
	identity, found := l.known[ref]
	if !found {
		identity = &libraryIdentity{once: sync.Once{}, fileID: "", ok: false}
		l.known[ref] = identity
	}
	l.mu.Unlock()
	identity.once.Do(func() {
		fileID, err := l.source.Identify(ctx, ref)
		identity.fileID, identity.ok = fileID, err == nil
	})

	return identity.fileID, identity.ok
}

// captureUsage は、ユーザー user が残したキャプチャの使用量を返す (#2826)。キャプチャは撮ったユーザーだけのものなので、
// 管理者にも、枚数と大きさだけを見せる。管理者でなければ nil を返す。
func (r *Resolver) captureUsage(ctx context.Context, user *model.User) (*model.CaptureUsage, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	var hidden *model.CaptureUsage
	if !principal.Role.Can(domain.PermissionAdminister) {
		return hidden, nil
	}
	userID, err := parseUserID(user.ID)
	if err != nil {
		return nil, err
	}
	usage, err := loadersFrom(ctx).CaptureUsages.Load(ctx, userID)()
	if err != nil {
		return nil, err
	}

	return &model.CaptureUsage{Count: int(usage.Count), Bytes: usage.Bytes}, nil
}
