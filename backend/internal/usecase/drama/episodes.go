package drama

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"uuid"

	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/infra/tmdb"
)

// LinkedEpisode は、番組や録画に結びついた TMDB の作品とエピソード (設計書 3.9)。作品とエピソードの名前は、TMDB から引いたキャッシュから読み、
// キャッシュがなければ (引く前や、6 か月で消した後) nil にする。
type LinkedEpisode struct {
	SeriesID int32
	// SeriesName と SeriesOriginalName は、作品の名前 (日本語) と、元の言語の名前。
	SeriesName         *string
	SeriesOriginalName *string
	// SeasonNumber と EpisodeNumber は、エピソードを決められたときだけ持つ。
	SeasonNumber  *int32
	EpisodeNumber *int32
	// EpisodeName は、エピソードの名前。
	EpisodeName *string
	// SeriesSource と EpisodeSource は、作品とエピソードを決めた根拠。EpisodeSource は、エピソードを決められなければ空。
	SeriesSource  string
	EpisodeSource string
}

// ProgramStart は、番組を指す、サービスと開始時刻の組。番組に結びついた作品とエピソードは、この組で探す (設計書 3.9)。
type ProgramStart struct {
	ServiceID int64
	StartAt   time.Time
}

// match は、番組や録画の結びつきのカラム。
type match struct {
	seriesID      *int32
	seasonNumber  *int32
	episodeNumber *int32
	seriesSource  *string
	episodeSource *string
}

// ListProgramEpisodes は、programs の番組ごとに、結びついた作品とエピソードを返す。
// 番組ごとに問い合わせず、結びつき、作品、シーズンを 1 回ずつまとめて問い合わせる (#2828)。
// 結果は programs と同じ順に、同じ数だけ返す。照合していないか、作品に結びつかない番組では nil にする。
func ListProgramEpisodes(ctx context.Context, db sqlc.DBTX, programs []ProgramStart) ([]*LinkedEpisode, error) {
	if len(programs) == 0 {
		return []*LinkedEpisode{}, nil
	}
	params := sqlc.ListProgramDramaMatchesParams{
		ServiceIds: make([]int64, 0, len(programs)),
		StartAts:   make([]time.Time, 0, len(programs)),
	}
	for _, program := range programs {
		params.ServiceIds = append(params.ServiceIds, program.ServiceID)
		params.StartAts = append(params.StartAts, program.StartAt)
	}
	rows, err := sqlc.New(db).ListProgramDramaMatches(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list the drama matches of the programs: %w", err)
	}
	// 時刻はマイクロ秒 (PostgreSQL の timestamptz の精度) で持ち、タイムゾーンの違いで外さない。
	type programKey struct {
		serviceID      int64
		startUnixMicro int64
	}
	byProgram := make(map[programKey]*match, len(rows))
	for _, row := range rows {
		byProgram[programKey{serviceID: row.ServiceID, startUnixMicro: row.StartAt.UnixMicro()}] = &match{
			seriesID: row.TmdbSeriesID, seasonNumber: row.SeasonNumber, episodeNumber: row.EpisodeNumber,
			seriesSource: row.SeriesSource, episodeSource: row.EpisodeSource,
		}
	}
	matches := make([]*match, 0, len(programs))
	for _, program := range programs {
		matches = append(matches, byProgram[programKey{serviceID: program.ServiceID, startUnixMicro: program.StartAt.UnixMicro()}])
	}

	return linked(ctx, db, matches)
}

// ListRecordingEpisodes は、録画 recordingIDs ごとに、結びついた作品とエピソードを返す。
// 録画ごとに問い合わせず、結びつき、作品、シーズンを 1 回ずつまとめて問い合わせる (#2828)。
// 結果は recordingIDs と同じ順に、同じ数だけ返す。コピーしていないか、作品に結びつかない録画では nil にする。
func ListRecordingEpisodes(ctx context.Context, db sqlc.DBTX, recordingIDs []uuid.UUID) ([]*LinkedEpisode, error) {
	if len(recordingIDs) == 0 {
		return []*LinkedEpisode{}, nil
	}
	rows, err := sqlc.New(db).ListRecordingDramaMatches(ctx, recordingIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to list the drama matches of the recordings: %w", err)
	}
	byRecording := make(map[uuid.UUID]*match, len(rows))
	for _, row := range rows {
		byRecording[row.RecordingID] = &match{
			seriesID: row.TmdbSeriesID, seasonNumber: row.SeasonNumber, episodeNumber: row.EpisodeNumber,
			seriesSource: row.SeriesSource, episodeSource: row.EpisodeSource,
		}
	}
	matches := make([]*match, 0, len(recordingIDs))
	for _, recordingID := range recordingIDs {
		matches = append(matches, byRecording[recordingID])
	}

	return linked(ctx, db, matches)
}

// linked は、結びつき matches に、TMDB から引いたキャッシュの名前を添える。結果は matches と同じ順に、同じ数だけ返す。
// 結びつきがないか、作品に結びつかないものは nil にする。
func linked(ctx context.Context, db sqlc.DBTX, matches []*match) ([]*LinkedEpisode, error) {
	seriesIDs := []int32{}
	seasonKeys := []seasonKey{}
	for _, m := range matches {
		if m == nil || m.seriesID == nil {
			continue
		}
		seriesIDs = append(seriesIDs, *m.seriesID)
		if m.seasonNumber != nil && m.episodeNumber != nil {
			seasonKeys = append(seasonKeys, seasonKey{seriesID: *m.seriesID, number: *m.seasonNumber})
		}
	}
	series, err := seriesByID(ctx, db, seriesIDs)
	if err != nil {
		return nil, err
	}
	episodeNames, err := episodeNamesBySeason(ctx, db, seasonKeys)
	if err != nil {
		return nil, err
	}

	result := make([]*LinkedEpisode, len(matches))
	for i, m := range matches {
		if m == nil || m.seriesID == nil {
			continue
		}
		episode := &LinkedEpisode{
			SeriesID: *m.seriesID, SeriesName: nil, SeriesOriginalName: nil, SeasonNumber: m.seasonNumber, EpisodeNumber: m.episodeNumber,
			EpisodeName: nil, SeriesSource: valueOf(m.seriesSource), EpisodeSource: valueOf(m.episodeSource),
		}
		if found, ok := series[*m.seriesID]; ok {
			episode.SeriesName = nonEmpty(found.Name)
			episode.SeriesOriginalName = nonEmpty(found.OriginalName)
		}
		if m.seasonNumber != nil && m.episodeNumber != nil {
			names := episodeNames[seasonKey{seriesID: *m.seriesID, number: *m.seasonNumber}]
			episode.EpisodeName = nonEmpty(names[*m.episodeNumber])
		}
		result[i] = episode
	}

	return result, nil
}

// seriesByID は、作品 ids のキャッシュを、作品の ID ごとに返す。ids が空なら問い合わせない。
func seriesByID(ctx context.Context, db sqlc.DBTX, ids []int32) (map[int32]*sqlc.TmdbSeries, error) {
	if len(ids) == 0 {
		return map[int32]*sqlc.TmdbSeries{}, nil
	}
	rows, err := sqlc.New(db).ListTMDBSeries(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("failed to list the TMDB series: %w", err)
	}
	byID := make(map[int32]*sqlc.TmdbSeries, len(rows))
	for i := range rows {
		byID[rows[i].ID] = &rows[i]
	}

	return byID, nil
}

// episodeNamesBySeason は、シーズン keys のキャッシュから、エピソードの番号ごとの名前を、シーズンごとに返す。keys が空なら問い合わせない。
func episodeNamesBySeason(ctx context.Context, db sqlc.DBTX, keys []seasonKey) (map[seasonKey]map[int32]string, error) {
	if len(keys) == 0 {
		return map[seasonKey]map[int32]string{}, nil
	}
	params := sqlc.ListTMDBSeasonsParams{SeriesIds: make([]int32, 0, len(keys)), SeasonNumbers: make([]int32, 0, len(keys))}
	for _, key := range keys {
		params.SeriesIds = append(params.SeriesIds, key.seriesID)
		params.SeasonNumbers = append(params.SeasonNumbers, key.number)
	}
	rows, err := sqlc.New(db).ListTMDBSeasons(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list the TMDB seasons: %w", err)
	}
	bySeason := make(map[seasonKey]map[int32]string, len(rows))
	for _, row := range rows {
		episodes := []*tmdb.Episode{}
		if err := json.Unmarshal(row.Episodes, &episodes); err != nil {
			return nil, fmt.Errorf("failed to decode the TMDB season: %w", err)
		}
		names := make(map[int32]string, len(episodes))
		for _, episode := range episodes {
			if episode.Name != "" {
				names[episode.EpisodeNumber] = episode.Name
			}
		}
		bySeason[seasonKey{seriesID: row.SeriesID, number: row.SeasonNumber}] = names
	}

	return bySeason, nil
}

// nonEmpty は、s が空なら nil を、空でなければ s を返す。
func nonEmpty(s string) *string {
	if s == "" {
		return nil
	}

	return &s
}

func valueOf(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}
