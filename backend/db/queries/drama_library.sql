-- name: ListDramaWatchlistEntries :many
-- ユーザーの見ている作品と見たい作品 (#1652) を、足した順に返す。見た作品は視聴管理の画面に並べないので返さない。
SELECT * FROM drama_watchlist_entries WHERE user_id = @user_id AND status <> 'completed' ORDER BY created_at, tmdb_series_id;

-- name: UpdateDramaWatchlistStatus :execrows
-- 作品の状態が from なら、to に変える。最後のエピソードまで見たら見た作品にし、最後のエピソードを見たことを外したら見ている作品に戻すのに使う。
UPDATE drama_watchlist_entries SET status = @to_status, updated_at = @now
WHERE user_id = @user_id AND tmdb_series_id = @tmdb_series_id AND status = @from_status;

-- name: DramaHasLaterBroadcast :one
-- 作品の、now より後に始まる番組のうち、エピソード (season, episode) より後のエピソードか、エピソードの分からない番組があるかどうか。
-- 放送中の作品は、TMDB のエピソードの一覧が放送に合わせて足されるので、これからの放送が残る間は見終えたとしないのに使う。
SELECT EXISTS (
  SELECT 1 FROM program_drama_matches m
  WHERE m.tmdb_series_id = @tmdb_series_id::integer AND m.start_at > @now
    AND (m.season_number IS NULL OR m.episode_number IS NULL
      OR (m.season_number > 0 AND (m.season_number, m.episode_number) > (@season_number::integer, @episode_number::integer)))
) AS later;

-- name: ListDramaWatchedEpisodesOf :many
-- ユーザーが見た、作品 tmdb_series_id のエピソードを返す。
SELECT season_number, episode_number FROM drama_watched_episodes
WHERE user_id = @user_id AND tmdb_series_id = @tmdb_series_id
ORDER BY season_number, episode_number;

-- name: GetDramaWatchlistStatus :one
SELECT status FROM drama_watchlist_entries WHERE user_id = @user_id AND tmdb_series_id = @tmdb_series_id;

-- name: UpsertDramaWatchlistEntry :exec
-- 作品を見ている作品か見たい作品に足す。足してあれば、状態だけを変え、足した日時は残す。
INSERT INTO drama_watchlist_entries (user_id, tmdb_series_id, status, created_at, updated_at)
VALUES (@user_id, @tmdb_series_id, @status, @now, @now)
ON CONFLICT (user_id, tmdb_series_id) DO UPDATE SET status = excluded.status, updated_at = excluded.updated_at;

-- name: DeleteDramaWatchlistEntry :execrows
DELETE FROM drama_watchlist_entries WHERE user_id = @user_id AND tmdb_series_id = @tmdb_series_id;

-- name: DramaSeriesLinked :one
-- 作品が、番組か録画に結びついているかどうか。見ている作品には、結びつきのある作品だけを足せる。
SELECT (EXISTS (SELECT 1 FROM program_drama_matches p WHERE p.tmdb_series_id = @series_id::integer)
  OR EXISTS (SELECT 1 FROM recording_drama_matches r WHERE r.tmdb_series_id = @series_id::integer))::boolean AS linked;

-- name: InsertDramaWatchedEpisode :execrows
-- 見たエピソードを足す。もう見たエピソードなら、何もしない (見た日時とソースは、最初に足したものを残す)。
INSERT INTO drama_watched_episodes (user_id, tmdb_series_id, season_number, episode_number, source, watched_at)
VALUES (@user_id, @tmdb_series_id, @season_number, @episode_number, @source, @now)
ON CONFLICT (user_id, tmdb_series_id, season_number, episode_number) DO NOTHING;

-- name: DeleteDramaWatchedEpisode :execrows
DELETE FROM drama_watched_episodes
WHERE user_id = @user_id AND tmdb_series_id = @tmdb_series_id AND season_number = @season_number AND episode_number = @episode_number;

-- name: DeleteDramaEpisodeWatchProgress :exec
-- エピソードに結びついた番組の、ユーザーの見た区間を消す。番組の結びつきが消えても録画の結びつきは残るので、録画した番組の区間も消す。
DELETE FROM anime_watch_progress w
WHERE w.user_id = @user_id AND (
  EXISTS (
    SELECT 1 FROM program_drama_matches m
    WHERE m.service_id = w.service_id AND m.start_at = w.start_at
      AND m.tmdb_series_id = @tmdb_series_id::integer AND m.season_number = @season_number::integer AND m.episode_number = @episode_number::integer
  )
  OR EXISTS (
    SELECT 1 FROM recording_drama_matches m
    JOIN recordings r ON r.id = m.recording_id
    WHERE r.service_id = w.service_id AND r.start_at = w.start_at
      AND m.tmdb_series_id = @tmdb_series_id::integer AND m.season_number = @season_number::integer AND m.episode_number = @episode_number::integer
  )
);

-- name: DramaEpisodeWatched :one
SELECT EXISTS (
  SELECT 1 FROM drama_watched_episodes
  WHERE user_id = @user_id AND tmdb_series_id = @tmdb_series_id AND season_number = @season_number AND episode_number = @episode_number
) AS watched;

-- name: ListDramaWatchedEpisodes :many
-- ユーザーが見た、作品 tmdb_series_ids のエピソードを返す。
SELECT tmdb_series_id, season_number, episode_number FROM drama_watched_episodes
WHERE user_id = @user_id AND tmdb_series_id = ANY(@tmdb_series_ids::integer[])
ORDER BY tmdb_series_id, season_number, episode_number;

-- name: ListDramaLibraryPrograms :many
-- 視聴管理の画面 (#1652) の、作品に結びついた番組のうち、until より前に始まり、now より後に終わる番組を返す。放送中の番組も次の放送とする。
SELECT m.tmdb_series_id::integer AS tmdb_series_id, m.season_number, m.episode_number,
  p.service_id, p.event_id, p.start_at, p.name, p.series_repeat
FROM program_drama_matches m
JOIN programs p ON p.service_id = m.service_id AND p.event_id = m.event_id AND p.start_at = m.start_at
LEFT JOIN (
  -- サービスの並び順 (#2501)。番組表と同じく、チャンネル種別の並び順、管理者の上書き、リモコンのキー、サービス ID の順に、1 から順位を振る。
  SELECT s.id AS service_id,
    row_number() OVER (ORDER BY ct.sort_order, ct.type, s.sort_order NULLS LAST, s.remote_control_key_id NULLS LAST, s.id) AS rank
  FROM services s JOIN channel_types ct ON ct.type = s.channel_type
) so ON so.service_id = p.service_id
WHERE m.tmdb_series_id = ANY(@tmdb_series_ids::integer[]) AND p.end_at > @now AND p.start_at < @until
ORDER BY p.start_at, so.rank NULLS LAST, p.service_id;

-- name: ListDramaLibraryRecentBroadcasts :many
-- 視聴管理の画面 (#1652) の、作品ごとの、since から now までに始まった最も新しい放送を返す。「昨日」「終了」のバッジに使う。
-- 過去の番組は、放送が終わってしばらくするとアーカイブに移るので、番組ではなく、番組の結びつきの開始時刻とエピソードだけを読む。
SELECT DISTINCT ON (m.tmdb_series_id)
  m.tmdb_series_id::integer AS tmdb_series_id, m.start_at, m.season_number, m.episode_number
FROM program_drama_matches m
WHERE m.tmdb_series_id = ANY(@tmdb_series_ids::integer[]) AND m.start_at >= @since AND m.start_at < @now
ORDER BY m.tmdb_series_id, m.start_at DESC, m.service_id;

-- name: ListDramaLibraryRecordings :many
-- 視聴管理の画面 (#1652) の、作品のエピソードに結びついた録画を返す。エピソードのない録画と、録れなかった録画、中止した録画は返さない。
-- 同じエピソードの録画は、新しく録ったものを先に並べる。
SELECT m.tmdb_series_id::integer AS tmdb_series_id, m.season_number::integer AS season_number,
  m.episode_number::integer AS episode_number, r.id AS recording_id
FROM recording_drama_matches m
JOIN recordings r ON r.id = m.recording_id
WHERE m.tmdb_series_id = ANY(@tmdb_series_ids::integer[]) AND m.episode_number IS NOT NULL AND r.state NOT IN ('stopped', 'failed')
ORDER BY m.tmdb_series_id, m.season_number, m.episode_number, r.recorded_from DESC, r.id;

-- name: ListTMDBSeasonsOf :many
-- 作品 series_ids の、キャッシュにあるシーズンを返す。
SELECT * FROM tmdb_seasons WHERE series_id = ANY(@series_ids::integer[]) ORDER BY series_id, season_number;

-- name: GetDramaRecordSettings :one
SELECT * FROM drama_record_settings WHERE user_id = @user_id;

-- name: UpsertDramaRecordSettings :one
INSERT INTO drama_record_settings (user_id, threshold_percent, updated_at)
VALUES (@user_id, @threshold_percent, @now)
ON CONFLICT (user_id) DO UPDATE SET threshold_percent = EXCLUDED.threshold_percent, updated_at = EXCLUDED.updated_at
RETURNING *;
