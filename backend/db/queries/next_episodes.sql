-- name: GetRecordingNextEpisodeSource :one
-- 録画の続きの放送 (#1564) を探すため、録画のエピソードを読み取る元を返す。番組名、概要、詳細と、番組 (番組表かアーカイブ) の
-- シリーズの記述子の話数と、録画が 1 つのエピソード (1 話分) に結びついたときの TID と話数と、録画が結びついた TMDB の作品とシーズンとエピソードの番号。
-- 録画履歴にコピーするもの (設計書 4.4) と揃える。番組表の番組は、eventId が別の番組に使い回されることがあるので、
-- アーカイブと同じく開始の時刻でも絞る (#2381)。
SELECT rec.name, rec.description, rec.extended,
  p.series_episode AS program_series_episode, pa.series_episode AS archived_series_episode,
  e.syobocal_tid, e.count_start, d.tmdb_series_id, d.season_number AS tmdb_season_number, d.episode_number AS tmdb_episode_number
FROM recordings rec
LEFT JOIN programs p ON p.service_id = rec.service_id AND p.event_id = rec.event_id AND p.start_at = rec.start_at
LEFT JOIN program_archives pa ON pa.service_id = rec.service_id AND pa.event_id = rec.event_id AND pa.start_at = rec.start_at
LEFT JOIN recording_anime_episodes e ON e.recording_id = rec.id AND e.count_start = e.count_end
  AND NOT EXISTS (SELECT 1 FROM recording_anime_episodes o WHERE o.recording_id = rec.id AND o.position <> e.position)
LEFT JOIN recording_drama_matches d ON d.recording_id = rec.id
WHERE rec.id = @id;

-- name: ListAnimeNextPrograms :many
-- しょぼいカレンダーの TID に結びついた番組のうち、話数が count より大きく、since から until までに始まる、
-- 終了時刻の決まった番組を返す (#1564)。2 話連続の放送のように 1 つの番組が複数のエピソードに結びついたら、小さい話数で 1 行にする。
SELECT p.service_id, p.event_id, p.start_at, min(e.count_start)::double precision AS episode_number, p.related_items,
  COALESCE(so.rank, 9223372036854775807)::bigint AS service_rank
FROM program_anime_episodes e
JOIN program_anime_matches m ON m.service_id = e.service_id AND m.start_at = e.start_at
JOIN programs p ON p.service_id = m.service_id AND p.event_id = m.event_id AND p.start_at = m.start_at
LEFT JOIN (
  -- サービスの並び順 (#2501)。番組表と同じく、チャンネル種別の並び順、管理者の上書き、リモコンのキー、サービス ID の順に、1 から順位を振る。
  SELECT s.id AS service_id,
    row_number() OVER (ORDER BY ct.sort_order, ct.type, s.sort_order NULLS LAST, s.remote_control_key_id NULLS LAST, s.id) AS rank
  FROM services s JOIN channel_types ct ON ct.type = s.channel_type
) so ON so.service_id = p.service_id
WHERE e.syobocal_tid = @syobocal_tid::integer AND e.count_start > @count::double precision
  AND p.start_at >= @since AND p.start_at < @until AND NOT p.end_undecided
GROUP BY p.service_id, p.event_id, p.start_at, p.related_items, so.rank
ORDER BY p.start_at, so.rank NULLS LAST, p.service_id, p.event_id
LIMIT @max_rows::integer;

-- name: ListDramaNextPrograms :many
-- TMDB の作品 tmdb_series_id のシーズン season_number のエピソードに結びついた番組のうち、エピソードの番号が episode_number より大きく、
-- since から until までに始まる、終了時刻の決まった番組を返す (#1564)。
SELECT p.service_id, p.event_id, p.start_at, m.episode_number::double precision AS episode_number, p.related_items,
  COALESCE(so.rank, 9223372036854775807)::bigint AS service_rank
FROM program_drama_matches m
JOIN programs p ON p.service_id = m.service_id AND p.event_id = m.event_id AND p.start_at = m.start_at
LEFT JOIN (
  -- サービスの並び順 (#2501)。番組表と同じく、チャンネル種別の並び順、管理者の上書き、リモコンのキー、サービス ID の順に、1 から順位を振る。
  SELECT s.id AS service_id,
    row_number() OVER (ORDER BY ct.sort_order, ct.type, s.sort_order NULLS LAST, s.remote_control_key_id NULLS LAST, s.id) AS rank
  FROM services s JOIN channel_types ct ON ct.type = s.channel_type
) so ON so.service_id = p.service_id
WHERE m.tmdb_series_id = @tmdb_series_id::integer AND m.season_number = @season_number::integer
  AND m.episode_number > @episode_number::integer
  AND p.start_at >= @since AND p.start_at < @until AND NOT p.end_undecided
ORDER BY p.start_at, so.rank NULLS LAST, p.service_id, p.event_id
LIMIT @max_rows::integer;

-- name: ListRecordedAnimeCounts :many
-- TID が syobocal_tid のエピソードに結びついた録画履歴の話数 (#1564)。録画済みのエピソードを、続きの放送から外すのに使う。
SELECT DISTINCT anime_count::double precision AS anime_count
FROM recording_history
WHERE syobocal_tid = @syobocal_tid::integer AND anime_count IS NOT NULL;

-- name: ListRecordedDramaEpisodes :many
-- TMDB の作品 tmdb_series_id のシーズン season_number のエピソードに結びついた録画履歴の、エピソードの番号 (#1564)。録画済みのエピソードを、続きの放送から外すのに使う。
SELECT DISTINCT tmdb_episode_number::double precision AS episode_number
FROM recording_history
WHERE tmdb_series_id = @tmdb_series_id::integer AND tmdb_season_number = @season_number::integer AND tmdb_episode_number IS NOT NULL;

-- name: ListWatchedNextEpisodeSources :many
-- ユーザー user_id が since より後に、録画の長さの min_ratio 以上まで再生した録画の、エピソードを読み取る元を、最後に見た新しい順に返す (#1564)。
-- ホームの「続きの放送」で、見たシリーズを決めるのに使う。エピソードを読み取る元は GetRecordingNextEpisodeSource と揃える。
-- 録画中の録画と、長さの分からない録画は、見た割合を出せないので外す。
SELECT rec.id, rec.name, rec.description, rec.extended,
  p.series_episode AS program_series_episode, pa.series_episode AS archived_series_episode,
  e.syobocal_tid, e.count_start, d.tmdb_series_id, d.season_number AS tmdb_season_number, d.episode_number AS tmdb_episode_number,
  w.updated_at
FROM watch_progress w
JOIN recordings rec ON rec.id = w.recording_id
LEFT JOIN programs p ON p.service_id = rec.service_id AND p.event_id = rec.event_id AND p.start_at = rec.start_at
LEFT JOIN program_archives pa ON pa.service_id = rec.service_id AND pa.event_id = rec.event_id AND pa.start_at = rec.start_at
LEFT JOIN recording_anime_episodes e ON e.recording_id = rec.id AND e.count_start = e.count_end
  AND NOT EXISTS (SELECT 1 FROM recording_anime_episodes o WHERE o.recording_id = rec.id AND o.position <> e.position)
LEFT JOIN recording_drama_matches d ON d.recording_id = rec.id
WHERE w.user_id = @user_id AND w.updated_at >= @since
  AND rec.recorded_from IS NOT NULL AND rec.recorded_until IS NOT NULL AND rec.recorded_until > rec.recorded_from
  AND w.position_ms >= extract(epoch FROM (rec.recorded_until - rec.recorded_from)) * 1000 * @min_ratio::double precision
ORDER BY w.updated_at DESC, rec.id
LIMIT @max_rows::integer;

-- name: ListSeriesNextProgramsBatch :many
-- シリーズ名 series[i] ごとに、話数が numbers[i] より大きく、since から until までに始まる、終了時刻の決まった番組を、
-- 放送の早い順に max_rows 件まで返す (#1564)。ホームの「続きの放送」で、見たシリーズをまとめて引く。
SELECT k.series::text AS key_series, c.service_id, c.event_id, c.start_at, c.episode_number, c.related_items, c.service_rank
FROM (SELECT unnest(@series::text[]) AS series, unnest(@numbers::bigint[]) AS number) AS k
CROSS JOIN LATERAL (
  SELECT p.service_id, p.event_id, p.start_at, p.episode_number::double precision AS episode_number, p.related_items,
    COALESCE(so.rank, 9223372036854775807)::bigint AS service_rank
  FROM programs p
  LEFT JOIN (
  -- サービスの並び順 (#2501)。番組表と同じく、チャンネル種別の並び順、管理者の上書き、リモコンのキー、サービス ID の順に、1 から順位を振る。
  SELECT s.id AS service_id,
    row_number() OVER (ORDER BY ct.sort_order, ct.type, s.sort_order NULLS LAST, s.remote_control_key_id NULLS LAST, s.id) AS rank
  FROM services s JOIN channel_types ct ON ct.type = s.channel_type
) so ON so.service_id = p.service_id
  WHERE p.series = k.series AND p.episode_number IS NOT NULL AND p.episode_number > k.number
    AND p.start_at >= @since AND p.start_at < @until AND NOT p.end_undecided
  ORDER BY p.start_at, so.rank NULLS LAST, p.service_id, p.event_id
  LIMIT @max_rows::integer
) c
ORDER BY k.series, c.start_at, c.service_rank, c.service_id, c.event_id;

-- name: ListAnimeNextProgramsBatch :many
-- しょぼいカレンダーの TID tids[i] ごとに、話数が counts[i] より大きく、since から until までに始まる、終了時刻の決まった番組を、
-- 放送の早い順に max_rows 件まで返す (#1564)。1 つの番組が複数のエピソードに結びついたら、小さい話数で 1 行にする (ListAnimeNextPrograms と同じ)。
SELECT k.tid::integer AS key_tid, c.service_id, c.event_id, c.start_at, c.episode_number, c.related_items, c.service_rank
FROM (SELECT unnest(@tids::integer[]) AS tid, unnest(@counts::double precision[]) AS count) AS k
CROSS JOIN LATERAL (
  SELECT p.service_id, p.event_id, p.start_at, min(e.count_start)::double precision AS episode_number, p.related_items,
    COALESCE(so.rank, 9223372036854775807)::bigint AS service_rank
  FROM program_anime_episodes e
  JOIN program_anime_matches m ON m.service_id = e.service_id AND m.start_at = e.start_at
  JOIN programs p ON p.service_id = m.service_id AND p.event_id = m.event_id AND p.start_at = m.start_at
  LEFT JOIN (
  -- サービスの並び順 (#2501)。番組表と同じく、チャンネル種別の並び順、管理者の上書き、リモコンのキー、サービス ID の順に、1 から順位を振る。
  SELECT s.id AS service_id,
    row_number() OVER (ORDER BY ct.sort_order, ct.type, s.sort_order NULLS LAST, s.remote_control_key_id NULLS LAST, s.id) AS rank
  FROM services s JOIN channel_types ct ON ct.type = s.channel_type
) so ON so.service_id = p.service_id
  WHERE e.syobocal_tid = k.tid AND e.count_start > k.count
    AND p.start_at >= @since AND p.start_at < @until AND NOT p.end_undecided
  GROUP BY p.service_id, p.event_id, p.start_at, p.related_items, so.rank
  ORDER BY p.start_at, so.rank NULLS LAST, p.service_id, p.event_id
  LIMIT @max_rows::integer
) c
ORDER BY k.tid, c.start_at, c.service_rank, c.service_id, c.event_id;

-- name: ListRecordedSeriesEpisodesBatch :many
-- シリーズ名が series のどれかの録画履歴の、エピソードを読み取る元 (#1564)。ListRecordedSeriesEpisodes をまとめて引く。
SELECT series::text AS key_series, name, description, series_episode
FROM recording_history WHERE series = ANY(@series::text[]);

-- name: ListRecordedAnimeCountsBatch :many
-- TID が tids のどれかのエピソードに結びついた録画履歴の TID と話数 (#1564)。ListRecordedAnimeCounts をまとめて引く。
SELECT DISTINCT syobocal_tid::integer AS key_tid, anime_count::double precision AS anime_count
FROM recording_history
WHERE syobocal_tid = ANY(@tids::integer[]) AND anime_count IS NOT NULL;

-- name: ListDramaNextProgramsBatch :many
-- TMDB の作品 series_ids[i] のシーズン seasons[i] ごとに、エピソードの番号が episodes[i] より大きく、since から until までに始まる、
-- 終了時刻の決まった番組を、放送の早い順に max_rows 件まで返す (#1564)。ListDramaNextPrograms をまとめて引く。
SELECT k.series_id::integer AS key_series_id, k.season::integer AS key_season,
  c.service_id, c.event_id, c.start_at, c.episode_number, c.related_items, c.service_rank
FROM (
  SELECT unnest(@series_ids::integer[]) AS series_id, unnest(@seasons::integer[]) AS season, unnest(@episodes::integer[]) AS episode
) AS k
CROSS JOIN LATERAL (
  SELECT p.service_id, p.event_id, p.start_at, m.episode_number::double precision AS episode_number, p.related_items,
    COALESCE(so.rank, 9223372036854775807)::bigint AS service_rank
  FROM program_drama_matches m
  JOIN programs p ON p.service_id = m.service_id AND p.event_id = m.event_id AND p.start_at = m.start_at
  LEFT JOIN (
  -- サービスの並び順 (#2501)。番組表と同じく、チャンネル種別の並び順、管理者の上書き、リモコンのキー、サービス ID の順に、1 から順位を振る。
  SELECT s.id AS service_id,
    row_number() OVER (ORDER BY ct.sort_order, ct.type, s.sort_order NULLS LAST, s.remote_control_key_id NULLS LAST, s.id) AS rank
  FROM services s JOIN channel_types ct ON ct.type = s.channel_type
) so ON so.service_id = p.service_id
  WHERE m.tmdb_series_id = k.series_id AND m.season_number = k.season AND m.episode_number > k.episode
    AND p.start_at >= @since AND p.start_at < @until AND NOT p.end_undecided
  ORDER BY p.start_at, so.rank NULLS LAST, p.service_id, p.event_id
  LIMIT @max_rows::integer
) c
ORDER BY k.series_id, k.season, c.start_at, c.service_rank, c.service_id, c.event_id;

-- name: ListRecordedDramaEpisodesBatch :many
-- TMDB の作品 series_ids[i] のシーズン seasons[i] のどれかのエピソードに結びついた録画履歴の、作品とシーズンとエピソードの番号 (#1564)。
-- ListRecordedDramaEpisodes をまとめて引く。
SELECT DISTINCT h.tmdb_series_id::integer AS key_series_id, h.tmdb_season_number::integer AS key_season,
  h.tmdb_episode_number::double precision AS episode_number
FROM recording_history h
JOIN (SELECT unnest(@series_ids::integer[]) AS series_id, unnest(@seasons::integer[]) AS season) AS k
  ON h.tmdb_series_id = k.series_id AND h.tmdb_season_number = k.season
WHERE h.tmdb_episode_number IS NOT NULL;

-- name: ListSeriesFamilyNextProgramsBatch :many
-- シリーズ名が作品名 stems[i] で始まり (作品名そのものは除く)、話数が numbers[i] より大きく、since から until までに始まる、
-- 終了時刻の決まった番組を、放送の早い順に返す (#2023)。番組名にサブタイトルが入り、シリーズ名がエピソードごとに変わる作品のエピソードを探す。
-- 作品名で始まるだけでは同じ作品とは限らないので、呼ぶ側が番組名を読み直して確認する。確認する前に数を絞ると、
-- 作品名で始まる別の番組 (続編や、作品名を含む長い名前の番組) が先に並んだときに、同じ作品のエピソードを落とすので、件数は絞らない。
-- 前方一致は ^@ で書く。starts_with で書くと、作品名ごとに SP-GiST のインデックスで検索できず、番組をすべて読む。
-- MATERIALIZED を外すと、プリペアドステートメントの汎用の計画が期間のインデックスを選び、作品名ごとに期間の番組をすべて読む。
WITH matched AS MATERIALIZED (
  SELECT k.stem, p.service_id, p.event_id, p.start_at, p.end_undecided, p.episode_number, p.related_items, p.name
  FROM (SELECT unnest(@stems::text[]) AS stem, unnest(@numbers::bigint[]) AS number) AS k
  JOIN programs p ON p.series ^@ k.stem AND p.series <> k.stem AND p.episode_number IS NOT NULL AND p.episode_number > k.number
)
SELECT p.stem::text AS key_stem, p.service_id, p.event_id, p.start_at, p.episode_number::double precision AS episode_number,
  p.related_items, p.name, COALESCE(so.rank, 9223372036854775807)::bigint AS service_rank
FROM matched p
LEFT JOIN (
  -- サービスの並び順 (#2501)。番組表と同じく、チャンネル種別の並び順、管理者の上書き、リモコンのキー、サービス ID の順に、1 から順位を振る。
  SELECT s.id AS service_id,
    row_number() OVER (ORDER BY ct.sort_order, ct.type, s.sort_order NULLS LAST, s.remote_control_key_id NULLS LAST, s.id) AS rank
  FROM services s JOIN channel_types ct ON ct.type = s.channel_type
) so ON so.service_id = p.service_id
WHERE p.start_at >= @since AND p.start_at < @until AND NOT p.end_undecided
ORDER BY p.stem, p.start_at, so.rank NULLS LAST, p.service_id, p.event_id;

-- name: ListRecordedSeriesFamilyEpisodesBatch :many
-- シリーズ名が作品名 stems のどれかで始まる (作品名そのものは除く) 録画履歴の、エピソードを読み取る元 (#2023)。
-- 作品名で始まるだけでは同じ作品とは限らないので、呼ぶ側が番組名を読み直して確認する。
-- 前方一致を ^@ で書くのは、ListSeriesFamilyNextProgramsBatch と同じ理由である。
SELECT k.stem::text AS key_stem, h.name, h.description, h.series_episode
FROM unnest(@stems::text[]) AS k(stem)
JOIN recording_history h ON h.series ^@ k.stem AND h.series <> k.stem;

-- name: ListKnownSeries :many
-- series のうち、話数のある番組表の番組か、録画履歴のシリーズ名にあるもの (#2023)。サブタイトルのないエピソードがあるかを確認する。
SELECT p.series::text AS series FROM programs p WHERE p.series = ANY(@series::text[]) AND p.episode_number IS NOT NULL
UNION
SELECT h.series::text AS series FROM recording_history h WHERE h.series = ANY(@series::text[]);

-- name: ListRecordingsOfSeries :many
-- シリーズ名が series のどれかの録画の、エピソードを読み取る元を返す (#3273)。録画履歴に入らない録画にも、サブタイトルのない
-- エピソードがあるかを確認する。シリーズ名は話数のない録画にも入るので、話数があるかは、呼ぶ側が読む。
SELECT rec.name, rec.description, rec.extended,
  p.series_episode AS program_series_episode, pa.series_episode AS archived_series_episode
FROM recordings rec
LEFT JOIN programs p ON p.service_id = rec.service_id AND p.event_id = rec.event_id AND p.start_at = rec.start_at
LEFT JOIN program_archives pa ON pa.service_id = rec.service_id AND pa.event_id = rec.event_id AND pa.start_at = rec.start_at
WHERE rec.series = ANY(@series::text[]);

-- name: ListRecordedSeriesNextCandidates :many
-- シリーズ名が series の録画 (recording_id を除く) の、エピソードを読み取る元と、選ぶのに使う状態 (#3273)。
-- family なら、シリーズ名が series で始まる録画も返す。同じ作品かは、呼ぶ側が番組名を読み直して確認する。
-- シリーズ名のカラムを埋めていない録画も、見落とさないよう返す。録画中の録画と失敗した録画は返さない。
-- 話数を記述子から読む番組を、開始の時刻でも絞る理由は GetRecordingNextEpisodeSource と同じ。
SELECT rec.id, rec.name, rec.description, rec.extended,
  p.series_episode AS program_series_episode, pa.series_episode AS archived_series_episode,
  rec.state, rec.scramble_warning, rec.judged_drops, rec.start_at
FROM (SELECT @series::text AS series, @family::boolean AS family) AS k
CROSS JOIN recordings rec
LEFT JOIN programs p ON p.service_id = rec.service_id AND p.event_id = rec.event_id AND p.start_at = rec.start_at
LEFT JOIN program_archives pa ON pa.service_id = rec.service_id AND pa.event_id = rec.event_id AND pa.start_at = rec.start_at
WHERE rec.id <> @recording_id AND rec.state NOT IN ('recording', 'failed')
  AND (rec.series = k.series OR (rec.series ^@ k.series AND k.family) OR rec.series IS NULL);

-- name: ListRecordedAnimeNextCandidates :many
-- しょぼいカレンダーの TID に結びついた録画 (recording_id を除く) のうち、結びついた話数がどれも count より大きいもの (#3273)。
-- 複数のエピソードに結びついた録画は、最も小さい話数で返す。話数の分からないエピソードを含む録画は、見終えたエピソードかもしれないので返さない。
SELECT rec.id, min(e.count_start)::double precision AS episode_number, rec.state, rec.scramble_warning, rec.judged_drops, rec.start_at
FROM recording_anime_episodes e
JOIN recordings rec ON rec.id = e.recording_id
WHERE e.syobocal_tid = @syobocal_tid::integer AND rec.id <> @recording_id AND rec.state NOT IN ('recording', 'failed')
GROUP BY rec.id
HAVING min(COALESCE(e.count_start, 0)) > @count::double precision;

-- name: ListRecordedDramaNextCandidates :many
-- TMDB の作品 tmdb_series_id のエピソードに結びついた録画 (recording_id を除く) のうち、シーズン season_number の番号が
-- episode_number より大きいものと、次のシーズン next_season_number の第 1 話 (#3273)。
SELECT rec.id, m.season_number::integer AS season_number, m.episode_number::integer AS episode_number,
  rec.state, rec.scramble_warning, rec.judged_drops, rec.start_at
FROM recording_drama_matches m
JOIN recordings rec ON rec.id = m.recording_id
WHERE m.tmdb_series_id = @tmdb_series_id::integer AND rec.id <> @recording_id AND rec.state NOT IN ('recording', 'failed')
  AND ((m.season_number = @season_number::integer AND m.episode_number > @episode_number::integer)
    OR (m.season_number = @next_season_number::integer AND m.episode_number = 1));
