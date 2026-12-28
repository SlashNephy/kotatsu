package graph

import (
	"context"
	"errors"
	"math"
	"strings"
	"unicode/utf8"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/infra/medialib"
	"github.com/SlashNephy/kotatsu/internal/lib/clientinfo"
	"github.com/SlashNephy/kotatsu/internal/lib/secretbox"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
	"github.com/SlashNephy/kotatsu/internal/usecase/animerecord"
	"github.com/SlashNephy/kotatsu/internal/usecase/filelib"
	"github.com/SlashNephy/kotatsu/internal/web/graph/model"
)

// errNoAnimeRecords は、見たアニメの記録を扱う部品を渡していないことを表す。
var errNoAnimeRecords = errors.New("anime records are not configured")

// animeRecordService は、見たアニメの記録を扱う部品を返す。渡していなければ、内部のエラーにする。
func (r *Resolver) animeRecordService() (*animerecord.Service, error) {
	if r.animeRecords == nil {
		return nil, errNoAnimeRecords
	}

	return r.animeRecords, nil
}

// destinationName は、GraphQL の記録先を、記録先の名前 (DB の destination) にする。
func destinationName(destination model.AnimeRecordDestination) string {
	return strings.ToLower(string(destination))
}

// destinationOf は、記録先の名前を、GraphQL の記録先にする。
func destinationOf(name string) model.AnimeRecordDestination {
	return model.AnimeRecordDestination(strings.ToUpper(name))
}

// requestOrigin は、いま接続しているオリジンを返す。リダイレクト URI に使う。
func requestOrigin(ctx context.Context) string {
	if client := clientinfo.From(ctx); client != nil {
		return client.Origin()
	}

	return ""
}

// animeRecordApps は、記録先ごとに、管理者が登録したアプリを返す。
func (r *Resolver) animeRecordApps(ctx context.Context) ([]*model.AnimeRecordApp, error) {
	service, err := r.animeRecordService()
	if err != nil {
		return nil, err
	}
	apps, err := service.Apps(ctx, r.db)
	if err != nil {
		return nil, err
	}
	origin := requestOrigin(ctx)
	result := make([]*model.AnimeRecordApp, 0, len(apps))
	for _, app := range apps {
		result = append(result, &model.AnimeRecordApp{
			Destination: destinationOf(app.Destination), ClientID: nonEmpty(app.ClientID), Configured: app.Configured,
			RedirectURI: animerecord.RedirectURI(origin, app.Destination), UpdatedAt: app.UpdatedAt,
		})
	}

	return result, nil
}

// animeRecordSettings は、ユーザー userID の記録の設定と、記録先ごとの連携を返す。
func (r *Resolver) animeRecordSettings(ctx context.Context, userID uuid.UUID) (*model.AnimeRecordSettings, error) {
	service, err := r.animeRecordService()
	if err != nil {
		return nil, err
	}
	availability, err := service.Available(ctx, r.db)
	if err != nil {
		return nil, err
	}
	userSettings, err := animerecord.LoadSettings(ctx, r.db, userID)
	if err != nil {
		return nil, err
	}
	connections, err := service.Connections(ctx, r.db, userID)
	if err != nil {
		return nil, err
	}
	connected := make(map[string]*animerecord.Connection, len(connections))
	for _, connection := range connections {
		connected[connection.Destination] = connection
	}
	destinations := []*model.AnimeRecordDestinationStatus{}
	for _, name := range service.Destinations() {
		status := &model.AnimeRecordDestinationStatus{
			Destination: destinationOf(name), Available: availability.LinkingEnabled && availability.Configured[name], Connection: nil,
		}
		if connection, ok := connected[name]; ok {
			status.Connection = &model.AnimeRecordConnection{AccountName: connection.AccountName, ConnectedAt: connection.ConnectedAt}
		}
		destinations = append(destinations, status)
	}

	return &model.AnimeRecordSettings{
		Enabled: availability.LinkingEnabled, ThresholdPercent: userSettings.ThresholdPercent,
		WatchingOnFirst: userSettings.Rules.WatchingOnFirst, WatchingOnEpisode: userSettings.Rules.WatchingOnEpisode,
		WatchedOnLast: userSettings.Rules.WatchedOnLast, NotifyWishlist: userSettings.NotifyWishlist, Destinations: destinations,
	}, nil
}

// errNotRecordable は、再生したものが記録の対象にならないことを表す。リゾルバは、エラーにせず false を返す。
var errNotRecordable = errors.New("the playback is not recordable")

// playbackTarget は、プレイヤーの報告の対象を、usecase の形にする。サービス、録画、ライブラリのファイルの、どれか 1 つだけを受け付ける。
// ライブラリのファイルは、ファイルの中から読んだ放送にする (#2930)。ファイルがないか、記録に使える放送の情報がなければ errNotRecordable を返す。
func (r *Resolver) playbackTarget(ctx context.Context, serviceID, recordingID, libraryFileID *string) (*animerecord.Target, error) {
	given := 0
	for _, id := range []*string{serviceID, recordingID, libraryFileID} {
		if id != nil {
			given++
		}
	}
	if given != 1 {
		return nil, NewError(CodeBadUserInput, "exactly one of serviceId, recordingId and libraryFileId is required")
	}
	switch {
	case serviceID != nil:
		id, err := parseServiceGlobalID(*serviceID)
		if err != nil {
			return nil, err
		}

		return &animerecord.Target{ServiceID: new(id), RecordingID: nil, Library: nil}, nil
	case recordingID != nil:
		id, err := parseRecordingID(*recordingID)
		if err != nil {
			return nil, err
		}

		return &animerecord.Target{ServiceID: nil, RecordingID: new(id), Library: nil}, nil
	default:
		return r.libraryPlaybackTarget(ctx, *libraryFileID)
	}
}

// libraryPlaybackTarget は、ライブラリのファイル globalID の放送を、報告の対象にする (#2930)。ネットワークか、放送時間の決まった番組を
// 読めなかったファイルは、記録の対象にせず errNotRecordable を返す。ファイルが消えたときも、プレイヤーに送るのをやめさせるため同じにする。
func (r *Resolver) libraryPlaybackTarget(ctx context.Context, globalID string) (*animerecord.Target, error) {
	_, ref, err := ParseLibraryFileID(globalID)
	if err != nil {
		return nil, NewError(CodeBadUserInput, err.Error())
	}
	b, err := r.librarySource.Broadcast(ctx, ref)
	if errors.Is(err, medialib.ErrNotFound) || errors.Is(err, filelib.ErrNotAFile) || errors.Is(err, filelib.ErrNoBroadcast) {
		return nil, errNotRecordable
	}
	if err != nil {
		return nil, err
	}
	if b.NetworkID == nil || b.Program == nil || b.Program.Start == nil || b.Program.Duration == nil || *b.Program.Duration <= 0 {
		return nil, errNotRecordable
	}

	return &animerecord.Target{ServiceID: nil, RecordingID: nil, Library: &anime.LibraryBroadcast{
		ServiceID: int64(*b.NetworkID)*serviceIDBase + int64(b.ServiceID),
		StartAt:   *b.Program.Start, EndAt: b.Program.Start.Add(*b.Program.Duration), Name: b.Program.Name,
	}}, nil
}

// toIntervals は、プレイヤーが送った区間を、usecase の形にする。
func toIntervals(input []*model.PlaybackIntervalInput) ([]*animerecord.Interval, error) {
	if len(input) > animerecord.MaxReportedIntervals {
		return nil, NewError(CodeBadUserInput, "too many intervals")
	}
	intervals := make([]*animerecord.Interval, 0, len(input))
	for _, interval := range input {
		intervals = append(intervals, &animerecord.Interval{From: interval.From, To: interval.To})
	}

	return intervals, nil
}

// animeRecordError は、記録のエラーを、エラーコードを持つエラーにする。
func animeRecordError(err error) error {
	switch {
	case errors.Is(err, animerecord.ErrInvalidApp), errors.Is(err, animerecord.ErrInvalidSettings), errors.Is(err, animerecord.ErrInvalidImportToken),
		errors.Is(err, animerecord.ErrInvalidReport), errors.Is(err, animerecord.ErrUnknownDestination):
		return NewError(CodeBadUserInput, err.Error())
	case errors.Is(err, animerecord.ErrUnavailable):
		return NewError(CodeConflict, "anime records are not available; ask an administrator to enable them")
	case errors.Is(err, animerecord.ErrSessionRequired):
		return NewError(CodeForbidden, "a browser session is required to connect")
	case errors.Is(err, animerecord.ErrNotConnected):
		return NewError(CodeNotFound, "the destination is not connected")
	case errors.Is(err, secretbox.ErrDecrypt):
		// アプリの秘密キーを変えると、保存したシークレットやトークンを読めなくなる。内容は返さない。
		return NewError(CodeConflict, "the saved secret cannot be decrypted; register it again")
	default:
		return err
	}
}

// maxRecordTitleRunes は、手で記録するときに受け取る作品名の長さの上限。
const maxRecordTitleRunes = 200

// recordAnimeEpisodes は、ログイン中のユーザーが手で選んだエピソードを、連携した記録先ごとに記録するジョブを入れる (#1232)。
func (r *Resolver) recordAnimeEpisodes(ctx context.Context, input *model.RecordAnimeEpisodesInput) (bool, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return false, err
	}
	target, err := r.manualTarget(ctx, input)
	if err != nil {
		return false, err
	}
	if r.animeRecords == nil {
		return false, NewError(CodeConflict, "anime records are not available")
	}
	if err := r.animeRecords.RecordManually(ctx, r.db, r.jobs, principal.UserID, target); err != nil {
		switch {
		case errors.Is(err, animerecord.ErrNothingToRecord):
			return false, NewError(CodeBadUserInput, err.Error())
		case errors.Is(err, animerecord.ErrAlreadyRecorded):
			return false, NewError(CodeConflict, err.Error())
		default:
			return false, animeRecordError(err)
		}
	}

	return true, nil
}

// recordAnimeEpisodesNow は、ログイン中のユーザーが手で選んだエピソードを、連携した記録先ごとに、その場で記録して結果を返す (#2920)。
// recordAnimeEpisodes と違い、管理者が連携を無効にしていれば、記録済みと見分けられるよう、FORBIDDEN を返す。
func (r *Resolver) recordAnimeEpisodesNow(ctx context.Context, input *model.RecordAnimeEpisodesInput) (*model.AnimeManualRecordResult, error) {
	principal, err := viewer(ctx)
	if err != nil {
		return nil, err
	}
	target, err := r.manualTarget(ctx, input)
	if err != nil {
		return nil, err
	}
	if r.animeRecords == nil {
		return nil, NewError(CodeForbidden, "anime records are not available")
	}
	result, err := r.animeRecords.RecordManuallyNow(ctx, r.db, r.jobs, principal.UserID, target)
	if err != nil {
		switch {
		case errors.Is(err, animerecord.ErrNothingToRecord):
			return nil, NewError(CodeBadUserInput, err.Error())
		case errors.Is(err, animerecord.ErrAlreadyRecorded):
			return nil, NewError(CodeConflict, err.Error())
		case errors.Is(err, animerecord.ErrUnavailable):
			return nil, NewError(CodeForbidden, "anime records are not available; ask an administrator to enable them")
		default:
			return nil, animeRecordError(err)
		}
	}
	destinations := make([]*model.AnimeManualRecordDestination, 0, len(result.Destinations))
	for _, d := range result.Destinations {
		destinations = append(destinations, &model.AnimeManualRecordDestination{
			Destination: d.Destination, Recorded: d.Recorded, Failed: d.Failed, Queued: d.Queued,
			URL: nonEmpty(d.URL), Reason: nonEmpty(d.Reason),
		})
	}

	return &model.AnimeManualRecordResult{Destinations: destinations}, nil
}

// manualTarget は、手で記録するエピソードの入力を、usecase の形にする。番組、録画、作品のどれか 1 つを受け付ける。
func (r *Resolver) manualTarget(ctx context.Context, input *model.RecordAnimeEpisodesInput) (*animerecord.ManualTarget, error) {
	given := 0
	for _, set := range []bool{input.Program != nil, input.Recording != nil, input.Tid != nil} {
		if set {
			given++
		}
	}
	if given != 1 {
		return nil, NewError(CodeBadUserInput, "exactly one of program, recording and tid is required")
	}
	switch {
	case input.Program != nil:
		node, err := (&queryResolver{r}).Node(ctx, *input.Program)
		if err != nil {
			return nil, err
		}
		program, ok := node.(*model.Program)
		if !ok {
			return nil, NewError(CodeBadUserInput, "program must be a program ID")
		}

		return &animerecord.ManualTarget{
			Program: &animerecord.ManualProgram{ServiceID: program.ServiceKey, StartAt: program.StartAt, Name: program.Name}, RecordingID: nil, Work: nil,
		}, nil
	case input.Recording != nil:
		id, err := parseRecordingID(*input.Recording)
		if err != nil {
			return nil, err
		}

		return &animerecord.ManualTarget{Program: nil, RecordingID: &id, Work: nil}, nil
	default:
		tid := *input.Tid
		if tid <= 0 || tid > math.MaxInt32 || input.Episode == nil {
			return nil, NewError(CodeBadUserInput, "tid and episode are required")
		}
		title := ""
		if input.Title != nil {
			title = strings.TrimSpace(*input.Title)
		}
		if utf8.RuneCountInString(title) > maxRecordTitleRunes {
			return nil, NewError(CodeBadUserInput, "title is too long")
		}

		return &animerecord.ManualTarget{
			Program: nil, RecordingID: nil, Work: &animerecord.ManualWork{TID: int32(tid), Number: *input.Episode, Title: title},
		}, nil
	}
}

// animeImportToken は、作品 ID の対応を作るための Annict のトークンの様子を返す (#1223)。
func (r *Resolver) animeImportToken(ctx context.Context) (*model.AnimeImportToken, error) {
	service, err := r.animeRecordService()
	if err != nil {
		return nil, err
	}
	status, err := service.ImportToken(ctx, r.db)
	if err != nil {
		return nil, err
	}

	return &model.AnimeImportToken{Configured: status.Configured, UpdatedAt: status.UpdatedAt}, nil
}
