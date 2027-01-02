package anime

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// LibraryBroadcast は、ライブラリのファイル (設計書 5.8) の放送。ファイルの中から読んだ放送の情報のうち、照合に使うもの (#2930)。
type LibraryBroadcast struct {
	// ServiceID は、放送のサービス ID (network_id * 100000 + sid)。Kotatsu のサービスがない局のこともある。
	ServiceID int64 `json:"serviceId"`
	// StartAt と EndAt は、ファイルの中の番組 (EIT) の放送時間。
	StartAt time.Time `json:"startAt"`
	EndAt   time.Time `json:"endAt"`
	// Name は、番組名。しょぼいカレンダーで引けなければ、解析して結びつける。
	Name string `json:"name"`
}

// LibraryMatch は、ライブラリのファイルの放送を照合したか (#2930)。
type LibraryMatch int

const (
	// LibraryUnmatched は、まだ照合していないことを表す。
	LibraryUnmatched LibraryMatch = iota
	// LibraryProgramMatched は、ファイルの放送は照合していないが、同じ放送の番組を照合していることを表す。番組の結びつきは、番組が
	// 番組表と過去の番組から消えると消えるので、ファイルの放送の結びつきにコピーしておく。
	LibraryProgramMatched
	// LibraryMatched は、ファイルの放送を照合したことを表す。
	LibraryMatched
)

// LibraryEpisodes は、ライブラリのファイルの放送 (serviceID, startAt) に結びついたエピソードを、放送の順に返す (#2930)。
// ファイルの放送を照合していれば、その結びつきを、なければ同じ放送の番組の結びつきを返す。どちらもなければ、空と LibraryUnmatched を返す。
func LibraryEpisodes(ctx context.Context, db sqlc.DBTX, serviceID int64, startAt time.Time) ([]*LinkedEpisode, LibraryMatch, error) {
	q := sqlc.New(db)
	library, err := q.LibraryAnimeMatchExists(ctx, sqlc.LibraryAnimeMatchExistsParams{ServiceID: serviceID, StartAt: startAt})
	if err != nil {
		return nil, LibraryUnmatched, fmt.Errorf("failed to read the anime match of the library broadcast: %w", err)
	}
	if library {
		rows, err := q.ListLibraryAnimeEpisodes(ctx, sqlc.ListLibraryAnimeEpisodesParams{ServiceID: serviceID, StartAt: startAt})
		if err != nil {
			return nil, LibraryUnmatched, fmt.Errorf("failed to list the anime episodes of the library broadcast: %w", err)
		}
		episodes := make([]*Episode, 0, len(rows))
		for _, row := range rows {
			episodes = append(episodes, &Episode{
				Source: row.Source, TID: row.SyobocalTid, PID: row.SyobocalPid, CountStart: row.CountStart, CountEnd: row.CountEnd,
				Subtitle: row.Subtitle, First: row.IsFirst, Last: row.IsLast, Rerun: row.IsRerun,
			})
		}
		linkedEpisodes, err := linked(ctx, db, episodes)

		return linkedEpisodes, LibraryMatched, err
	}
	program, err := q.ProgramAnimeMatchExists(ctx, sqlc.ProgramAnimeMatchExistsParams{ServiceID: serviceID, StartAt: startAt})
	if err != nil {
		return nil, LibraryUnmatched, fmt.Errorf("failed to read the anime match of the program: %w", err)
	}
	if !program {
		return []*LinkedEpisode{}, LibraryUnmatched, nil
	}
	episodes, err := ProgramEpisodes(ctx, db, serviceID, startAt)

	return episodes, LibraryProgramMatched, err
}

// libraryMatchPeriod は、ライブラリのファイルの放送を照合し直す間隔。しょぼいカレンダーに問い合わせられなかった放送を、
// 再生した区間の報告 (30 秒ごと) のたびに照合し直さないようにする。
const libraryMatchPeriod = time.Hour

// EnqueueLibraryMatchTx は、tx の中で、ライブラリのファイルの放送 broadcast を照合するジョブを入れる (#2930)。
// 同じ放送のジョブは、終えたものも含めて、1 時間に 1 回までにする。照合できずに終えたジョブの後も、1 時間は入れない。
func EnqueueLibraryMatchTx(ctx context.Context, tx pgx.Tx, inserter Inserter, broadcast *LibraryBroadcast) error {
	args := MatchArgs{Mode: MatchModeLibrary, Library: broadcast, Request: ""}
	opts := &river.InsertOpts{UniqueOpts: river.UniqueOpts{
		ByArgs: true, ByPeriod: libraryMatchPeriod, ByState: rivertype.UniqueOptsByStateDefault(),
	}}
	if _, err := inserter.InsertManyTx(ctx, tx, []river.InsertManyParams{{Args: args, InsertOpts: opts}}); err != nil {
		return fmt.Errorf("failed to enqueue the anime match of the library broadcast: %w", err)
	}

	return nil
}

// MatchLibrary は、ライブラリのファイルの放送 broadcast を照合し、結びつきを書く (#2930)。
// 同じ放送の番組の結びつきを確定させていれば、その結びつきをコピーする。番組が番組表と過去の番組から消えても、結びつきを残すためである。
// なければ、インポートした録画 (MatchImported) と同じく、放送のサービスと開始時刻で照合する。Kotatsu のサービスがない局や、
// しょぼいカレンダーの ChID に対応しないサービスの放送は、番組名を解析して結びつける。
// しょぼいカレンダーに問い合わせられなければ、照合したことにせず、1 時間たった後の報告に回す (EnqueueLibraryMatchTx)。
func (m *Matcher) MatchLibrary(ctx context.Context, broadcast *LibraryBroadcast) (*MatchResult, error) {
	result := new(MatchResult)
	enabled, err := m.enabled(ctx)
	if err != nil {
		return nil, err
	}
	if !enabled {
		result.Disabled = true

		return result, nil
	}
	q := sqlc.New(m.db)
	matched, err := q.LibraryAnimeMatchExists(ctx, sqlc.LibraryAnimeMatchExistsParams{ServiceID: broadcast.ServiceID, StartAt: broadcast.StartAt})
	if err != nil {
		return nil, fmt.Errorf("failed to read the anime match of the library broadcast: %w", err)
	}
	if matched {
		return result, nil
	}
	now := m.clock.Now()
	copied, err := m.copyLibrary(ctx, broadcast, now)
	if err != nil {
		return nil, err
	}
	if copied {
		result.Programs = 1

		return result, nil
	}
	channels, err := m.channels(ctx)
	if err != nil {
		return nil, err
	}
	channelID := channels.ids[broadcast.ServiceID]
	// 終わりが壊れていて、問い合わせる日が多すぎるファイルは、インポートした録画と同じく、番組名の解析で照合する (#1417)。
	if channelID != 0 && dayCount(broadcast.StartAt, broadcast.EndAt) > maxImportedDays {
		channelID = 0
	}
	t := &target{
		serviceID: broadcast.ServiceID, eventID: 0, startAt: broadcast.StartAt, endAt: broadcast.EndAt, name: broadcast.Name,
		series: nil, sharedFrom: 0, channelID: channelID, fetchedAfter: broadcast.EndAt, recordingID: uuid.Nil(), library: true, archived: false,
	}
	if err := m.match(ctx, []*target{t}, true, result); err != nil {
		return nil, err
	}

	return result, nil
}

// copyLibrary は、ライブラリのファイルの放送と同じ番組の結びつきを確定させていれば、その結びつきをコピーし、true を返す。
func (m *Matcher) copyLibrary(ctx context.Context, broadcast *LibraryBroadcast, now time.Time) (bool, error) {
	matched, err := sqlc.New(m.db).ProgramAnimeMatchFinalized(ctx, sqlc.ProgramAnimeMatchFinalizedParams{
		ServiceID: broadcast.ServiceID, StartAt: broadcast.StartAt,
	})
	if err != nil {
		return false, fmt.Errorf("failed to read the anime match of the program: %w", err)
	}
	if !matched {
		return false, nil
	}

	return true, pgx.BeginFunc(ctx, m.db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if err := m.resetLibrary(ctx, q, broadcast.ServiceID, broadcast.StartAt, now); err != nil {
			return err
		}
		if err := q.CopyProgramAnimeEpisodesToLibrary(ctx, sqlc.CopyProgramAnimeEpisodesToLibraryParams{
			ServiceID: broadcast.ServiceID, StartAt: broadcast.StartAt,
		}); err != nil {
			return fmt.Errorf("failed to copy the anime episodes to the library broadcast: %w", err)
		}

		return nil
	})
}

// writeLibrary は、ライブラリのファイルの放送 (serviceID, startAt) の結びつきを episodes で入れ替える。
func (m *Matcher) writeLibrary(ctx context.Context, serviceID int64, startAt time.Time, episodes []*Episode, now time.Time) error {
	return pgx.BeginFunc(ctx, m.db, func(tx pgx.Tx) error {
		q := sqlc.New(tx)
		if err := m.resetLibrary(ctx, q, serviceID, startAt, now); err != nil {
			return err
		}
		for i, episode := range episodes[:min(len(episodes), maxEpisodes)] {
			if err := q.InsertLibraryAnimeEpisode(ctx, sqlc.InsertLibraryAnimeEpisodeParams{
				ServiceID: serviceID, StartAt: startAt, Position: int16(min(i, maxEpisodes)), Source: episode.Source,
				SyobocalTid: episode.TID, SyobocalPid: episode.PID, CountStart: episode.CountStart, CountEnd: episode.CountEnd,
				Subtitle: episode.Subtitle, IsFirst: episode.First, IsLast: episode.Last, IsRerun: episode.Rerun,
			}); err != nil {
				return fmt.Errorf("failed to save a library anime episode: %w", err)
			}
		}

		return nil
	})
}

// resetLibrary は、ライブラリのファイルの放送を照合したことを記録し、前の結びつきのエピソードを消す。
func (m *Matcher) resetLibrary(ctx context.Context, q *sqlc.Queries, serviceID int64, startAt, now time.Time) error {
	if err := q.UpsertLibraryAnimeMatch(ctx, sqlc.UpsertLibraryAnimeMatchParams{ServiceID: serviceID, StartAt: startAt, Now: now}); err != nil {
		return fmt.Errorf("failed to save the library anime match: %w", err)
	}
	if err := q.DeleteLibraryAnimeEpisodes(ctx, sqlc.DeleteLibraryAnimeEpisodesParams{ServiceID: serviceID, StartAt: startAt}); err != nil {
		return fmt.Errorf("failed to delete the library anime episodes: %w", err)
	}

	return nil
}
