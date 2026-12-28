package anime

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// LinkedEpisode は、番組や録画に結びついたエピソードと、その作品 (設計書 3.8)。
type LinkedEpisode struct {
	*Episode

	// Works は、TID に対応する作品。対応がなければ空。
	Works []*Work
}

// ProgramEpisodes は、番組 (serviceID, startAt) に結びついたエピソードを、放送の順に返す。
func ProgramEpisodes(ctx context.Context, db sqlc.DBTX, serviceID int64, startAt time.Time) ([]*LinkedEpisode, error) {
	rows, err := sqlc.New(db).ListProgramAnimeEpisodes(ctx, sqlc.ListProgramAnimeEpisodesParams{
		ServiceIds: []int64{serviceID}, StartAts: []time.Time{startAt},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list the anime episodes of the program: %w", err)
	}
	episodes := make([]*Episode, 0, len(rows))
	for _, row := range rows {
		episodes = append(episodes, &Episode{
			Source: row.Source, TID: row.SyobocalTid, PID: row.SyobocalPid, CountStart: row.CountStart, CountEnd: row.CountEnd,
			Subtitle: row.Subtitle, First: row.IsFirst, Last: row.IsLast, Rerun: row.IsRerun,
		})
	}

	return linked(ctx, db, episodes)
}

// ProgramStart は、番組を指す、サービスと開始時刻の組。番組に結びついたエピソードは、この組で探す (設計書 3.8)。
type ProgramStart struct {
	ServiceID int64
	StartAt   time.Time
}

// ListProgramEpisodes は、programs の番組ごとに、結びついたエピソードを放送の順に返す。
// 番組表の番組ごとに問い合わせず、エピソードと作品を 1 回ずつまとめて問い合わせる。
// 結果は programs と同じ順に、同じ数だけ返す。結びついたエピソードがない番組では空にする。
func ListProgramEpisodes(ctx context.Context, db sqlc.DBTX, programs []ProgramStart) ([][]*LinkedEpisode, error) {
	result := make([][]*LinkedEpisode, 0, len(programs))
	if len(programs) == 0 {
		return result, nil
	}
	params := sqlc.ListProgramAnimeEpisodesParams{
		ServiceIds: make([]int64, 0, len(programs)),
		StartAts:   make([]time.Time, 0, len(programs)),
	}
	for _, program := range programs {
		params.ServiceIds = append(params.ServiceIds, program.ServiceID)
		params.StartAts = append(params.StartAts, program.StartAt)
	}
	rows, err := sqlc.New(db).ListProgramAnimeEpisodes(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list the anime episodes of the programs: %w", err)
	}
	episodes := make([]*Episode, 0, len(rows))
	for _, row := range rows {
		episodes = append(episodes, &Episode{
			Source: row.Source, TID: row.SyobocalTid, PID: row.SyobocalPid, CountStart: row.CountStart, CountEnd: row.CountEnd,
			Subtitle: row.Subtitle, First: row.IsFirst, Last: row.IsLast, Rerun: row.IsRerun,
		})
	}
	// 作品は、すべての番組の TID をまとめて 1 回で問い合わせる。linked は、エピソードと同じ順に返す。
	all, err := linked(ctx, db, episodes)
	if err != nil {
		return nil, err
	}
	// 時刻はマイクロ秒 (PostgreSQL の timestamptz の精度) で持ち、タイムゾーンの違いで外さない。
	type programKey struct {
		serviceID      int64
		startUnixMicro int64
	}
	byProgram := map[programKey][]*LinkedEpisode{}
	for i, row := range rows {
		key := programKey{serviceID: row.ServiceID, startUnixMicro: row.StartAt.UnixMicro()}
		byProgram[key] = append(byProgram[key], all[i])
	}
	for _, program := range programs {
		found := byProgram[programKey{serviceID: program.ServiceID, startUnixMicro: program.StartAt.UnixMicro()}]
		if found == nil {
			found = []*LinkedEpisode{}
		}
		result = append(result, found)
	}

	return result, nil
}

// RecordingEpisodes は、録画 recordingID に結びついたエピソードを、放送の順に返す。
func RecordingEpisodes(ctx context.Context, db sqlc.DBTX, recordingID uuid.UUID) ([]*LinkedEpisode, error) {
	rows, err := sqlc.New(db).ListRecordingAnimeEpisodes(ctx, recordingID)
	if err != nil {
		return nil, fmt.Errorf("failed to list the anime episodes of the recording: %w", err)
	}
	episodes := make([]*Episode, 0, len(rows))
	for _, row := range rows {
		episodes = append(episodes, &Episode{
			Source: row.Source, TID: row.SyobocalTid, PID: row.SyobocalPid, CountStart: row.CountStart, CountEnd: row.CountEnd,
			Subtitle: row.Subtitle, First: row.IsFirst, Last: row.IsLast, Rerun: row.IsRerun,
		})
	}

	return linked(ctx, db, episodes)
}

// linked は、エピソードに、TID に対応する作品を添える。作品は、使うときに作品 ID の対応から引く。
func linked(ctx context.Context, db sqlc.DBTX, episodes []*Episode) ([]*LinkedEpisode, error) {
	tids := []int32{}
	for _, episode := range episodes {
		if episode.TID != nil {
			tids = append(tids, *episode.TID)
		}
	}
	works, err := ListWorks(ctx, db, tids)
	if err != nil {
		return nil, err
	}
	result := make([]*LinkedEpisode, 0, len(episodes))
	for _, episode := range episodes {
		found := []*Work{}
		if episode.TID != nil {
			found = append(found, works[*episode.TID]...)
		}
		result = append(result, &LinkedEpisode{Episode: episode, Works: found})
	}

	return result, nil
}
