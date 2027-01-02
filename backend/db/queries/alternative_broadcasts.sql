-- name: GetAlternativeSource :one
-- 同じエピソードの別の放送 (#3275) を探す、元の番組を返す。エピソードを読む番組名、概要、詳細、シリーズの記述子の話数と、
-- 同じイベントを共有する番組を見分けるための relatedItems。
SELECT service_id, event_id, start_at, end_at, name, description_normalized, extended_normalized, series_episode, related_items
FROM programs
WHERE service_id = @service_id AND event_id = @event_id;

-- name: ListAlternativeCandidates :many
-- 同じエピソードかもしれない、これから始まる、終了時刻の決まった番組を、放送の早い順に返す (#3275)。次のどれかに当たる番組に絞り、
-- 同じエピソードかは Go で決める (episode.Alternatives)。管理者が無効にした放送波 (設計書 3.1) の番組は返さない。空の配列と NULL の条件には、どの番組も当たらない。
--   - しょぼいカレンダーの作品と話数が同じ。
--   - 話数が同じ。局によって番組名の飾りが違うので、シリーズ名では絞らない。
--   - シリーズ名が、元の番組の作品名 work で始まる。話数が違う放送も、毎週同じ概要を見分けるのに要る。
--   - 概要が元の番組と同じ。シリーズ名の前に飾りの付いた放送の話数からも、毎週同じ概要を見分ける。
--   - 元の番組と時間が重なる。サブタイトルだけが読める番組は、時間が重なるときだけ同じエピソードとみなす。
SELECT p.service_id, p.event_id, p.start_at, p.end_at, p.name, p.description_normalized, p.extended_normalized, p.series_episode, p.related_items,
  s.channel_type, s.channel, s.name AS service_name
FROM programs p
JOIN services s ON s.id = p.service_id
JOIN channel_types ct ON ct.type = s.channel_type AND ct.enabled
WHERE p.start_at > @now::timestamptz AND NOT p.end_undecided AND (
  p.episode_number = sqlc.narg(episode_number)::integer
  OR p.series ^@ sqlc.narg(work)::text
  OR p.description_normalized = sqlc.narg(description)::text
  OR (p.start_at < @target_end_at::timestamptz AND p.end_at > @target_start_at::timestamptz)
  OR EXISTS (
    SELECT 1 FROM program_anime_episodes e
    WHERE e.service_id = p.service_id AND e.start_at = p.start_at
      AND e.syobocal_tid = sqlc.narg(syobocal_tid)::integer AND e.count_start = sqlc.narg(anime_count)::double precision
  )
)
-- 同じ時刻に始まる番組は、番組表と同じサービスの並び順 (#2501) にする。
ORDER BY p.start_at, ct.sort_order, ct.type, s.sort_order NULLS LAST, s.remote_control_key_id NULLS LAST, s.id, p.event_id
LIMIT @max_rows::integer;
