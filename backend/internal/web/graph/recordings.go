package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/99designs/gqlgen/graphql"
	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/infra/kago"
	"github.com/SlashNephy/kotatsu/internal/lib/logattr"
	"github.com/SlashNephy/kotatsu/internal/lib/ts"
	"github.com/SlashNephy/kotatsu/internal/query"
	"github.com/SlashNephy/kotatsu/internal/usecase/analysis"
	"github.com/SlashNephy/kotatsu/internal/usecase/audit"
	"github.com/SlashNephy/kotatsu/internal/usecase/autocaption"
	"github.com/SlashNephy/kotatsu/internal/usecase/cmdetect"
	"github.com/SlashNephy/kotatsu/internal/usecase/library"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
	"github.com/SlashNephy/kotatsu/internal/usecase/stream"
	"github.com/SlashNephy/kotatsu/internal/usecase/thumbnail"
	"github.com/SlashNephy/kotatsu/internal/usecase/tvtplay"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
	"github.com/SlashNephy/kotatsu/internal/web/jikkyoapi"
	"github.com/SlashNephy/kotatsu/internal/web/streamapi"
)

const (
	// recordingType と tagType は、Recording と Tag の ID に付ける型の名前。
	recordingType = "Recording"
	tagType       = "Tag"
	// maxRecordings は、録画を 1 回に返す件数の上限。
	maxRecordings = 200
)

// recordingCursor は、録画のページを送るカーソル。最後に返した録画を始めた日時と ID。
type recordingCursor struct {
	RecordedFrom time.Time `json:"recordedFrom"`
	ID           uuid.UUID `json:"id"`
}

// librarian は、録画を消し、保護し、タグを付ける操作者を返す。視聴者ロールのユーザーには許さない (設計書 9.7)。
func librarian(ctx context.Context) (*audit.Actor, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	if !principal.Role.Can(domain.PermissionManageRecordings) {
		return nil, NewError(CodeForbidden, "viewers cannot change recordings")
	}

	return actorOf(ctx, principal), nil
}

// listRecordings は、録画を、録画を始めた日時の order の順に first 件まで返す。
func (r *Resolver) listRecordings(
	ctx context.Context, first int, after *string, filter *model.RecordingFilter, order model.RecordingOrder,
) (*model.RecordingConnection, error) {
	if _, err := viewer(ctx); err != nil {
		return nil, err
	}
	if first < 1 || first > maxRecordings {
		return nil, NewError(CodeBadUserInput, fmt.Sprintf("first must be between 1 and %d", maxRecordings))
	}
	params, err := searchParams(filter)
	if err != nil {
		return nil, err
	}
	// 次のページがあるかを知るため、1 件多く読む。
	params.MaxCount = int32(first + 1)
	if after != nil {
		var cursor recordingCursor
		if err := DecodeCursor(*after, &cursor); err != nil {
			return nil, NewError(CodeBadUserInput, "invalid cursor")
		}
		params.BeforeAt, params.BeforeID = &cursor.RecordedFrom, &cursor.ID
	}

	rows, captionMatches, hasNext, err := r.findRecordings(ctx, filter, params, order, first)
	if err != nil {
		return nil, err
	}
	recordings, err := r.recordingModels(ctx, rows)
	if err != nil {
		return nil, err
	}
	edges := make([]*model.RecordingEdge, 0, len(rows))
	for i := range rows {
		cursor, err := EncodeCursor(recordingCursor{RecordedFrom: rows[i].RecordedFrom, ID: rows[i].ID})
		if err != nil {
			return nil, err
		}
		matches := captionMatches[rows[i].ID]
		if matches == nil {
			matches = []*model.RecordingCaptionMatch{}
		}
		edges = append(edges, &model.RecordingEdge{Cursor: cursor, Node: recordings[i], CaptionMatches: matches})
	}
	info := &model.PageInfo{HasNextPage: hasNext, HasPreviousPage: after != nil, StartCursor: nil, EndCursor: nil}
	if len(edges) > 0 {
		info.StartCursor, info.EndCursor = &edges[0].Cursor, &edges[len(edges)-1].Cursor
	}

	return &model.RecordingConnection{Edges: edges, PageInfo: info}, nil
}

// findRecordings は、params の録画を order の順に first 件まで読み、続きがあるかも返す。
// キーワードの条件 (#966) があれば、番組の検索と同じ照合で絞る。字幕の文のキーワード (#2214) があれば、字幕の文で絞り、
// 当たった字幕を録画ごとに返す。
func (r *Resolver) findRecordings(
	ctx context.Context, filter *model.RecordingFilter, params *query.SearchRecordingsParams, order model.RecordingOrder, first int,
) ([]domain.Recording, map[uuid.UUID][]*model.RecordingCaptionMatch, bool, error) {
	search, ok, err := r.newRecordingSearch(filter, params)
	if err != nil {
		return nil, nil, false, err
	}
	if ok {
		return r.collectRecordings(ctx, search, params, order, first)
	}
	rows, err := r.searchRecordingRows(ctx, params, order)
	if err != nil {
		return nil, nil, false, err
	}

	return rows[:min(len(rows), first)], map[uuid.UUID][]*model.RecordingCaptionMatch{}, len(rows) > first, nil
}

const (
	// continueMinPositionMs は、続きから見る録画に含める、再生位置の下限 (ミリ秒)。少し見ただけの録画は含めない。
	// これより前は、続きから再生しても最初から始まる (frontend/src/yunomi/resume.ts の minResume に、戻す長さ rewind を足したもの) のでそろえる。
	continueMinPositionMs = 10000
	// continueEndMarginMs は、見終えたとみなす、終わりからの長さ (ミリ秒)。録画を視聴済みにする判定 (#2183) と同じ値を使う。
	continueEndMarginMs = int64(library.FinishedEndMargin / time.Millisecond)
	// continueFinishedRatio は、見終えたとみなす、録画の長さに対する再生位置の割合 (#1301)。
	continueFinishedRatio = library.FinishedRatio
)

// continueWatching は、ログイン中のユーザーが途中まで見た録画とライブラリのファイル (#2297) を、混ぜて、最後に見た新しい順に first 件まで返す。
func (r *Resolver) continueWatching(ctx context.Context, first int) ([]model.ContinueWatchingItem, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	if first < 1 || first > maxRecordings {
		return nil, NewError(CodeBadUserInput, fmt.Sprintf("first must be between 1 and %d", maxRecordings))
	}
	maxCount := int32(first)
	found, err := r.queries.ListContinueWatching(ctx, query.ListContinueWatchingParams{
		UserID: principal.UserID, MinPositionMs: continueMinPositionMs, EndMarginMs: continueEndMarginMs,
		FinishedRatio: continueFinishedRatio, MaxCount: maxCount,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list the recordings to continue: %w", err)
	}
	rows := make([]domain.Recording, 0, len(found))
	for _, row := range found {
		rows = append(rows, row.Recording)
	}
	recordings, err := r.recordingModels(ctx, rows)
	if err != nil {
		return nil, err
	}
	files, err := r.continueWatchingLibraryFiles(ctx, principal.UserID, maxCount)
	if err != nil {
		return nil, err
	}
	// どちらも見た時刻の新しい順なので、先頭を比較して混ぜる。
	items := make([]model.ContinueWatchingItem, 0, first)
	for len(items) < first && (len(recordings) > 0 || len(files) > 0) {
		if len(files) == 0 || (len(recordings) > 0 && !found[0].WatchedAt.Before(files[0].WatchedAt)) {
			items = append(items, recordings[0])
			recordings, found = recordings[1:], found[1:]

			continue
		}
		items = append(items, files[0])
		files = files[1:]
	}

	return items, nil
}

// maxGenreLv1 は、ジャンルの大分類の最大値。
const maxGenreLv1 = 0xF

// searchParams は、録画の絞り込みを、検索のクエリの引数にする。
func searchParams(filter *model.RecordingFilter) (*query.SearchRecordingsParams, error) {
	params := &query.SearchRecordingsParams{
		States: []string{}, ServiceIDs: []int64{}, TagIDs: []uuid.UUID{}, Keyword: nil, CaptionGrams: nil, Since: nil, Until: nil,
		RuleID: nil, Genres: []int32{}, BeforeAt: nil, BeforeID: nil, MaxCount: 0,
	}
	if filter == nil {
		return params, nil
	}
	for _, state := range filter.States {
		params.States = append(params.States, state.String())
	}
	for _, globalID := range filter.ServiceIds {
		typeName, raw, err := ParseGlobalID(globalID)
		if err != nil || typeName != serviceType {
			return nil, NewError(CodeBadUserInput, "invalid service ID")
		}
		serviceID, err := parseServiceID(raw)
		if err != nil {
			return nil, err
		}
		params.ServiceIDs = append(params.ServiceIDs, serviceID)
	}
	for _, globalID := range filter.TagIds {
		tagID, err := parseTypedID(globalID, tagType, "invalid tag ID")
		if err != nil {
			return nil, err
		}
		params.TagIDs = append(params.TagIDs, tagID)
	}
	if filter.Keyword != nil && strings.TrimSpace(*filter.Keyword) != "" {
		// 番組名と概要の正規化したカラムに当てるので、キーワードも正規化する (設計書 3.5)。
		params.Keyword = new(escapeLike(domain.Normalize(strings.TrimSpace(*filter.Keyword))))
	}
	params.Since, params.Until = filter.Since, filter.Until
	if filter.RuleID != nil {
		ruleID, err := parseTypedID(*filter.RuleID, ruleType, "invalid rule ID")
		if err != nil {
			return nil, err
		}
		params.RuleID = &ruleID
	}
	for _, lv1 := range filter.Genres {
		// ジャンルの大分類は 4 ビット (0〜15)。
		if lv1 < 0 || lv1 > maxGenreLv1 {
			return nil, NewError(CodeBadUserInput, fmt.Sprintf("genres must be between 0 and %d", maxGenreLv1))
		}
		params.Genres = append(params.Genres, int32(lv1))
	}

	return params, nil
}

// escapeLike は、LIKE の特別な文字 (%、_、\) を、文字そのものとして探すようにエスケープする。
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

// recording は、ID の録画を返す。なければ NOT_FOUND を返す。
func (r *Resolver) recording(ctx context.Context, recordingID uuid.UUID) (*model.Recording, error) {
	rows, err := r.queries.ListRecordingsByIDs(ctx, []uuid.UUID{recordingID})
	if err != nil {
		return nil, fmt.Errorf("failed to get the recording: %w", err)
	}
	if len(rows) == 0 {
		return nil, NewError(CodeNotFound, "recording not found")
	}
	recordings, err := r.recordingModels(ctx, rows)
	if err != nil {
		return nil, err
	}

	return recordings[0], nil
}

// recordingModels は、録画を GraphQL の形にする。タグ、ファイル、ログイン中のユーザーの再生位置と視聴済みの記録は、まとめて引く。
func (r *Resolver) recordingModels(ctx context.Context, rows []domain.Recording) ([]*model.Recording, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].ID)
	}
	q := r.queries
	tagRows, err := q.ListRecordingTags(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recording tags: %w", err)
	}
	tags := map[uuid.UUID][]*model.Tag{}
	for _, row := range tagRows {
		tags[row.RecordingID] = append(tags[row.RecordingID], &model.Tag{ID: GlobalID(tagType, row.ID.String()), Name: row.Name, Recordings: int(row.Recordings)})
	}
	fileRows, err := q.ListRecordingFilesByRecordings(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to list the recording files: %w", err)
	}
	files := map[uuid.UUID][]*model.RecordingFile{}
	admin := principal.Role.Can(domain.PermissionAdminister)
	// 画像は、書いたものがある最初のセグメントのディレクトリに置く (thumbnail.ImageSegment)。行は始まりの順に並ぶ。
	imageSegments := map[uuid.UUID]uuid.UUID{}
	for i := range fileRows {
		row := &fileRows[i]
		// 画像を置くセグメントは、thumbnail.ImageSegment と同じく選ぶ (録画中は、書いている最中のセグメントも選ぶ)。
		if _, ok := imageSegments[row.RecordingID]; !ok && thumbnail.HasContent(row.Kind, row.Size, row.EndedAt) {
			imageSegments[row.RecordingID] = row.ID
		}
		file := &model.RecordingFile{
			Kind: model.RecordingFileKind(strings.ToUpper(row.Kind)), PoolID: row.PoolID, Path: row.Path, Size: row.Size,
			StartedAt: row.StartedAt, EndedAt: row.EndedAt, URL: nil, Video: segmentVideoOf(row.Video), Tuner: nil,
			TranscodeFrameRate: nil,
		}
		if row.TranscodeFrameRate != nil {
			file.TranscodeFrameRate = new(int(*row.TranscodeFrameRate))
		}
		// チューナーの名前は上流のホスト名を含むことがあるので、管理者にだけ返す (#1467)。
		if admin && row.TunerIndex != nil && row.TunerName != nil {
			file.Tuner = &model.RecordingFileTuner{Index: int(*row.TunerIndex), Name: *row.TunerName}
		}
		if file.Kind == model.RecordingFileKindOther {
			file.URL = new(streamapi.OtherFileURL(row.RecordingID, row.ID))
		}
		// 書いている間のファイルは、閉じるまで DB に大きさを書かないので、ファイルから読む (#736)。
		if file.EndedAt == nil {
			file.Size = r.writingFileSize(row.PoolID, row.Path, row.Size)
		}
		files[row.RecordingID] = append(files[row.RecordingID], file)
	}
	progress, watchedIDs, err := watchStates(ctx, q, principal.UserID, ids)
	if err != nil {
		return nil, err
	}

	recordings := make([]*model.Recording, 0, len(rows))
	for i := range rows {
		recording, err := recordingModel(&rows[i])
		if err != nil {
			return nil, err
		}
		recording.Tags = orEmpty(tags[rows[i].ID])
		recording.Files = orEmpty(files[rows[i].ID])
		recording.ImageSegmentID = imageSegments[rows[i].ID]
		recording.ThumbnailURL, recording.PreviewURL = r.imageURLs(rows[i].ID, recording.ImageSegmentID)
		if position, ok := progress[rows[i].ID]; ok {
			recording.WatchPositionMs = &position
		}
		recording.Watched = slices.Contains(watchedIDs, rows[i].ID)
		recordings = append(recordings, recording)
	}

	return recordings, nil
}

// watchStates は、ユーザーの、録画 ids ごとの再生位置 (ミリ秒) と、視聴済みにした録画の ID (#2183) をまとめて引く。
func watchStates(ctx context.Context, q *query.Queries, userID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]int64, []uuid.UUID, error) {
	rows, err := q.ListWatchProgress(ctx, query.ListWatchProgressParams{UserID: userID, RecordingIDs: ids})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list the watch progress: %w", err)
	}
	progress := map[uuid.UUID]int64{}
	for _, row := range rows {
		progress[row.RecordingID] = row.PositionMs
	}
	watched, err := q.ListRecordingWatched(ctx, query.ListRecordingWatchedParams{UserID: userID, RecordingIDs: ids})
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list the watched recordings: %w", err)
	}

	return progress, watched, nil
}

// watchEndMargin は、見終えたとみなす、録画の終わりからの時間。
const watchEndMargin = library.FinishedEndMargin

// watchFrame は、ログイン中のユーザーが前回見た位置に合う、プレビュー画像のフレームを返す。
// 再生位置とプレビュー画像のある録画だけ、preview.json を読む。読めなければ、フレームなしとして扱い、代表画像を出させる。
func (r *Resolver) watchFrame(ctx context.Context, recording *model.Recording) *model.PreviewFrame {
	if recording.WatchPositionMs == nil || recording.PreviewURL == nil {
		return nil
	}
	position := time.Duration(*recording.WatchPositionMs) * time.Millisecond
	if recording.RecordedUntil != nil && position > recording.RecordedUntil.Sub(recording.RecordedFrom)-watchEndMargin {
		return nil
	}
	manifest, err := r.readManifest(recording.ImageSegmentID)
	if err != nil {
		r.logger.WarnContext(ctx, "failed to read the preview manifest", logattr.String("recording", recording.ID), logattr.Error(err))

		return nil
	}
	index, ok := manifest.FrameBefore(position)
	if !ok {
		return nil
	}
	frame, ok := manifest.Frame(index)
	if !ok {
		return nil
	}

	return &model.PreviewFrame{
		URL: *recording.PreviewURL, X: frame.X, Y: frame.Y, Width: frame.Width, Height: frame.Height,
		SheetWidth: frame.SheetWidth, SheetHeight: frame.SheetHeight,
	}
}

// readManifest は、セグメントのファイル owner のディレクトリにある、プレビュー画像の説明 (preview.json) を読む。
func (r *Resolver) readManifest(owner uuid.UUID) (*thumbnail.Manifest, error) {
	location := kago.DataLocation(owner, thumbnail.ManifestFileName)
	f, err := r.store.Open(location.PoolID, location.Path)
	if err != nil {
		return nil, fmt.Errorf("failed to open the preview manifest: %w", err)
	}
	defer f.Close()
	var manifest thumbnail.Manifest
	if err := json.NewDecoder(f).Decode(&manifest); err != nil {
		return nil, fmt.Errorf("failed to decode the preview manifest: %w", err)
	}

	return &manifest, nil
}

// RecordingURL は、録画の詳細のパスを返す。録画の失敗と、録り直せる放送の通知を押したときに開く (設計書 6.2、#3275)。
func RecordingURL(recordingID uuid.UUID) string {
	return "/recordings/" + recordingID.String()
}

// ReservationConflictURL は、予約とチューナーを取り合っている予約を比較する画面のパスを返す。競合の通知を押したときに開く (設計書 6.2、#3275)。
func ReservationConflictURL(reservationID uuid.UUID) string {
	return "/reservations/conflicts/" + reservationID.String()
}

// imageURL は、録画の画像 name の URL のパスを返す。データディレクトリの、セグメントのファイル owner のディレクトリになければ nil を返す。
// 画像はブラウザにしばらく使い回させるので、作り直したら URL が変わるよう、ファイルの更新日時を添える (#476)。配信する側は、クエリを見ない。
// 画像は、GET /internal/media/recordings/{id}/{file} で配信する (thumbnail.ImageHandler)。
func (r *Resolver) imageURL(recordingID, owner uuid.UUID, name string) *string {
	if owner == uuid.Nil() {
		return nil
	}
	location := kago.DataLocation(owner, name)
	info, err := r.store.Stat(location.PoolID, location.Path)
	if err != nil {
		return nil
	}

	return new("/internal/media/recordings/" + recordingID.String() + "/" + name + "?v=" + strconv.FormatInt(info.ModTime().Unix(), 10))
}

// imageURLs は、録画の代表画像とプレビュー画像の URL のパスを返す。画像のファイルがなければ nil にする。
func (r *Resolver) imageURLs(recordingID, owner uuid.UUID) (*string, *string) {
	return r.imageURL(recordingID, owner, thumbnail.ThumbnailFileName), r.imageURL(recordingID, owner, thumbnail.PreviewFileName)
}

// recordingGaps は、録画の途切れた区間に、配信が再生の時間から除いた秒数を足して返す (#3286)。
func (r *Resolver) recordingGaps(ctx context.Context, recording *model.Recording) ([]*model.RecordingGap, error) {
	// 一覧は、どこまで見たかを出すだけなので、除いた秒数を取らない。録画ごとにセグメントのインデックスを読まずに済ませる。
	if !slices.Contains(graphql.CollectAllFields(ctx), "removedSeconds") {
		return recording.Gaps, nil
	}
	recordingID, err := parseRecordingID(recording.ID)
	if err != nil {
		return nil, err
	}
	ranges := make([]stream.Gap, 0, len(recording.Gaps))
	for _, gap := range recording.Gaps {
		ranges = append(ranges, stream.Gap{From: gap.From, To: gap.To})
	}
	kept, err := stream.NewRecordingSource(r.db, r.store, 0).KeptGaps(ctx, recordingID, recording.RecordedFrom, ranges)
	if err != nil {
		return nil, err
	}
	gaps := make([]*model.RecordingGap, 0, len(ranges))
	for i, gap := range ranges {
		gaps = append(gaps, &model.RecordingGap{From: gap.From, To: gap.To, RemovedSeconds: (gap.To.Sub(gap.From) - kept[i]).Seconds()})
	}

	return gaps, nil
}

func recordingModel(row *domain.Recording) (*model.Recording, error) {
	var gaps []*model.RecordingGap
	if err := json.Unmarshal(row.Gaps, &gaps); err != nil {
		return nil, fmt.Errorf("failed to decode the recording gaps: %w", err)
	}
	audios, err := toProgramAudios(row.Audios)
	if err != nil {
		return nil, fmt.Errorf("failed to decode the recording audios: %w", err)
	}
	upstreamGenres := []*domain.Genre{}
	if err := json.Unmarshal(row.Genres, &upstreamGenres); err != nil {
		return nil, fmt.Errorf("failed to decode the recording genres: %w", err)
	}
	genres := make([]*model.Genre, 0, len(upstreamGenres))
	for _, g := range upstreamGenres {
		genres = append(genres, &model.Genre{Lv1: g.Lv1, Lv2: g.Lv2})
	}
	extended, err := toExtendedItems(row.Extended)
	if err != nil {
		return nil, fmt.Errorf("failed to decode the recording extended: %w", err)
	}
	recording := &model.Recording{
		ID: GlobalID(recordingType, row.ID.String()), ReservationID: nil, EventID: nil, Name: row.Name, Description: row.Description, Extended: extended,
		StartAt: row.StartAt, EndAt: row.EndAt, State: row.State, FailureReason: row.FailureReason,
		Protected: row.Protected, Drops: row.Drops, Errors: row.Errors, Scrambled: row.Scrambled, Gaps: orEmpty(gaps),
		ScrambleWarning: row.ScrambleWarning, ScrambledRatio: row.ScrambledRatio,
		Audios: audios, Genres: genres, RuleName: row.RuleName, RuleKey: row.RuleID, ImageSegmentID: uuid.Nil(),
		ProgramLost: row.ProgramLost, RecordedFrom: row.RecordedFrom, RecordedUntil: row.RecordedUntil,
		BroadcastStartedAt: row.BroadcastStartedAt, BroadcastEndedAt: row.BroadcastEndedAt, NotBroadcast: row.NotBroadcast,
		ReplacedProgramName: rule.ReplacedProgramName(row.ReservedName, row.Name, row.NotBroadcast), CutOffAt: row.CutOffAt(),
		Tags: []*model.Tag{}, Files: []*model.RecordingFile{}, WatchPositionMs: nil, Watched: false, ThumbnailURL: nil, PreviewURL: nil,
		StreamURL:                "/internal/streams/recordings/" + row.ID.String(),
		JikkyoCommentsURL:        "/internal/media/recordings/" + row.ID.String() + "/" + jikkyoapi.CommentsFileName,
		JikkyoOtherCommentsURL:   "/internal/media/recordings/" + row.ID.String() + "/" + jikkyoapi.OtherCommentsFileName,
		JikkyoNicologCommentsURL: "/internal/media/recordings/" + row.ID.String() + "/" + jikkyoapi.NicologCommentsFileName,
		TvtplayChapterURL:        "/internal/media/recordings/" + row.ID.String() + "/" + tvtplay.ChapterFileName,
		ServiceKey:               row.ServiceID,
		VideoResolution:          row.VideoResolution,
		StreamStructureJSON:      row.StreamStructure,
		FailureDetailText:        row.FailureDetail,
	}
	if row.EventID != nil {
		recording.EventID = new(int(*row.EventID))
	}
	if row.ReservationID != nil {
		recording.ReservationID = new(GlobalID(reservationType, row.ReservationID.String()))
	}

	return recording, nil
}

func orEmpty[T any](items []T) []T {
	if items == nil {
		return []T{}
	}

	return items
}

// listTags は、タグを、付いている録画の数と一緒に、名前の順に返す。
func (r *Resolver) listTags(ctx context.Context) ([]*model.Tag, error) {
	if _, err := viewer(ctx); err != nil {
		return nil, err
	}
	rows, err := r.queries.ListTags(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list tags: %w", err)
	}
	tags := make([]*model.Tag, 0, len(rows))
	for _, row := range rows {
		tags = append(tags, &model.Tag{ID: GlobalID(tagType, row.ID.String()), Name: row.Name, Recordings: int(row.Recordings)})
	}

	return tags, nil
}

func (r *Resolver) deleteRecording(ctx context.Context, globalID string) (string, error) {
	actor, err := librarian(ctx)
	if err != nil {
		return "", err
	}
	recordingID, err := parseRecordingID(globalID)
	if err != nil {
		return "", err
	}
	if err := r.library.Delete(ctx, r.db, actor, recordingID, "user"); err != nil {
		return "", libraryError(err)
	}

	return globalID, nil
}

// maxBulkOperations は、一度にまとめて操作する数の上限 (#471)。
const maxBulkOperations = 500

// deleteRecordings は、録画 ids をまとめて消す。保護した録画、録画中の録画、見つからない録画は飛ばして数える。
func (r *Resolver) deleteRecordings(ctx context.Context, ids []string) (*model.BulkOperationPayload, error) {
	actor, err := librarian(ctx)
	if err != nil {
		return nil, err
	}
	if len(ids) > maxBulkOperations {
		return nil, NewError(CodeBadUserInput, fmt.Sprintf("ids must be at most %d", maxBulkOperations))
	}
	recordingIDs := make([]uuid.UUID, 0, len(ids))
	for _, globalID := range ids {
		recordingID, err := parseRecordingID(globalID)
		if err != nil {
			return nil, err
		}
		recordingIDs = append(recordingIDs, recordingID)
	}
	payload := &model.BulkOperationPayload{Processed: 0, Skipped: 0}
	for _, recordingID := range recordingIDs {
		err := r.library.Delete(ctx, r.db, actor, recordingID, "user")
		switch {
		case errors.Is(err, library.ErrProtected), errors.Is(err, library.ErrRecording), errors.Is(err, library.ErrNotFound):
			payload.Skipped++
		case err != nil:
			return nil, err
		default:
			payload.Processed++
		}
	}

	return payload, nil
}

func (r *Resolver) setRecordingProtected(ctx context.Context, globalID string, protected bool) (*model.Recording, error) {
	actor, err := librarian(ctx)
	if err != nil {
		return nil, err
	}
	recordingID, err := parseRecordingID(globalID)
	if err != nil {
		return nil, err
	}
	if err := r.library.SetProtected(ctx, r.db, actor, recordingID, protected); err != nil {
		return nil, libraryError(err)
	}

	return r.recording(ctx, recordingID)
}

// regenerateRecordingImages は、録画の代表画像とプレビュー画像を作り直すジョブを入れる。
// 同じ録画のジョブを待っていれば、入れずに false を返す。
func (r *Resolver) regenerateRecordingImages(ctx context.Context, globalID string) (bool, error) {
	if _, err := librarian(ctx); err != nil {
		return false, err
	}
	recordingID, err := parseRecordingID(globalID)
	if err != nil {
		return false, err
	}
	if r.jobs == nil {
		return false, errors.New("the job client is not configured")
	}
	if _, err := r.queries.GetRecording(ctx, recordingID); errors.Is(err, pgx.ErrNoRows) {
		return false, NewError(CodeNotFound, "recording not found")
	} else if err != nil {
		return false, fmt.Errorf("failed to get the recording: %w", err)
	}

	return thumbnail.EnqueueGenerate(ctx, r.db, r.jobs, recordingID)
}

// dbStateRecording は、DB に記録する録画中の状態。
const dbStateRecording = "recording"

// fileKindSegment は、DB に記録する、TS のセグメントのファイルの種類。
const fileKindSegment = "segment"

// reanalyzeRecording は、録画のインデックスと集計を作り直すジョブを入れる。同じ録画のジョブを待っていれば、入れずに false を返す。
func (r *Resolver) reanalyzeRecording(ctx context.Context, globalID string) (bool, error) {
	if _, err := librarian(ctx); err != nil {
		return false, err
	}
	recordingID, err := parseRecordingID(globalID)
	if err != nil {
		return false, err
	}
	if r.jobs == nil {
		return false, errors.New("the job client is not configured")
	}
	recording, err := r.queries.GetRecording(ctx, recordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, NewError(CodeNotFound, "recording not found")
	} else if err != nil {
		return false, fmt.Errorf("failed to get the recording: %w", err)
	}
	// 録画中は、録画がインデックスと集計を作っている。
	if recording.State == dbStateRecording {
		return false, NewError(CodeConflict, "the recording is still being recorded")
	}

	// 頼まれてやり直すので、インポートした録画の解析より先に回す。
	return analysis.EnqueuePriority(ctx, r.db, r.jobs, recordingID)
}

// detectRecordingCM は、録画の CM の区間を見分けるジョブを入れる (設計書 6.1)。同じ録画のジョブを待っていれば、入れずに false を返す。
// 全体や予約の設定にかかわらず見分ける。画像の作り直しや解析のやり直しと同じく、視聴者ロールのユーザーには許さない (設計書 9.7)。
func (r *Resolver) detectRecordingCM(ctx context.Context, globalID string) (bool, error) {
	if _, err := librarian(ctx); err != nil {
		return false, err
	}
	recordingID, err := parseRecordingID(globalID)
	if err != nil {
		return false, err
	}
	if r.jobs == nil {
		return false, errors.New("the job client is not configured")
	}
	recording, err := r.queries.GetRecording(ctx, recordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, NewError(CodeNotFound, "recording not found")
	} else if err != nil {
		return false, fmt.Errorf("failed to get the recording: %w", err)
	}
	// 録画中は、セグメントを書き終えていない。
	if recording.State == dbStateRecording {
		return false, NewError(CodeConflict, "the recording is still being recorded")
	}
	// 見分けるのは TS のセグメントだけ。EPGStation からインポートした MP4 のような、TS のない録画は見分けられない。
	files, err := r.queries.ListRecordingFilesByRecordings(ctx, []uuid.UUID{recordingID})
	if err != nil {
		return false, fmt.Errorf("failed to list the recording files: %w", err)
	}
	if !slices.ContainsFunc(files, func(f domain.RecordingFile) bool { return f.Kind == fileKindSegment && f.Size > 0 }) {
		return false, NewError(CodeConflict, "the recording has no TS segment to detect CM sections in")
	}

	return cmdetect.Enqueue(ctx, r.db, r.jobs, r.clock, recordingID)
}

// generateRecordingCaptions は、録画の音声から字幕を自動生成するジョブを入れる (設計書 6.1、#1682)。同じ録画のジョブを待っていれば、入れずに false を返す。
// 全体や予約の設定にかかわらず生成する。CM の区間の見分けと同じく、視聴者ロールのユーザーには許さない (設計書 9.7)。
// whisper-cli とモデルがあるかは、ジョブを動かす nekonote でしか分からないので、ここでは確認しない。
func (r *Resolver) generateRecordingCaptions(ctx context.Context, globalID string) (bool, error) {
	if _, err := librarian(ctx); err != nil {
		return false, err
	}
	recordingID, err := parseRecordingID(globalID)
	if err != nil {
		return false, err
	}
	if r.jobs == nil {
		return false, errors.New("the job client is not configured")
	}
	recording, err := r.queries.GetRecording(ctx, recordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, NewError(CodeNotFound, "recording not found")
	} else if err != nil {
		return false, fmt.Errorf("failed to get the recording: %w", err)
	}
	if recording.State == dbStateRecording {
		return false, NewError(CodeConflict, "the recording is still being recorded")
	}
	// 音声を取り出すのは TS のセグメントだけ。EPGStation からインポートした MP4 のような、TS のない録画には作れない。
	files, err := r.queries.ListRecordingFilesByRecordings(ctx, []uuid.UUID{recordingID})
	if err != nil {
		return false, fmt.Errorf("failed to list the recording files: %w", err)
	}
	if !slices.ContainsFunc(files, func(f domain.RecordingFile) bool { return f.Kind == fileKindSegment && f.Size > 0 }) {
		return false, NewError(CodeConflict, "the recording has no TS segment to generate captions from")
	}

	return autocaption.Enqueue(ctx, r.db, r.jobs, r.clock, recordingID)
}

func (r *Resolver) setRecordingTags(ctx context.Context, globalID string, tags []string) (*model.Recording, error) {
	actor, err := librarian(ctx)
	if err != nil {
		return nil, err
	}
	recordingID, err := parseRecordingID(globalID)
	if err != nil {
		return nil, err
	}
	if _, err := r.library.SetTags(ctx, r.db, actor, recordingID, tags); err != nil {
		return nil, libraryError(err)
	}

	return r.recording(ctx, recordingID)
}

func (r *Resolver) saveWatchPosition(ctx context.Context, globalID string, positionMs int64) (*model.Recording, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	recordingID, err := parseRecordingID(globalID)
	if err != nil {
		return nil, err
	}
	if err := r.library.SaveProgress(ctx, r.db, principal.UserID, recordingID, time.Duration(positionMs)*time.Millisecond); err != nil {
		return nil, libraryError(err)
	}

	return r.recording(ctx, recordingID)
}

func (r *Resolver) clearWatchPosition(ctx context.Context, globalID string) (*model.Recording, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	recordingID, err := parseRecordingID(globalID)
	if err != nil {
		return nil, err
	}
	if err := r.library.ClearProgress(ctx, r.db, principal.UserID, recordingID); err != nil {
		return nil, libraryError(err)
	}

	return r.recording(ctx, recordingID)
}

func (r *Resolver) setRecordingWatched(ctx context.Context, globalID string, watched bool) (*model.Recording, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	recordingID, err := parseRecordingID(globalID)
	if err != nil {
		return nil, err
	}
	if err := r.library.SetWatched(ctx, r.db, principal.UserID, recordingID, watched); err != nil {
		return nil, libraryError(err)
	}

	return r.recording(ctx, recordingID)
}

func (r *Resolver) clearAllWatchPositions(ctx context.Context) (int, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return 0, err
	}
	deleted, err := r.library.ClearAllProgress(ctx, r.db, principal.UserID)
	if err != nil {
		return 0, libraryError(err)
	}

	return int(deleted), nil
}

func parseRecordingID(globalID string) (uuid.UUID, error) {
	return parseTypedID(globalID, recordingType, "invalid recording ID")
}

// libraryError は、録画の操作のエラーを、エラーコードを持つエラーにする。
func libraryError(err error) error {
	switch {
	case errors.Is(err, library.ErrNotFound):
		return NewError(CodeNotFound, "recording not found")
	case errors.Is(err, library.ErrProtected):
		return NewError(CodeConflict, "the recording is protected; unprotect it before deleting")
	case errors.Is(err, library.ErrRecording):
		return NewError(CodeConflict, "the recording is in progress")
	case errors.Is(err, library.ErrInvalidTags), errors.Is(err, library.ErrInvalidPosition):
		return NewError(CodeBadUserInput, err.Error())
	default:
		return err
	}
}

// writingFileSize は、書いている間のファイルの、今の大きさを返す。このインスタンスにマウントしていないなど、読めなければ recorded を返す。
func (r *Resolver) writingFileSize(poolID, path string, recorded int64) int64 {
	file, err := r.store.Open(poolID, path)
	if err != nil {
		return recorded
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return recorded
	}

	return info.Size()
}

// liveStatsFreshness は、録画中の録画の様子を、今の値とみなす長さ。mikan は 10 秒ごとに書くので、その 3 回分にする。
const liveStatsFreshness = 30 * time.Second

// recordingLiveStats は、録画中の録画の、書いているセグメントの様子を返す (#829)。録画中でないか、まだ書いていなければ nil。
func (r *Resolver) recordingLiveStats(ctx context.Context, obj *model.Recording) (*model.RecordingLiveStats, error) {
	var found *model.RecordingLiveStats
	if obj.State != domain.RecordingStateRecording {
		return found, nil
	}
	recordingID, err := parseRecordingID(obj.ID)
	if err != nil {
		return nil, err
	}
	stats, err := r.queries.GetRecordingLiveStats(ctx, recordingID, r.clock.Now().Add(-liveStatsFreshness))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// まだ書いていない。
		return found, nil
	case err != nil:
		return nil, fmt.Errorf("failed to get the live recording stats: %w", err)
	}

	return &model.RecordingLiveStats{
		Bitrate: stats.Bitrate, Bytes: stats.Bytes, Drops: stats.Drops, Errors: stats.Errors, Scrambled: stats.Scrambled,
		UpdatedAt: stats.UpdatedAt,
	}, nil
}

// recordingCMSections は、録画の CM とみなした区間を、録画の時間軸の日時にして返す (#479)。
func (r *Resolver) recordingCMSections(ctx context.Context, obj *model.Recording) ([]*model.RecordingCMSection, error) {
	recordingID, err := parseRecordingID(obj.ID)
	if err != nil {
		return nil, err
	}
	sections, err := cmdetect.RecordingSections(ctx, r.db, recordingID)
	if err != nil {
		return nil, err
	}
	out := make([]*model.RecordingCMSection, 0, len(sections))
	for _, s := range sections {
		out = append(out, &model.RecordingCMSection{From: obj.RecordedFrom.Add(s.Start), To: obj.RecordedFrom.Add(s.End)})
	}

	return out, nil
}

// recordingCMDetection は、録画の CM の区間の見分けの状態を返す (#1571)。失敗の理由は、管理者がジョブの画面で確認するので返さない。
func (r *Resolver) recordingCMDetection(ctx context.Context, obj *model.Recording) (*model.RecordingCMDetection, error) {
	recordingID, err := parseRecordingID(obj.ID)
	if err != nil {
		return nil, err
	}
	status, err := cmdetect.RecordingStatus(ctx, r.db, recordingID)
	if err != nil {
		return nil, err
	}
	detection := &model.RecordingCMDetection{
		State: status.State, DetectedAt: status.DetectedAt, Progress: nil, Note: nil, VideoMissingSeconds: status.VideoMissing.Seconds(),
	}
	if status.Note != "" {
		detection.Note = &status.Note
	}
	if p := status.Progress; p != nil {
		detection.Progress = &model.JobProgress{Ratio: p.Ratio, RemainingSeconds: nil, UpdatedAt: p.UpdatedAt}
		if p.Remaining != nil {
			detection.Progress.RemainingSeconds = new(int(p.Remaining.Round(time.Second).Seconds()))
		}
	}

	return detection, nil
}

// recordingAutoCaptions は、録画の自動生成した字幕を、録画の時間軸の日時にして返す (#1682)。
func (r *Resolver) recordingAutoCaptions(ctx context.Context, obj *model.Recording) ([]*model.RecordingAutoCaption, error) {
	recordingID, err := parseRecordingID(obj.ID)
	if err != nil {
		return nil, err
	}
	cues, err := autocaption.RecordingCues(ctx, r.db, recordingID)
	if err != nil {
		return nil, err
	}
	out := make([]*model.RecordingAutoCaption, 0, len(cues))
	for _, c := range cues {
		out = append(out, &model.RecordingAutoCaption{From: obj.RecordedFrom.Add(c.Start), To: obj.RecordedFrom.Add(c.End), Text: c.Text})
	}

	return out, nil
}

// recordingAutoCaptionsStatus は、録画の字幕の自動生成の状態を返す (#1682)。失敗の理由は、管理者がジョブの画面で確認するので返さない。
// whisper-cli とモデルがなくて取りやめたことだけは、置き方を示せるよう、状態で返す。
func (r *Resolver) recordingAutoCaptionsStatus(ctx context.Context, obj *model.Recording) (*model.RecordingAutoCaptions, error) {
	recordingID, err := parseRecordingID(obj.ID)
	if err != nil {
		return nil, err
	}
	status, err := autocaption.RecordingStatus(ctx, r.db, recordingID)
	if err != nil {
		return nil, err
	}

	return autoCaptionsModel(status), nil
}

// autoCaptionsModel は、録画とライブラリのファイルの、字幕の自動生成の状態を GraphQL の形にする。
func autoCaptionsModel(status *autocaption.Status) *model.RecordingAutoCaptions {
	out := &model.RecordingAutoCaptions{State: status.State, GeneratedAt: status.GeneratedAt, Model: nil, Count: status.Cues, Progress: nil}
	if status.Model != "" {
		out.Model = &status.Model
	}
	if p := status.Progress; p != nil {
		out.Progress = &model.JobProgress{Ratio: p.Ratio, RemainingSeconds: nil, UpdatedAt: p.UpdatedAt}
		if p.Remaining != nil {
			out.Progress.RemainingSeconds = new(int(p.Remaining.Round(time.Second).Seconds()))
		}
	}

	return out
}

// recordingCMReport は、録画の、最後に見分け終えた CM の見分けの添え書きを、一覧の録画とまとめて引く (#1508)。
func recordingCMReport(ctx context.Context, obj *model.Recording) (cmdetect.Report, error) {
	recordingID, err := parseRecordingID(obj.ID)
	if err != nil {
		return cmdetect.Report{Note: "", Missing: 0}, err
	}

	return loadersFrom(ctx).CMReports.Load(ctx, recordingID)()
}

// recordingCMDetectionNote は、録画の一覧のマークに使う、いつもの見分け方で決められなかった理由を返す。なければ nil (#1508)。
func (r *Resolver) recordingCMDetectionNote(ctx context.Context, obj *model.Recording) (*string, error) {
	report, err := recordingCMReport(ctx, obj)
	if err != nil || report.Note == "" {
		return nil, err
	}

	return &report.Note, nil
}

// recordingCMVideoMissingSeconds は、録画の一覧のマークに使う、映像の欠けの長さの合計の秒を返す (#1508)。
func (r *Resolver) recordingCMVideoMissingSeconds(ctx context.Context, obj *model.Recording) (float64, error) {
	report, err := recordingCMReport(ctx, obj)

	return report.Missing.Seconds(), err
}

// segmentVideoOf は、セグメントの映像の形式の JSON (#1310) を GraphQL の形にする。なければ nil を返す。
func segmentVideoOf(raw []byte) *model.SegmentVideoFormat {
	if len(raw) == 0 {
		return nil
	}
	var format ts.VideoFormat
	if err := json.Unmarshal(raw, &format); err != nil || format.Codec == "" {
		return nil
	}
	video := &model.SegmentVideoFormat{
		Codec: format.Codec, Width: format.Width, Height: format.Height, Interlaced: format.Interlaced, FrameRate: nil,
	}
	if format.FrameRate > 0 {
		video.FrameRate = new(format.FrameRate)
	}

	return video
}

// failureDetail は、失敗した理由に至ったエラーの本文を、管理者にだけ返す (#1467)。
// 上流のチューナーのホスト名などを含むので、システムの状態 (lastError) と同じく、ほかのユーザーには返さない。
// フィールドを読めないことをエラーにすると、録画の詳細の画面全体が読めなくなるので、null を返す。
func (r *Resolver) failureDetail(ctx context.Context, obj *model.Recording) *string {
	if administer(ctx) != nil {
		return nil
	}

	return obj.FailureDetailText
}
