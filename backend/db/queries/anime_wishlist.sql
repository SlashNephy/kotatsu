-- name: ListDueAnimeWishlistConnections :many
-- 見たいリストを取り込み直す時期が来た連携 (#928) を返す。一度も問い合わせていない連携と、前に取り込めてから
-- succeeded_before より前に問い合わせた連携と、取り込めなかったときは、問い合わせ直す日時が now を過ぎた連携。
SELECT user_id, destination FROM anime_record_connections
WHERE wishlist_checked_at IS NULL
  OR (wishlist_error IS NULL AND wishlist_checked_at <= @succeeded_before::timestamptz)
  OR (wishlist_error IS NOT NULL AND COALESCE(wishlist_retry_at, wishlist_checked_at) <= @now::timestamptz)
ORDER BY wishlist_checked_at NULLS FIRST, user_id, destination;

-- name: DeleteAnimeWishlistEntries :exec
DELETE FROM anime_wishlist_entries WHERE user_id = @user_id AND destination = @destination;

-- name: InsertAnimeWishlistEntries :exec
-- 同じ作品が 2 度返ってきたら (見たいと見てるの両方など)、先に返ってきたものを使う。
-- 配列は NULL を持てないので、分からない数は -1 で、分からない文字列は空で渡す。
INSERT INTO anime_wishlist_entries (
  user_id, destination, work_id, status, title, next_episode_id, next_episode_number, next_episode_number_text, next_episode_title,
  progress, episodes_count, season_year, season_name, image_url, fetched_at
)
SELECT @user_id, @destination, t.work_id, t.status, t.title, NULLIF(t.next_episode_id, ''), NULLIF(t.next_episode_number, -1),
  NULLIF(t.next_episode_number_text, ''), NULLIF(t.next_episode_title, ''), NULLIF(t.progress, -1), NULLIF(t.episodes_count, -1),
  NULLIF(t.season_year, -1), NULLIF(t.season_name, ''),
  -- Annict の作品は、高画質の画像があれば、そちらを使う (#1315)。
  COALESCE((
    SELECT a.image_url FROM anime_works w JOIN anime_artworks a ON a.mal_id = w.mal_id
    WHERE @destination::text = 'annict' AND w.annict_work_id = t.work_id AND a.image_url IS NOT NULL
    ORDER BY w.source = 'annict' DESC, w.syobocal_tid, w.position LIMIT 1
  ), NULLIF(t.image_url, '')), @now
FROM (
  SELECT unnest(@work_ids::integer[]) AS work_id, unnest(@statuses::text[]) AS status, unnest(@titles::text[]) AS title,
    unnest(@next_episode_ids::text[]) AS next_episode_id, unnest(@next_episode_numbers::integer[]) AS next_episode_number,
    unnest(@next_episode_number_texts::text[]) AS next_episode_number_text, unnest(@next_episode_titles::text[]) AS next_episode_title,
    unnest(@progresses::integer[]) AS progress, unnest(@episodes_counts::integer[]) AS episodes_count,
    unnest(@season_years::integer[]) AS season_year, unnest(@season_names::text[]) AS season_name, unnest(@image_urls::text[]) AS image_url
) AS t
ON CONFLICT (user_id, destination, work_id) DO NOTHING;

-- name: AdvanceAnimeWishlistProgress :execrows
-- kotatsu が記録先にエピソードを記録できたら、次に取り込むまでの間も画面が古くならないよう、見たいリストの進み具合を進める (#1230)。
-- 進み具合は戻さない。記録した話数以下の「次に見るエピソード」は、もう次ではないので消し、次に取り込むときに引き直す。
-- 変わる行だけを更新し、その数を返す。
UPDATE anime_wishlist_entries SET
  progress = GREATEST(COALESCE(progress, 0), @episode_number::integer),
  next_episode_id = CASE WHEN next_episode_number <= @episode_number::integer THEN NULL ELSE next_episode_id END,
  next_episode_number_text = CASE WHEN next_episode_number <= @episode_number::integer THEN NULL ELSE next_episode_number_text END,
  next_episode_title = CASE WHEN next_episode_number <= @episode_number::integer THEN NULL ELSE next_episode_title END,
  next_episode_number = CASE WHEN next_episode_number <= @episode_number::integer THEN NULL ELSE next_episode_number END
WHERE user_id = @user_id AND destination = @destination AND work_id = ANY(@work_ids::integer[])
  AND (progress IS NULL OR progress < @episode_number::integer OR next_episode_number <= @episode_number::integer);

-- name: FinishAnimeWishlistImport :execrows
-- 見たいリストを問い合わせた結果を残す。取り込めたら (error が NULL)、取り込めた日時を進め、理由を消す。
-- 取り込めなければ、問い合わせ直す日時 (retry_at) を残す。
-- 連携を外した後なら、何も書かない。
UPDATE anime_record_connections SET
  wishlist_checked_at = @now::timestamptz,
  wishlist_imported_at = CASE WHEN sqlc.narg('error')::text IS NULL THEN @now::timestamptz ELSE wishlist_imported_at END,
  wishlist_error = sqlc.narg('error')::text,
  wishlist_retry_at = sqlc.narg('retry_at')::timestamptz
WHERE user_id = @user_id AND destination = @destination;

-- name: ListAnimeWishlistEntries :many
SELECT * FROM anime_wishlist_entries WHERE user_id = @user_id ORDER BY destination, work_id;

-- name: ListAnimeWorksByExternalIDs :many
-- Annict の作品 ID か AniList の ID が、どれかに当たる作品の対応を返す (#928)。
SELECT w.syobocal_tid, w.annict_work_id, w.anilist_id
FROM anime_works w
WHERE (w.annict_work_id = ANY(@annict_work_ids::integer[]) OR w.anilist_id = ANY(@anilist_ids::integer[]))
  -- TID ごとに、自前の対応 (annict) があればそれを、なければ arm の対応を使う (#1223)。
  AND (w.source = 'annict' OR NOT EXISTS (SELECT 1 FROM anime_works o WHERE o.syobocal_tid = w.syobocal_tid AND o.source = 'annict'))
ORDER BY w.syobocal_tid, w.position;

-- name: ListAnimeWishlistPrograms :many
-- TID に結びついた番組のうち、since から until までに始まる、終了時刻の決まった番組を返す (#928)。
-- 2 話連続の放送のように、1 つの番組が同じ TID のエピソードに何度も結びついても、1 行にする。
SELECT DISTINCT ON (p.service_id, p.event_id, e.syobocal_tid)
  e.syobocal_tid::integer AS syobocal_tid, p.service_id, p.event_id, p.start_at, p.end_at, p.name, p.related_items,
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
WHERE e.syobocal_tid = ANY(@syobocal_tids::integer[])
  AND p.start_at >= @since AND p.start_at < @until AND NOT p.end_undecided
ORDER BY p.service_id, p.event_id, e.syobocal_tid;

-- name: LockAnimeWishlistRule :exec
-- 見たいリストの作品からルールを作るとき (#928)、同じ作品のルールを重ねて作らないよう、TID ごとにトランザクションの終わりまで待ち合わせる。
SELECT pg_advisory_xact_lock(hashtext('kotatsu.anime_wishlist_rule'), @syobocal_tid::integer);

-- name: ListAnimeLibraryPrograms :many
-- 視聴管理の画面 (#1231) の、TID に結びついた番組のうち、until より前に始まり、now より後に終わる番組を返す。放送中の番組も次の放送とする。
-- 2 話連続の放送のように、1 つの番組が同じ TID のエピソードに何度も結びついたら、話数の範囲をまとめて 1 行にする。
-- 話数のない放送 (特番など) の話数は、-1 にする。
-- 再放送と最終話のマークは、結びついたエピソードのどれかに付いていれば付ける。
SELECT e.syobocal_tid::integer AS syobocal_tid, p.service_id, p.event_id, p.start_at,
  COALESCE(min(e.count_start), -1)::double precision AS count_start, COALESCE(max(e.count_end), -1)::double precision AS count_end,
  bool_or(e.is_rerun)::boolean AS is_rerun, bool_or(e.is_last)::boolean AS is_last
FROM program_anime_episodes e
JOIN program_anime_matches m ON m.service_id = e.service_id AND m.start_at = e.start_at
JOIN programs p ON p.service_id = m.service_id AND p.event_id = m.event_id AND p.start_at = m.start_at
LEFT JOIN (
  -- サービスの並び順 (#2501)。番組表と同じく、チャンネル種別の並び順、管理者の上書き、リモコンのキー、サービス ID の順に、1 から順位を振る。
  SELECT s.id AS service_id,
    row_number() OVER (ORDER BY ct.sort_order, ct.type, s.sort_order NULLS LAST, s.remote_control_key_id NULLS LAST, s.id) AS rank
  FROM services s JOIN channel_types ct ON ct.type = s.channel_type
) so ON so.service_id = p.service_id
WHERE e.syobocal_tid = ANY(@syobocal_tids::integer[]) AND p.end_at > @now AND p.start_at < @until
GROUP BY e.syobocal_tid, p.service_id, p.event_id, p.start_at, so.rank
ORDER BY p.start_at, so.rank NULLS LAST, p.service_id, e.syobocal_tid;

-- name: ListAnimeLibraryRecordings :many
-- 視聴管理の画面 (#1231) の、TID に結びついたエピソードの録画を返す。話数のない録画と、録れなかった録画、中止した録画は返さない。
-- 同じエピソードの録画はサービスの並び順で並べ、同じサービスの中では新しく録ったものを先に並べる。
SELECT e.syobocal_tid::integer AS syobocal_tid, e.count_start::double precision AS count_start,
  e.count_end::double precision AS count_end, e.subtitle, r.id AS recording_id
FROM recording_anime_episodes e
JOIN recordings r ON r.id = e.recording_id
LEFT JOIN (
  -- サービスの並び順 (#2501)。番組表と同じく、チャンネル種別の並び順、管理者の上書き、リモコンのキー、サービス ID の順に、1 から順位を振る。
  SELECT s.id AS service_id,
    row_number() OVER (ORDER BY ct.sort_order, ct.type, s.sort_order NULLS LAST, s.remote_control_key_id NULLS LAST, s.id) AS rank
  FROM services s JOIN channel_types ct ON ct.type = s.channel_type
) so ON so.service_id = r.service_id
WHERE e.syobocal_tid = ANY(@syobocal_tids::integer[]) AND e.count_start IS NOT NULL AND e.count_end IS NOT NULL AND r.state NOT IN ('stopped', 'failed')
ORDER BY e.syobocal_tid, e.count_start, e.count_end, so.rank NULLS LAST, r.service_id, r.recorded_from DESC, r.id;

-- name: ListAnimeLibraryRecentBroadcasts :many
-- 視聴管理の画面 (#1233) の、TID ごとの、since から now までに始まった放送を、新しい順に返す。「今日」「昨日」「終了」のバッジに使う。
-- 過去の番組は、放送が終わってしばらくするとアーカイブに移るので、番組ではなく、番組の結びつきの開始時刻と話数とマークだけを読む。
-- 画面は見終えたエピソードの放送を除いて「今日」「昨日」を決めるので、放送ごとに話数を返す。局によって放送が遅れ、見終えたエピソードを遅れて
-- 放送することがあるため。2 話連続の放送のように、1 つの放送が同じ TID のエピソードに何度も結びついたら、話数の範囲をまとめて 1 行にする。
-- 話数のない放送 (特番など) の話数は、-1 にする。再放送と最終話のマークは、結びついたエピソードのどれかに付いていれば付ける。
-- max_count_end は、TID ごとの、since から now までに始まった放送の話数のうち最も大きいもの。次のエピソードが放送されたかを決めるのに使う (#2630)。
-- 局によって放送が遅れるので、最も新しい放送ではなく、すべての放送から求める。話数のある放送がなければ -1 を返す。
SELECT e.syobocal_tid::integer AS syobocal_tid, e.start_at,
  COALESCE(max(e.count_end), -1)::double precision AS count_end,
  bool_or(e.is_rerun)::boolean AS is_rerun, bool_or(e.is_last)::boolean AS is_last,
  COALESCE(max(max(e.count_end)) OVER (PARTITION BY e.syobocal_tid), -1)::double precision AS max_count_end
FROM program_anime_episodes e
WHERE e.syobocal_tid = ANY(@syobocal_tids::integer[]) AND e.start_at >= @since AND e.start_at < @now
GROUP BY e.syobocal_tid, e.service_id, e.start_at
ORDER BY e.syobocal_tid, e.start_at DESC, e.service_id;

-- name: GetAnimeWishlistImageURL :one
-- ユーザーの見たいリストの、記録先の作品の画像の URL を返す (#1235)。画像をプロキシするときに、ユーザーの見たいリストにある作品に限るため。
SELECT image_url FROM anime_wishlist_entries
WHERE user_id = @user_id AND destination = @destination AND work_id = @work_id AND image_url IS NOT NULL;

-- name: ListAnimeArtworkTargets :many
-- 見たいリストの Annict の作品のうち、高画質の画像をまだ引いていないか、引き直す時期が来た作品の MyAnimeList の ID を返す (#1315)。
SELECT DISTINCT w.mal_id::integer AS mal_id
FROM anime_wishlist_entries e
JOIN anime_works w ON w.annict_work_id = e.work_id
WHERE e.destination = 'annict' AND w.mal_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM anime_artworks a WHERE a.mal_id = w.mal_id AND a.fetched_at >= @stale_before)
ORDER BY 1
LIMIT @max_count;

-- name: UpsertAnimeArtwork :exec
INSERT INTO anime_artworks (mal_id, image_url, fetched_at) VALUES (@mal_id, @image_url, @now)
ON CONFLICT (mal_id) DO UPDATE SET image_url = excluded.image_url, fetched_at = excluded.fetched_at;

-- name: ApplyAnimeArtworks :exec
-- 見たいリストの Annict の作品の画像を、引いた高画質の画像にする (#1315)。
-- 1 つの作品に作品 ID の対応が複数あれば、取り込むとき (InsertAnimeWishlistEntries) と同じ順で 1 つを選ぶ。
UPDATE anime_wishlist_entries e SET image_url = chosen.image_url
FROM (
  SELECT DISTINCT ON (w.annict_work_id) w.annict_work_id, a.image_url
  FROM anime_works w JOIN anime_artworks a ON a.mal_id = w.mal_id
  WHERE w.annict_work_id IS NOT NULL AND a.image_url IS NOT NULL
  ORDER BY w.annict_work_id, w.source = 'annict' DESC, w.syobocal_tid, w.position
) AS chosen
WHERE e.destination = 'annict' AND e.work_id = chosen.annict_work_id AND e.image_url IS DISTINCT FROM chosen.image_url;
