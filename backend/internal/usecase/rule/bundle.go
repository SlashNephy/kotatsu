package rule

import (
	"context"
	"fmt"
	"slices"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/SlashNephy/kotatsu/internal/domain/episode"
	"github.com/SlashNephy/kotatsu/internal/infra/database/sqlc"
)

// RecordedEpisodeWindow は、自分で録った録画を「録画済みのエピソード」として見る期間 (付録 A、#1498)。
// 同じエピソードの再放送が来るまでの間隔の分布を、Kotatsu の番組表と録画で計測する前に置いた初期値である。
// アニメやドラマの再放送は、数か月から 1 年ほど後に来ることが多いと見込んで 1 年にする。短すぎると、少し間を空けた再放送をもう一度録る。
// 長すぎると、録画が増えるほど照合が重くなる。ほかの録画ソフトからインポートした履歴は、この期間で切らない。
const RecordedEpisodeWindow = 365 * day

// terrestrialChannelType は、地上波のチャンネル種別。これ以外の局の放送を、束から 1 本を選ぶときの「衛星」とする。
const terrestrialChannelType = "GR"

// recordedEpisode は、「録画済みのエピソード」の録画。まとめた放送を録画済みとして外した理由に添える。
type recordedEpisode struct {
	serviceID int64
	name      string
	endAt     time.Time
	// recordingID は、録った録画の ID。録画を消したか、インポートした履歴なら nil (#2559)。
	recordingID *uuid.UUID
}

// bundleSameEpisodes は、同じエピソードをまとめるルールに一致した放送を、局をまたいで同じエピソードでまとめ、束ごとに 1 本だけを残す (設計書 4.4、#1498)。
// 束から外した放送からは、同じエピソードをまとめるルールだけを外す。どのルールにも一致しなくなった放送は、予約すべき集合から除き、
// skipped が nil でなければ、外したルールと理由と一緒に入れる。手動予約とリレー予約は、比較する相手に入れない。
// 別のルールが残った放送は、外したルールと理由を partial に入れる。後で前のエピソードを録らない (#1499) 設定で外れたときに、
// まとめた理由を優先して出すためである。
func bundleSameEpisodes(
	ctx context.Context, tx pgx.Tx, now time.Time, matched map[programKey]*desiredProgram,
	skipped, partial map[programKey]*skippedProgram,
) error {
	keys := programsWithRule(matched, func(r *compiledRule) bool { return r.BundleSameEpisodes })
	if len(keys) == 0 {
		return nil
	}
	// 人が無効にした予約の番組は、まとめる前に外す。選ぶと、無効の予約のまま、ほかの放送も外してしまう。
	cancelled, err := cancelledPrograms(ctx, tx, now)
	if err != nil {
		return err
	}
	keys = slices.DeleteFunc(keys, func(key programKey) bool { return cancelled[key] })
	if len(keys) == 0 {
		return nil
	}

	broadcasts, err := listBundledBroadcasts(ctx, tx, now, matched, keys)
	if err != nil {
		return err
	}
	recorded, refs, err := listRecordedEpisodes(ctx, tx, now)
	if err != nil {
		return err
	}
	dropBundledBroadcasts(matched, broadcasts, recorded, refs, skipped, partial)

	return nil
}

// dropBundledBroadcasts は、まとめる候補の放送 broadcasts を、録画済みのエピソード recorded と合わせて同じエピソードでまとめ、
// 選ばなかった放送から、同じエピソードをまとめるルールを外す。refs は、録画済みのエピソードの録画。
// matched、skipped、partial の扱いは bundleSameEpisodes と同じ。
func dropBundledBroadcasts(
	matched map[programKey]*desiredProgram, broadcasts []*episode.Broadcast, recorded []*episode.Recorded,
	refs map[*episode.Recorded]*recordedEpisode, skipped, partial map[programKey]*skippedProgram,
) {
	for i, decision := range episode.Resolve(broadcasts, recorded) {
		if decision.Recorded == nil && decision.Instead == nil {
			continue
		}
		key := broadcastKey(broadcasts[i])
		d := matched[key]
		s := &skippedProgram{
			row: d.row, rules: d.dropRules(func(r *compiledRule) bool { return r.BundleSameEpisodes }), reason: SkipReasonOtherBroadcast,
			lastRecorded: nil, recorded: nil, instead: nil, laterEpisode: 0,
		}
		if decision.Recorded != nil {
			s.reason = SkipReasonRecordedEpisode
			s.recorded = refs[decision.Recorded]
			s.lastRecorded = new(s.recorded.endAt)
		} else {
			s.instead = new(broadcastKey(decision.Instead))
		}
		if len(d.rules) > 0 {
			// この設定を入れていない別のルールも一致していれば、そのルールが受け持って予約する。
			partial[key] = s

			continue
		}
		delete(matched, key)
		if skipped != nil {
			skipped[key] = s
		}
	}
}

// broadcastKey は、まとめる候補の放送の番組を返す。
func broadcastKey(b *episode.Broadcast) programKey {
	return programKey{serviceID: b.ServiceID, eventID: b.EventID}
}

// cancelledPrograms は、人が無効にした予約のある、まだ終わっていない番組を返す (#1504)。
func cancelledPrograms(ctx context.Context, tx pgx.Tx, now time.Time) (map[programKey]bool, error) {
	rows, err := sqlc.New(tx).ListCancelledBroadcasts(ctx, now)
	if err != nil {
		return nil, fmt.Errorf("failed to list cancelled broadcasts: %w", err)
	}
	cancelled := make(map[programKey]bool, len(rows))
	for _, row := range rows {
		cancelled[programKey{serviceID: row.ServiceID, eventID: *row.EventID}] = true
	}

	return cancelled, nil
}

// listBundledBroadcasts は、keys の番組を、まとめる候補の放送にする。返す値は keys と同じ並び。
func listBundledBroadcasts(
	ctx context.Context, tx pgx.Tx, now time.Time, matched map[programKey]*desiredProgram, keys []programKey,
) ([]*episode.Broadcast, error) {
	q := sqlc.New(tx)
	serviceIDs := make([]int64, 0, len(keys))
	startAts := make([]time.Time, 0, len(keys))
	for _, key := range keys {
		serviceIDs = append(serviceIDs, key.serviceID)
		startAts = append(startAts, matched[key].row.StartAt)
	}
	animeRows, err := q.ListProgramAnimeEpisodesForBundling(ctx, sqlc.ListProgramAnimeEpisodesForBundlingParams{
		ServiceIds: serviceIDs, StartAts: startAts,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list the anime episodes of the programs: %w", err)
	}
	type animeKey struct {
		serviceID int64
		startAt   int64
	}
	anime := make(map[animeKey]*episode.Anime, len(animeRows))
	for _, row := range animeRows {
		anime[animeKey{serviceID: row.ServiceID, startAt: row.StartAt.UnixNano()}] = &episode.Anime{TID: row.SyobocalTid, Count: row.Count}
	}
	rejected, err := conflictingPrograms(ctx, tx, now)
	if err != nil {
		return nil, err
	}

	broadcasts := make([]*episode.Broadcast, 0, len(keys))
	for _, key := range keys {
		row := matched[key].row
		src := programSource(&row)
		src.Anime = anime[animeKey{serviceID: key.serviceID, startAt: row.StartAt.UnixNano()}]
		broadcasts = append(broadcasts, &episode.Broadcast{
			Episode:   episode.Parse(src),
			ServiceID: key.serviceID,
			EventID:   key.eventID,
			StartAt:   row.StartAt,
			EndAt:     row.EndAt,
			Captioned: episode.Captioned(row.Name),
			Satellite: row.ChannelType != terrestrialChannelType,
			Rejected:  rejected[key],
		})
	}

	return broadcasts, nil
}

// programSource は、照合する番組から、エピソードを読む元を作る。しょぼいカレンダーのエピソードは入れない。
func programSource(row *matchableProgram) *episode.Source {
	extended := ""
	if row.ExtendedNormalized != nil {
		extended = *row.ExtendedNormalized
	}

	return &episode.Source{
		Name: row.Name, Description: row.DescriptionNormalized, Extended: extended, SeriesEpisode: row.SeriesEpisode, Anime: nil,
	}
}

// conflictingPrograms は、割り当ての結果が競合の、これから放送する番組の予約を返す。録れない見込みの放送として扱う (#1498、#1499)。
func conflictingPrograms(ctx context.Context, tx pgx.Tx, now time.Time) (map[programKey]bool, error) {
	conflicts, err := sqlc.New(tx).ListConflictingReservedPrograms(ctx, now)
	if err != nil {
		return nil, fmt.Errorf("failed to list the conflicting reservations: %w", err)
	}
	rejected := make(map[programKey]bool, len(conflicts))
	for _, row := range conflicts {
		rejected[programKey{serviceID: row.ServiceID, eventID: row.EventID}] = true
	}

	return rejected, nil
}

// listRecordedEpisodes は、「録画済みのエピソード」を読む。録画履歴 (録画済みのエピソードを見る期間の内に始まったものと、インポートしたもの) と、録画中の録画。
func listRecordedEpisodes(ctx context.Context, tx pgx.Tx, now time.Time) ([]*episode.Recorded, map[*episode.Recorded]*recordedEpisode, error) {
	rows, err := sqlc.New(tx).ListRecordedEpisodes(ctx, now.Add(-RecordedEpisodeWindow))
	if err != nil {
		return nil, nil, fmt.Errorf("failed to list the recorded episodes: %w", err)
	}
	recorded := make([]*episode.Recorded, 0, len(rows))
	refs := make(map[*episode.Recorded]*recordedEpisode, len(rows))
	for _, row := range rows {
		var anime *episode.Anime
		if row.SyobocalTid != nil && row.AnimeCount != nil {
			anime = &episode.Anime{TID: *row.SyobocalTid, Count: *row.AnimeCount}
		}
		src := &episode.Source{Name: row.Name, Description: row.Description, Extended: "", SeriesEpisode: row.SeriesEpisode, Anime: anime}
		r := &episode.Recorded{Episode: episode.Parse(src), StartAt: row.StartAt, EndAt: row.EndAt}
		recorded = append(recorded, r)
		refs[r] = &recordedEpisode{serviceID: row.ServiceID, name: row.Name, endAt: row.EndAt.UTC(), recordingID: row.RecordingID}
	}

	return recorded, refs, nil
}

//go:generate go tool go-enum --values --nocomments

// SkipReason は、ルールに一致した番組を予約しなかった理由。
//
// ENUM(
// duplicate_title // 同じ番組名を期間内に録画済みなので、重複の回避で外したこと (設計書 4.4)。
// recorded_episode // 同じエピソードを録画済み (録画中を含む) なので外したこと (#1498)。
// other_broadcast // 同じエピソードを別の放送で録るので外したこと (#1498)。
// earlier_episode // 追っているシリーズの前のエピソードなので外したこと (#1499)。
// )
type SkipReason string
