package nextepisode

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/episode"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// RecordedEpisode は、次のエピソードの候補の録画 (#3273)。
type RecordedEpisode struct {
	RecordingID uuid.UUID
	// Number は、見終えた録画の話数と比較する話数。Key と同じ数え方のもの。
	Number          float64
	State           domain.RecordingState
	ScrambleWarning bool
	JudgedDrops     int64
	StartAt         time.Time
}

// PickRecorded は、録画の候補 candidates から、話数 number の次に見るエピソードの録画を選ぶ。なければ nil を返す。DB は使わない。
//
//   - 録画中の録画と失敗した録画は選ばない。
//   - 話数が number より大きいもののうち、最も小さいものを選ぶ。乱れた録画しかなくても、話数の順を優先する。
//   - 同じ話数の録画が複数あれば、スクランブルの警告のないもの、状態のよいもの、判定対象のドロップの少ないもの、放送の早いものの順に選ぶ。
//     スクランブルされたままの録画は見られないので、状態より先に見る。
func PickRecorded(number float64, candidates []*RecordedEpisode) *RecordedEpisode {
	playable := slices.DeleteFunc(slices.Clone(candidates), func(c *RecordedEpisode) bool {
		return c.Number <= number || c.State == domain.RecordingStateRecording || c.State == domain.RecordingStateFailed
	})
	if len(playable) == 0 {
		return nil
	}

	return slices.MinFunc(playable, func(a, b *RecordedEpisode) int {
		return cmp.Or(
			cmp.Compare(a.Number, b.Number),
			cmp.Compare(warningRank(a), warningRank(b)),
			cmp.Compare(stateRank(a.State), stateRank(b.State)),
			cmp.Compare(a.JudgedDrops, b.JudgedDrops),
			a.StartAt.Compare(b.StartAt),
			bytes.Compare(a.RecordingID[:], b.RecordingID[:]),
		)
	})
}

// warningRank は、スクランブルの警告のない録画を先にする順。
func warningRank(e *RecordedEpisode) int {
	if e.ScrambleWarning {
		return 1
	}

	return 0
}

// stateRank は、同じエピソードの録画を選ぶときの、状態のよい順。
func stateRank(state domain.RecordingState) int {
	order := []domain.RecordingState{
		domain.RecordingStateCompleted, domain.RecordingStateCompletedWithErrors, domain.RecordingStatePartial, domain.RecordingStateStopped,
	}
	if rank := slices.Index(order, state); rank >= 0 {
		return rank
	}

	// 並べていない状態は、最後にする。
	return len(order)
}

// FindRecorded は、録画 recordingID の次のエピソードの録画を返す (#3273、設計書 4.4)。
// 録画が無いか、シリーズか話数を読めないか、次のエピソードの録画がなければ、2 番目の戻り値が false になる。
//
// シリーズの決め方は、続きの放送 (Find) と同じである。録画履歴には、ドロップの多い録画など、記録しない録画があるので、録画から探す。
func FindRecorded(ctx context.Context, db sqlc.DBTX, recordingID uuid.UUID) (*RecordedEpisode, bool, error) {
	q := sqlc.New(db)
	row, err := q.GetRecordingNextEpisodeSource(ctx, recordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("failed to get the recording: %w", err)
	}
	key := KeyOf(sourceOf(&row), dramaOf(&row))
	if key == nil {
		return nil, false, nil
	}
	var next *RecordedEpisode
	switch key.rank() {
	case rankAnime:
		next, err = findRecordedAnime(ctx, q, recordingID, key)
	case rankDrama:
		next, err = findRecordedDrama(ctx, q, recordingID, key.Drama)
	default:
		next, err = findRecordedSeries(ctx, q, recordingID, key, row.Name)
	}
	if err != nil {
		return nil, false, err
	}

	return next, next != nil, nil
}

// findRecordedAnime は、しょぼいカレンダーの TID と話数で、次のエピソードの録画を探す。
// 複数のエピソードをまとめた録画は、どの話数も後のときだけ選ぶ。見終えたエピソードをまた流さないためである。
func findRecordedAnime(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID, key *Key) (*RecordedEpisode, error) {
	rows, err := q.ListRecordedAnimeNextCandidates(ctx, sqlc.ListRecordedAnimeNextCandidatesParams{
		SyobocalTid: key.TID, RecordingID: recordingID, Count: key.Count,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list the recordings of the anime: %w", err)
	}
	candidates := make([]*RecordedEpisode, 0, len(rows))
	for _, row := range rows {
		candidates = append(candidates, &RecordedEpisode{
			RecordingID: row.ID, Number: row.EpisodeNumber, State: row.State,
			ScrambleWarning: row.ScrambleWarning, JudgedDrops: row.JudgedDrops, StartAt: row.StartAt,
		})
	}

	return PickRecorded(key.Count, candidates), nil
}

// findRecordedDrama は、TMDB の作品とシーズンとエピソードの番号で、次のエピソードの録画を探す。
// 今のシーズンの後のエピソードの録画がなければ、次のシーズンの第 1 話を選ぶ。
func findRecordedDrama(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID, drama *Drama) (*RecordedEpisode, error) {
	rows, err := q.ListRecordedDramaNextCandidates(ctx, sqlc.ListRecordedDramaNextCandidatesParams{
		TmdbSeriesID: drama.SeriesID, RecordingID: recordingID, SeasonNumber: drama.Season, EpisodeNumber: drama.Episode,
		NextSeasonNumber: nextSeason(drama.Season),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list the recordings of the drama: %w", err)
	}
	current, next := []*RecordedEpisode{}, []*RecordedEpisode{}
	for _, row := range rows {
		candidate := &RecordedEpisode{
			RecordingID: row.ID, Number: float64(row.EpisodeNumber), State: row.State,
			ScrambleWarning: row.ScrambleWarning, JudgedDrops: row.JudgedDrops, StartAt: row.StartAt,
		}
		if row.SeasonNumber == drama.Season {
			current = append(current, candidate)
		} else {
			next = append(next, candidate)
		}
	}
	if picked := PickRecorded(float64(drama.Episode), current); picked != nil {
		return picked, nil
	}

	return PickRecorded(0, next), nil
}

// findRecordedSeries は、番組名から読んだシリーズ名と話数で、次のエピソードの録画を探す。
// 番組名にサブタイトルが入る作品は、続きの放送 (findSeries) と同じ決まりで、サブタイトルを除いた作品名にまとめる。
func findRecordedSeries(ctx context.Context, q *sqlc.Queries, recordingID uuid.UUID, key *Key, name string) (*RecordedEpisode, error) {
	series, err := resolveFamily(ctx, q, key, name)
	if err != nil {
		return nil, err
	}
	rows, err := q.ListRecordedSeriesNextCandidates(ctx, sqlc.ListRecordedSeriesNextCandidatesParams{
		RecordingID: recordingID, Series: series.key.Series, Family: series.family,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list the recordings of the series: %w", err)
	}
	candidates := []*RecordedEpisode{}
	for i := range rows {
		// 番組名の話数どうしで比較するので、しょぼいカレンダーの結びつきは渡さない。
		ep := episode.Parse(sourceOf(&sqlc.GetRecordingNextEpisodeSourceRow{
			Name: rows[i].Name, Description: rows[i].Description, Extended: rows[i].Extended,
			ProgramSeriesEpisode: rows[i].ProgramSeriesEpisode, ArchivedSeriesEpisode: rows[i].ArchivedSeriesEpisode,
			SyobocalTid: nil, CountStart: nil, TmdbSeriesID: nil, TmdbSeasonNumber: nil, TmdbEpisodeNumber: nil,
		}))
		if ep.Several || ep.Number <= 0 {
			continue
		}
		if ep.Series != series.key.Series && (!series.family || familyOf(rows[i].Name, []string{series.key.Series}) == "") {
			continue
		}
		candidates = append(candidates, &RecordedEpisode{
			RecordingID: rows[i].ID, Number: float64(ep.Number), State: rows[i].State,
			ScrambleWarning: rows[i].ScrambleWarning, JudgedDrops: rows[i].JudgedDrops, StartAt: rows[i].StartAt,
		})
	}

	return PickRecorded(float64(key.Number), candidates), nil
}
