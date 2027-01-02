// Package alternative は、番組か録画と同じエピソードの、これから始まる別の放送 (#3275、設計書 4.4) を探す。
package alternative

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain"
	"github.com/SlashNephy/kotatsu/internal/domain/episode"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
	"github.com/SlashNephy/kotatsu/internal/usecase/assign"
	"github.com/SlashNephy/kotatsu/internal/usecase/nextepisode"
	"github.com/SlashNephy/kotatsu/internal/usecase/rule"
)

const (
	// MaxBroadcasts は、返す別の放送の最大の数 (付録 A)。
	MaxBroadcasts = 10
	// maxCandidates は、DB から読む候補の最大の数。候補には、話数だけが同じ番組も入るので、多めに読む。
	maxCandidates = 2000
)

// Broadcast は、同じエピソードの別の放送。
type Broadcast struct {
	ServiceID   int64
	EventID     int64
	Name        string
	ServiceName string
	StartAt     time.Time
	// Reserved は、有効な予約があるかどうか。
	Reserved bool
	// Forecast は、録れる見込み。予約を無効にした放送では nil。
	Forecast *Forecast
}

// Forecast は、放送を録れる見込み。予約があれば今の割り当て、予約がなければ、録画設定の既定値で仮に予約した割り当て。
type Forecast struct {
	State domain.AssignmentState
	// Worsened は、仮に予約すると割り当ての状態が悪くなる予約。予約のある放送では空。
	Worsened []uuid.UUID
}

// programKey は、番組 (サービス, eventId)。
type programKey struct {
	serviceID int64
	eventID   int64
}

// candidate は、別の放送の候補。
type candidate struct {
	row *sqlc.ListAlternativeCandidatesRow
	// reservation は、放送の予約。なければ nil。
	reservation *sqlc.Reservation
}

func (c *candidate) key() programKey {
	return programKey{serviceID: c.row.ServiceID, eventID: c.row.EventID}
}

// Find は、番組 (serviceID, eventID) と同じエピソードの、now より後に始まる別の放送を、放送の早い順に MaxBroadcasts まで返す。
// 番組表に番組がないか、エピソードを読めなければ、空を返す。DB には書かない。
// defaults と shareByService は、assign.Load に渡すもの。
func Find(
	ctx context.Context, db sqlc.DBTX, defaults assign.DefaultsFunc, serviceID, eventID int64, now time.Time, shareByService bool,
) ([]*Broadcast, error) {
	q := sqlc.New(db)
	row, err := q.GetAlternativeSource(ctx, sqlc.GetAlternativeSourceParams{ServiceID: serviceID, EventID: eventID})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return []*Broadcast{}, nil
	case err != nil:
		return nil, fmt.Errorf("failed to get the program: %w", err)
	}
	key := programKey{serviceID: serviceID, eventID: eventID}
	anime, err := animeEpisodes(ctx, q, []programKey{key}, map[programKey]time.Time{key: row.StartAt})
	if err != nil {
		return nil, err
	}

	return find(ctx, db, defaults, &source{
		key: key, startAt: row.StartAt, endAt: row.EndAt, relatedItems: row.RelatedItems,
		episode: &episode.Source{
			Name: row.Name, Description: row.DescriptionNormalized, Extended: deref(row.ExtendedNormalized),
			SeriesEpisode: row.SeriesEpisode, Anime: anime[key],
		},
	}, now, shareByService)
}

// FindForRecording は、録画 recordingID と同じエピソードの、now より後に始まる放送 (録り直せる放送) を、Find と同じ形で返す。
// 録り直しの要らない録画 (rerecordable) では、空を返す。
func FindForRecording(
	ctx context.Context, db sqlc.DBTX, defaults assign.DefaultsFunc, recordingID uuid.UUID, now time.Time, shareByService bool,
) ([]*Broadcast, error) {
	q := sqlc.New(db)
	row, err := q.GetRecording(ctx, recordingID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return []*Broadcast{}, nil
	case err != nil:
		return nil, fmt.Errorf("failed to get the recording: %w", err)
	case !rerecordable(row.State):
		return []*Broadcast{}, nil
	}
	episodeRow, err := q.GetRecordingNextEpisodeSource(ctx, recordingID)
	if errors.Is(err, pgx.ErrNoRows) {
		return []*Broadcast{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get the episode of the recording: %w", err)
	}
	src := nextepisode.SourceOf(&episodeRow)
	// 番組表の番組の概要と比較するので、同じ形に正規化する。
	src.Description = domain.Normalize(src.Description)
	// 別の番組に差し替わっていれば、録画の番組情報は差し替わった番組のものなので、予約したときの番組名だけで探す。
	if reserved := rule.ReplacedProgramName(row.ReservedName, row.Name, row.NotBroadcast); reserved != nil {
		src = &episode.Source{Name: *reserved, Description: "", Extended: "", SeriesEpisode: nil, Anime: nil}
	}
	// eventId は後の放送に使い回されるので、番組が始まる前に失敗したときだけ、録画した番組を候補から外すのに使う (#2381)。
	// 番組の eventId は 0 以上なので、使わないときは、どの番組にも当たらない値にする。時刻予約の録画には、eventId がない。
	key := programKey{serviceID: row.ServiceID, eventID: -1}
	if row.EventID != nil && row.StartAt.After(now) {
		key.eventID = *row.EventID
	}

	return find(ctx, db, defaults, &source{key: key, startAt: row.StartAt, endAt: row.EndAt, relatedItems: nil, episode: src}, now, shareByService)
}

// rerecordable は、録画の状態 state が、録り直せる放送を探す対象かどうかを返す (設計書 4.4)。
// 中止した録画は、ユーザーが要らないと決めたものなので、探さない。
func rerecordable(state domain.RecordingState) bool {
	return state == domain.RecordingStateFailed || state == domain.RecordingStatePartial || state == domain.RecordingStateCompletedWithErrors
}

// source は、別の放送を探す元の放送。
type source struct {
	key            programKey
	startAt, endAt time.Time
	// relatedItems は、同じイベントを共有する番組。分からなければ nil。
	relatedItems []byte
	episode      *episode.Source
}

// find は、放送 source と同じエピソードの放送を、録れる見込みを添えて返す。
func find(
	ctx context.Context, db sqlc.DBTX, defaults assign.DefaultsFunc, source *source, now time.Time, shareByService bool,
) ([]*Broadcast, error) {
	q := sqlc.New(db)
	candidates, err := sameEpisodes(ctx, q, source, now)
	if err != nil {
		return nil, err
	}
	if err := attachReservations(ctx, q, candidates); err != nil {
		return nil, err
	}
	candidates = unshared(source, candidates)
	if len(candidates) == 0 {
		return []*Broadcast{}, nil
	}
	candidates = candidates[:min(len(candidates), MaxBroadcasts)]

	in, err := assign.Load(ctx, db, defaults, now, shareByService)
	if err != nil {
		return nil, err
	}
	simulation := assign.Simulate(in)
	broadcasts := make([]*Broadcast, 0, len(candidates))
	for _, c := range candidates {
		broadcasts = append(broadcasts, &Broadcast{
			ServiceID: c.row.ServiceID, EventID: c.row.EventID, Name: c.row.Name, ServiceName: c.row.ServiceName, StartAt: c.row.StartAt,
			Reserved: c.reservation != nil && c.reservation.Enabled, Forecast: forecast(simulation, c),
		})
	}

	return broadcasts, nil
}

// sameEpisodes は、放送 source と同じエピソードの放送を、放送の早い順に返す。
func sameEpisodes(ctx context.Context, q *sqlc.Queries, source *source, now time.Time) ([]*candidate, error) {
	target := &episode.Broadcast{
		Episode:   episode.Parse(source.episode),
		ServiceID: source.key.serviceID, EventID: source.key.eventID, StartAt: source.startAt, EndAt: source.endAt,
		Captioned: false, Satellite: false, Rejected: false,
	}
	if !target.Episode.Known() {
		return []*candidate{}, nil
	}

	params := sqlc.ListAlternativeCandidatesParams{
		Now: now, EpisodeNumber: nil, Work: nil, Description: nil, TargetStartAt: source.startAt, TargetEndAt: source.endAt,
		SyobocalTid: nil, AnimeCount: nil, MaxRows: maxCandidates,
	}
	if number := target.Episode.Number; number > 0 && number <= math.MaxInt32 {
		params.EpisodeNumber = new(int32(number))
	}
	if target.Episode.Work != "" {
		params.Work = &target.Episode.Work
	}
	if source.episode.Description != "" {
		params.Description = &source.episode.Description
	}
	if target.Episode.Anime != nil {
		params.SyobocalTid, params.AnimeCount = &target.Episode.Anime.TID, &target.Episode.Anime.Count
	}
	rows, err := q.ListAlternativeCandidates(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("failed to list the candidates of the same episode: %w", err)
	}
	keys, starts := make([]programKey, 0, len(rows)), make(map[programKey]time.Time, len(rows))
	for i := range rows {
		key := programKey{serviceID: rows[i].ServiceID, eventID: rows[i].EventID}
		keys, starts[key] = append(keys, key), rows[i].StartAt
	}
	anime, err := animeEpisodes(ctx, q, keys, starts)
	if err != nil {
		return nil, err
	}
	broadcasts := make([]*episode.Broadcast, 0, len(rows))
	byKey := make(map[programKey]*sqlc.ListAlternativeCandidatesRow, len(rows))
	for i := range rows {
		row := &rows[i]
		byKey[keys[i]] = row
		broadcasts = append(broadcasts, &episode.Broadcast{
			Episode: episode.Parse(&episode.Source{
				Name: row.Name, Description: row.DescriptionNormalized, Extended: deref(row.ExtendedNormalized),
				SeriesEpisode: row.SeriesEpisode, Anime: anime[keys[i]],
			}),
			ServiceID: row.ServiceID, EventID: row.EventID, StartAt: row.StartAt, EndAt: row.EndAt,
			Captioned: false, Satellite: false, Rejected: false,
		})
	}

	candidates := []*candidate{}
	for _, b := range episode.Alternatives(target, broadcasts) {
		row := byKey[programKey{serviceID: b.ServiceID, eventID: b.EventID}]
		candidates = append(candidates, &candidate{row: row, reservation: nil})
	}

	return candidates, nil
}

// animeEpisodes は、番組 keys のうち、1 つのエピソードに結びついたものの、しょぼいカレンダーの作品と話数を返す。starts は、番組の開始の時刻。
func animeEpisodes(ctx context.Context, q *sqlc.Queries, keys []programKey, starts map[programKey]time.Time) (map[programKey]*episode.Anime, error) {
	serviceIDs, startAts := make([]int64, 0, len(keys)), make([]time.Time, 0, len(keys))
	for _, key := range keys {
		serviceIDs, startAts = append(serviceIDs, key.serviceID), append(startAts, starts[key])
	}
	rows, err := q.ListProgramAnimeEpisodesForBundling(ctx, sqlc.ListProgramAnimeEpisodesForBundlingParams{ServiceIds: serviceIDs, StartAts: startAts})
	if err != nil {
		return nil, fmt.Errorf("failed to list the anime episodes of the programs: %w", err)
	}
	type slot struct {
		serviceID int64
		startAt   int64
	}
	bySlot := make(map[slot]*episode.Anime, len(rows))
	for _, row := range rows {
		bySlot[slot{serviceID: row.ServiceID, startAt: row.StartAt.UnixNano()}] = &episode.Anime{TID: row.SyobocalTid, Count: row.Count}
	}
	result := make(map[programKey]*episode.Anime, len(rows))
	for _, key := range keys {
		if anime, ok := bySlot[slot{serviceID: key.serviceID, startAt: starts[key].UnixNano()}]; ok {
			result[key] = anime
		}
	}

	return result, nil
}

// attachReservations は、候補に、番組の予約を書く。無効にした予約も書く。
func attachReservations(ctx context.Context, q *sqlc.Queries, candidates []*candidate) error {
	serviceIDs, eventIDs := make([]int64, 0, len(candidates)), make([]int64, 0, len(candidates))
	for _, c := range candidates {
		serviceIDs, eventIDs = append(serviceIDs, c.row.ServiceID), append(eventIDs, c.row.EventID)
	}
	rows, err := q.ListReservationsByPrograms(ctx, sqlc.ListReservationsByProgramsParams{ServiceIds: serviceIDs, EventIds: eventIDs})
	if err != nil {
		return fmt.Errorf("failed to list the reservations of the programs: %w", err)
	}
	byKey := make(map[programKey]*sqlc.Reservation, len(rows))
	for i := range rows {
		if rows[i].EventID != nil {
			byKey[programKey{serviceID: rows[i].ServiceID, eventID: *rows[i].EventID}] = &rows[i]
		}
	}
	for _, c := range candidates {
		c.reservation = byKey[c.key()]
	}

	return nil
}

// unshared は、候補から、元の番組 source と同じイベントを共有する放送を外し、候補どうしで同じイベントを共有する放送は 1 つだけを残す。
// 有効な予約のある放送、無効にした予約のある放送、サービス ID の小さい放送の順に選ぶ。候補の並びは変えない。
// サブチャンネルの番組には主サービスの番組だけが書かれるので、同じ番組とイベントを共有する放送どうしも、共有しているとみなす。
func unshared(source *source, candidates []*candidate) []*candidate {
	// taken は、元の番組と、残した放送と、それらがイベントを共有する番組。
	taken := map[programKey]bool{}
	take := func(event []programKey) {
		for _, key := range event {
			taken[key] = true
		}
	}
	take(sharedEvent(source.key, source.relatedItems))

	preferred := slices.Clone(candidates)
	slices.SortStableFunc(preferred, func(a, b *candidate) int {
		return cmp.Or(cmp.Compare(reservationRank(a.reservation), reservationRank(b.reservation)), cmp.Compare(a.row.ServiceID, b.row.ServiceID))
	})
	chosen := map[*candidate]bool{}
	for _, c := range preferred {
		event := sharedEvent(c.key(), c.row.RelatedItems)
		if slices.ContainsFunc(event, func(key programKey) bool { return taken[key] }) {
			continue
		}
		chosen[c] = true
		take(event)
	}

	return slices.DeleteFunc(candidates, func(c *candidate) bool { return !chosen[c] })
}

func reservationRank(r *sqlc.Reservation) int {
	switch {
	case r == nil:
		return 2
	case r.Enabled:
		return 0
	default:
		return 1
	}
}

// forecast は、候補を録れる見込みを返す。
func forecast(simulation *assign.Simulation, c *candidate) *Forecast {
	if c.reservation == nil {
		assignment, worsened := simulation.Reserve(&assign.Program{
			ServiceID: c.row.ServiceID, ChannelType: c.row.ChannelType, Channel: c.row.Channel, StartAt: c.row.StartAt, EndAt: c.row.EndAt,
		})

		return &Forecast{State: assignment.State, Worsened: worsened}
	}
	// 無効にした予約は、割り当ての対象ではない。
	assignment := simulation.Current(c.reservation.ID)
	if assignment == nil {
		return nil
	}

	return &Forecast{State: assignment.State, Worsened: []uuid.UUID{}}
}

// sharedEvent は、番組 key と、同じイベントを共有する番組を返す。relatedItems を読めなければ、共有していないものとする。
func sharedEvent(key programKey, relatedItems []byte) []programKey {
	event := []programKey{key}
	shared, err := domain.SharedPrograms(key.serviceID, relatedItems)
	if err != nil {
		return event
	}
	for _, p := range shared {
		event = append(event, programKey{serviceID: p.ServiceID, eventID: p.EventID})
	}

	return event
}

func deref(s *string) string {
	if s == nil {
		return ""
	}

	return *s
}
