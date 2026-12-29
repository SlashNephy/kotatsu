// Package dramalibrary は、ユーザーが見ているドラマの作品と見たエピソードを持ち、ドラマの視聴管理の画面 (/drama) に並べる
// (#1652、設計書 3.9)。作品とエピソードは、番組と録画に結びついた TMDB の作品とエピソード (#1651) を使う。
package dramalibrary

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/anime"
	"github.com/SlashNephy/kotatsu/internal/usecase/animerecord"
	"github.com/SlashNephy/kotatsu/internal/usecase/drama"
	"github.com/SlashNephy/kotatsu/internal/usecase/dramarecord"
	"github.com/SlashNephy/kotatsu/internal/usecase/settings"
)

const (
	// StatusWatching、StatusWannaWatch、StatusCompleted は、見ている作品の状態 (見ている、見たい、見た)。
	// 見た作品は視聴管理の画面に並べない。
	StatusWatching   = "watching"
	StatusWannaWatch = "wanna_watch"
	StatusCompleted  = "completed"

	// SourcePlayback は、プレイヤーで見た割合から付けた見たエピソード。SourceManual は、ユーザーが手で付けた見たエピソード。
	SourcePlayback = "playback"
	SourceManual   = "manual"
)

var (
	// ErrUnavailable は、管理者が TMDB との連携を無効にしていることを表す。
	ErrUnavailable = errors.New("drama linking is disabled")
	// ErrNotLinked は、作品が、どの番組にも録画にも結びついていないことを表す。
	ErrNotLinked = errors.New("the TMDB series is not linked to any program or recording")
	// ErrInvalidEpisode は、作品、シーズン、エピソードの番号が正しくないことを表す。
	ErrInvalidEpisode = errors.New("invalid TMDB series, season or episode number")
	// ErrInvalidStatus は、見ている作品の状態が正しくないことを表す。
	ErrInvalidStatus = errors.New("invalid drama watch status")
)

// Database は、トランザクションを張れる DB。*pgxpool.Pool が満たす。
type Database interface {
	sqlc.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// available は、管理者が TMDB との連携を有効にしていなければ ErrUnavailable を返す。
func available(ctx context.Context, db sqlc.DBTX) error {
	system, err := settings.Load(ctx, db)
	if err != nil {
		return err
	}
	if !system.DramaLinkingEnabled {
		return ErrUnavailable
	}

	return nil
}

// SetStatus は、ユーザー userID の見ている作品に、TMDB の作品 seriesID を、状態 status で足すか、状態を変える。status が空なら外す。
// 足せるのは、番組か録画に結びついた作品だけにする (番組と録画の詳細から足す。ID を手で入れて、名前の分からない作品を増やさない)。
// 管理者が連携を無効にしていれば ErrUnavailable を、結びつきのない作品なら ErrNotLinked を返す。外すのは、結びつきがなくてもできる。
func SetStatus(ctx context.Context, db sqlc.DBTX, userID uuid.UUID, seriesID int32, status string, now time.Time) error {
	if seriesID <= 0 {
		return ErrInvalidEpisode
	}
	if err := available(ctx, db); err != nil {
		return err
	}
	q := sqlc.New(db)
	if status == "" {
		if _, err := q.DeleteDramaWatchlistEntry(ctx, sqlc.DeleteDramaWatchlistEntryParams{UserID: userID, TmdbSeriesID: seriesID}); err != nil {
			return fmt.Errorf("failed to remove the drama from the watchlist: %w", err)
		}

		return nil
	}
	if status != StatusWatching && status != StatusWannaWatch && status != StatusCompleted {
		return ErrInvalidStatus
	}
	linked, err := q.DramaSeriesLinked(ctx, seriesID)
	if err != nil {
		return fmt.Errorf("failed to check the drama links: %w", err)
	}
	if !linked {
		return ErrNotLinked
	}
	if err := q.UpsertDramaWatchlistEntry(ctx, sqlc.UpsertDramaWatchlistEntryParams{
		UserID: userID, TmdbSeriesID: seriesID, Status: status, Now: now,
	}); err != nil {
		return fmt.Errorf("failed to save the drama watchlist: %w", err)
	}

	return nil
}

// Status は、ユーザー userID の、TMDB の作品 seriesID の状態を返す。見ている作品に入れていなければ空を返す。
func Status(ctx context.Context, db sqlc.DBTX, userID uuid.UUID, seriesID int32) (string, error) {
	status, err := sqlc.New(db).GetDramaWatchlistStatus(ctx, sqlc.GetDramaWatchlistStatusParams{UserID: userID, TmdbSeriesID: seriesID})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("failed to get the drama watch status: %w", err)
	}

	return status, nil
}

// SeriesName は、TMDB の作品 seriesID の名前 (日本語) と元の言語の名前を、TMDB のキャッシュから返す。キャッシュになければ nil を返す
// (TMDB には問い合わせない)。
func SeriesName(ctx context.Context, db sqlc.DBTX, seriesID int32) (*string, *string, error) {
	series, err := sqlc.New(db).GetTMDBSeries(ctx, seriesID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("failed to get the TMDB series: %w", err)
	}

	return nonEmpty(series.Name), nonEmpty(series.OriginalName), nil
}

// Episode は、TMDB の作品のエピソード 1 つ。
type Episode struct {
	SeriesID int32
	Season   int32
	Number   int32
}

// valid は、作品、シーズン、エピソードの番号が、結びつきと同じ範囲にあるかどうかを返す。
func (e *Episode) valid() bool {
	return e.SeriesID > 0 && e.Season >= 0 && e.Number > 0
}

// SetWatched は、ユーザー userID が、エピソード episode を見たことを手で付けるか (watched が true)、外す (false)。
// 見たことにしたエピソードは、後からプレイヤーで見ても、付け直さない。付けられるのは、番組か録画に結びついた作品のエピソードだけにする
// (配信で見たエピソードも付けられるよう、エピソードそのものの結びつきは求めない)。外すのは、結びつきがなくてもできる。
// 外したエピソードは、もう一度割合まで見たら、また見たエピソードにする (設計書 3.9)。
// 管理者が連携を無効にしていれば ErrUnavailable を、番号が正しくなければ ErrInvalidEpisode を、結びつきのない作品なら ErrNotLinked を返す。
func SetWatched(ctx context.Context, db Database, userID uuid.UUID, episode *Episode, watched bool, now time.Time) error {
	if !episode.valid() {
		return ErrInvalidEpisode
	}
	if err := available(ctx, db); err != nil {
		return err
	}
	if !watched {
		return unwatch(ctx, db, userID, episode, now)
	}
	q := sqlc.New(db)
	linked, err := q.DramaSeriesLinked(ctx, episode.SeriesID)
	if err != nil {
		return fmt.Errorf("failed to check the drama links: %w", err)
	}
	if !linked {
		return ErrNotLinked
	}
	if _, err := q.InsertDramaWatchedEpisode(ctx, sqlc.InsertDramaWatchedEpisodeParams{
		UserID: userID, TmdbSeriesID: episode.SeriesID, SeasonNumber: episode.Season, EpisodeNumber: episode.Number,
		Source: SourceManual, Now: now,
	}); err != nil {
		return fmt.Errorf("failed to insert the watched drama episode: %w", err)
	}

	return completeIfFinished(ctx, q, userID, episode.SeriesID, now)
}

// unwatch は、エピソード episode を見たことを取り消し、そのエピソードに結びついた番組の見た区間も消す。区間を残すと、同じ番組を少し
// 再生しただけで、前に見た分と合わせて割合に届き、見たエピソードに戻る。
func unwatch(ctx context.Context, db Database, userID uuid.UUID, episode *Episode, now time.Time) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		// 見た区間を先に消す。同じ番組の報告 (Report) も区間の行を先にロックするので、報告の途中なら終わるのを待ち、
		// その報告が付けた見たエピソードと作品の状態も、この後で読んで取り消せる。まだ区間のない番組の初めの報告とは待ち合わせない。
		if err := q.DeleteDramaEpisodeWatchProgress(ctx, sqlc.DeleteDramaEpisodeWatchProgressParams{
			UserID: userID, TmdbSeriesID: episode.SeriesID, SeasonNumber: episode.Season, EpisodeNumber: episode.Number,
		}); err != nil {
			return fmt.Errorf("failed to delete the watch progress of the drama episode: %w", err)
		}
		wasFinished, err := finished(ctx, q, userID, episode.SeriesID, now)
		if err != nil {
			return err
		}
		if _, err := q.DeleteDramaWatchedEpisode(ctx, sqlc.DeleteDramaWatchedEpisodeParams{
			UserID: userID, TmdbSeriesID: episode.SeriesID, SeasonNumber: episode.Season, EpisodeNumber: episode.Number,
		}); err != nil {
			return fmt.Errorf("failed to delete the watched drama episode: %w", err)
		}

		return reopenIfUnfinished(ctx, q, userID, episode.SeriesID, wasFinished, now)
	})
}

// finished は、ユーザー userID が、作品 seriesID の最後のシーズンの最後のエピソードまで見たかどうかを返す。
// 視聴管理の画面で次に見るエピソードがなくなるときと同じ決まり (見たエピソードのうち特別編を除く最も後のエピソードが、TMDB のキャッシュにある最後のシーズンの
// 最後のエピソード) にする。最後のエピソードが分からないシーズンでは、見終えたとしない。
// 放送中の作品は、TMDB のエピソードの一覧が放送に合わせて足されるので、そのエピソードより後のエピソードか、エピソードの分からない番組がこれから放送されるなら、
// 見終えたとしない。
func finished(ctx context.Context, q *sqlc.Queries, userID uuid.UUID, seriesID int32, now time.Time) (bool, error) {
	rows, err := q.ListDramaWatchedEpisodesOf(ctx, sqlc.ListDramaWatchedEpisodesOfParams{UserID: userID, TmdbSeriesID: seriesID})
	if err != nil {
		return false, fmt.Errorf("failed to list the watched drama episodes: %w", err)
	}
	var last *sqlc.ListDramaWatchedEpisodesOfRow
	for i := range rows {
		// 行はシーズンとエピソードの順に並ぶので、特別編を除く最後の行が最も後のエピソードになる。
		if rows[i].SeasonNumber > 0 {
			last = &rows[i]
		}
	}
	if last == nil {
		return false, nil
	}
	c, err := loadCache(ctx, q, []int32{seriesID})
	if err != nil {
		return false, err
	}

	if c.lastNumber(seriesID, last.SeasonNumber) == 0 || c.nextEpisode(seriesID, last.SeasonNumber, last.EpisodeNumber) != nil {
		return false, nil
	}
	later, err := q.DramaHasLaterBroadcast(ctx, sqlc.DramaHasLaterBroadcastParams{
		TmdbSeriesID: seriesID, Now: now, SeasonNumber: last.SeasonNumber, EpisodeNumber: last.EpisodeNumber,
	})
	if err != nil {
		return false, fmt.Errorf("failed to check the later drama broadcasts: %w", err)
	}

	return !later, nil
}

// completeIfFinished は、見ている作品 seriesID を、最後のシーズンの最後のエピソードまで見ていれば、見た作品にする。
// 見たい作品と、見ている作品に入れていない作品は変えない。
func completeIfFinished(ctx context.Context, q *sqlc.Queries, userID uuid.UUID, seriesID int32, now time.Time) error {
	done, err := finished(ctx, q, userID, seriesID, now)
	if err != nil || !done {
		return err
	}
	if _, err := q.UpdateDramaWatchlistStatus(ctx, sqlc.UpdateDramaWatchlistStatusParams{
		UserID: userID, TmdbSeriesID: seriesID, FromStatus: StatusWatching, ToStatus: StatusCompleted, Now: now,
	}); err != nil {
		return fmt.Errorf("failed to complete the drama: %w", err)
	}

	return nil
}

// reopenIfUnfinished は、見た作品 seriesID を、最後のエピソードまで見ていなければ、見ている作品に戻す。見たことを外す前に見終えていたとき
// (wasFinished) だけ戻す。手で「見た」にした作品は、見終えていないエピソードの取り消しでは戻さない。
func reopenIfUnfinished(ctx context.Context, q *sqlc.Queries, userID uuid.UUID, seriesID int32, wasFinished bool, now time.Time) error {
	if !wasFinished {
		return nil
	}
	done, err := finished(ctx, q, userID, seriesID, now)
	if err != nil || done {
		return err
	}
	if _, err := q.UpdateDramaWatchlistStatus(ctx, sqlc.UpdateDramaWatchlistStatusParams{
		UserID: userID, TmdbSeriesID: seriesID, FromStatus: StatusCompleted, ToStatus: StatusWatching, Now: now,
	}); err != nil {
		return fmt.Errorf("failed to reopen the drama: %w", err)
	}

	return nil
}

// Watched は、ユーザー userID が、エピソード episode を見たかどうかを返す。
func Watched(ctx context.Context, db sqlc.DBTX, userID uuid.UUID, episode *Episode) (bool, error) {
	watched, err := sqlc.New(db).DramaEpisodeWatched(ctx, sqlc.DramaEpisodeWatchedParams{
		UserID: userID, TmdbSeriesID: episode.SeriesID, SeasonNumber: episode.Season, EpisodeNumber: episode.Number,
	})
	if err != nil {
		return false, fmt.Errorf("failed to check the watched drama episode: %w", err)
	}

	return watched, nil
}

// watchedProgram は、見た区間を足す、TMDB のエピソードに結びついた番組。
type watchedProgram struct {
	serviceID int64
	startAt   time.Time
	endAt     time.Time
	name      string
	episode   *Episode
}

// Report は、ユーザー userID のプレイヤーが、target を実際に再生した区間 intervals を、エピソードに結びついたドラマの番組ごとに足す。
// 番組の長さのうち、ユーザーが決めた割合 (見たドラマの記録の設定。既定は 20%。アニメの割合とは別。#1649) を見たら、番組に結びついたエピソードを、
// 見たエピソードにする (設計書 3.9)。
// 見た区間は、アニメの記録と同じ行に持ち、同じ判定 (設計書 3.8) で決める。見ている作品に入れていない作品のエピソードも、見たエピソードにする。
// 見たエピソードにした番組は、ユーザーが連携した Simkl などの記録先に、番組とエピソードと記録先の組で 1 回だけ記録する (#1649)。記録は inserter で入れる
// ジョブで送る。管理者が連携を無効にしていれば、何もせずに false を返す。
func Report(
	ctx context.Context, db Database, inserter anime.Inserter, userID uuid.UUID, target *animerecord.Target, intervals []*animerecord.Interval,
	now time.Time,
) (bool, error) {
	spans, err := animerecord.NewPlayedSpans(intervals, now)
	if err != nil {
		return false, err
	}
	if err := available(ctx, db); err != nil {
		if errors.Is(err, ErrUnavailable) {
			return false, nil
		}

		return false, err
	}
	if spans.Empty() {
		return true, nil
	}
	programs, err := watchedPrograms(ctx, db, target, spans)
	if err != nil {
		return false, err
	}
	if len(programs) == 0 {
		return true, nil
	}
	percent, err := ThresholdPercent(ctx, db, userID)
	if err != nil {
		return false, err
	}
	for _, p := range programs {
		if err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
			reached, err := animerecord.AddPlayed(ctx, tx, userID, p.serviceID, p.startAt, p.endAt, spans, percent, now)
			if err != nil || !reached {
				return err
			}
			qtx := sqlc.New(tx)
			if _, err := qtx.InsertDramaWatchedEpisode(ctx, sqlc.InsertDramaWatchedEpisodeParams{
				UserID: userID, TmdbSeriesID: p.episode.SeriesID, SeasonNumber: p.episode.Season, EpisodeNumber: p.episode.Number,
				Source: SourcePlayback, Now: now,
			}); err != nil {
				return fmt.Errorf("failed to insert the watched drama episode: %w", err)
			}
			if err := completeIfFinished(ctx, qtx, userID, p.episode.SeriesID, now); err != nil {
				return err
			}

			return dramarecord.InsertRecords(ctx, tx, inserter, userID, &dramarecord.WatchedProgram{
				ServiceID: p.serviceID, StartAt: p.startAt, Name: p.name,
				SeriesID: p.episode.SeriesID, Season: p.episode.Season, Number: p.episode.Number,
			}, now)
		}); err != nil {
			return false, err
		}
	}

	return true, nil
}

// watchedPrograms は、見た区間 spans に重なる、TMDB のエピソードに結びついた番組を返す。
// ライブ視聴は、サービスの番組のうち区間に重なるものを、録画の再生は、録画した番組 (録画にコピーした結びつき) を、
// ライブラリのファイルの再生は、同じ放送の番組を返す。
func watchedPrograms(ctx context.Context, db sqlc.DBTX, target *animerecord.Target, spans *animerecord.PlayedSpans) ([]*watchedProgram, error) {
	q := sqlc.New(db)
	programs := []*watchedProgram{}
	switch {
	case target.ServiceID != nil:
		since, until := spans.Range()
		rows, err := q.ListLiveProgramsInRange(ctx, sqlc.ListLiveProgramsInRangeParams{ServiceID: *target.ServiceID, Since: since, Until: until})
		if err != nil {
			return nil, fmt.Errorf("failed to list the programs: %w", err)
		}
		keys := make([]drama.ProgramStart, 0, len(rows))
		for _, row := range rows {
			keys = append(keys, drama.ProgramStart{ServiceID: row.ServiceID, StartAt: row.StartAt})
		}
		linked, err := drama.ListProgramEpisodes(ctx, db, keys)
		if err != nil {
			return nil, err
		}
		for i, row := range rows {
			if episode := episodeOf(linked[i]); episode != nil {
				programs = append(programs, &watchedProgram{serviceID: row.ServiceID, startAt: row.StartAt, endAt: row.EndAt, name: row.Name, episode: episode})
			}
		}
	case target.RecordingID != nil:
		row, err := q.GetRecordingProgram(ctx, *target.RecordingID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("%w: recording not found", animerecord.ErrInvalidReport)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to get the recording: %w", err)
		}
		linked, err := drama.ListRecordingEpisodes(ctx, db, []uuid.UUID{row.ID})
		if err != nil {
			return nil, err
		}
		if episode := episodeOf(linked[0]); episode != nil {
			programs = append(programs, &watchedProgram{serviceID: row.ServiceID, startAt: row.StartAt, endAt: row.EndAt, name: row.Name, episode: episode})
		}
	case target.Library != nil:
		// ライブラリのファイルの放送 (#2930) は、同じ放送の番組の結びつきが残っていれば、それを使う。ファイルの中の番組の情報には
		// ジャンルがなく、ドラマかを決められないので、TMDB への照合はしない。
		b := target.Library
		linked, err := drama.ListProgramEpisodes(ctx, db, []drama.ProgramStart{{ServiceID: b.ServiceID, StartAt: b.StartAt}})
		if err != nil {
			return nil, err
		}
		if episode := episodeOf(linked[0]); episode != nil {
			programs = append(programs, &watchedProgram{serviceID: b.ServiceID, startAt: b.StartAt, endAt: b.EndAt, name: b.Name, episode: episode})
		}
	default:
		return nil, fmt.Errorf("%w: no target", animerecord.ErrInvalidReport)
	}

	return programs, nil
}

// episodeOf は、結びついた作品とエピソードを、Episode にする。結びついていないか、エピソードまで決まっていなければ nil を返す。
func episodeOf(linked *drama.LinkedEpisode) *Episode {
	if linked == nil || linked.SeasonNumber == nil || linked.EpisodeNumber == nil {
		return nil
	}

	return &Episode{SeriesID: linked.SeriesID, Season: *linked.SeasonNumber, Number: *linked.EpisodeNumber}
}
