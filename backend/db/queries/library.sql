-- name: LockRecording :one
-- 録画を変える前に、ロックして読む。
SELECT * FROM recordings WHERE id = @id FOR UPDATE;

-- name: SetRecordingProtected :exec
UPDATE recordings SET protected = @protected, updated_at = @now WHERE id = @id;

-- name: UpsertTag :one
-- 名前のタグを作り、ID を返す。すでにあれば、そのタグの ID を返す。
INSERT INTO tags (id, name, created_at) VALUES (@id, @name, @now)
ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name
RETURNING id;

-- name: DeleteRecordingTags :exec
DELETE FROM recording_tags WHERE recording_id = @recording_id;

-- name: InsertRecordingTag :exec
INSERT INTO recording_tags (recording_id, tag_id) VALUES (@recording_id, @tag_id) ON CONFLICT DO NOTHING;

-- name: ListRecordingTags :many
-- 録画 recording_ids のタグを、録画ごとに名前の順で、タグが付いている録画の数と一緒に返す。
-- 件数は、タグごとに 1 回だけ数える。MATERIALIZED を外すと、録画とタグの組ごとに数え直し、多くの録画に付いたタグで遅くなる。
WITH target AS MATERIALIZED (
  SELECT rt.recording_id, rt.tag_id FROM recording_tags rt WHERE rt.recording_id = ANY(@recording_ids::uuid[])
), counts AS MATERIALIZED (
  SELECT c.tag_id, count(*) AS recordings FROM recording_tags c
  WHERE c.tag_id IN (SELECT tag_id FROM target)
  GROUP BY c.tag_id
)
SELECT target.recording_id, t.id, t.name, counts.recordings::bigint AS recordings
FROM target
JOIN tags t ON t.id = target.tag_id
JOIN counts ON counts.tag_id = t.id
ORDER BY target.recording_id, t.name;

-- name: ListTags :many
-- タグを、付いている録画の数と一緒に、名前の順で返す。
SELECT t.id, t.name, count(rt.recording_id)::bigint AS recordings FROM tags t
LEFT JOIN recording_tags rt ON rt.tag_id = t.id
GROUP BY t.id, t.name
ORDER BY t.name;

-- name: UpsertWatchProgress :exec
INSERT INTO watch_progress (user_id, recording_id, position_ms, updated_at) VALUES (@user_id, @recording_id, @position_ms, @now)
ON CONFLICT (user_id, recording_id) DO UPDATE SET position_ms = EXCLUDED.position_ms, updated_at = EXCLUDED.updated_at;

-- name: DeleteWatchProgress :exec
-- ユーザーの録画の再生位置を消す。続きから見るの一覧から外すのに使う (#1074)。
DELETE FROM watch_progress WHERE user_id = @user_id AND recording_id = @recording_id;

-- name: ListContinueWatching :many
-- ユーザーが途中まで見た録画を、最後に見た新しい順に返す (続きから見る)。
-- 少しだけ見た録画 (min_position_ms より前) は外す。終わりの end_margin_ms 以内まで見た録画と、
-- 録画の長さの finished_ratio 以上を見た録画は、見終えたものとして外す (#1301)。
-- 録画中の録画は、終わりが決まっていないので外さない。
SELECT sqlc.embed(r), w.updated_at AS watched_at FROM watch_progress w
JOIN recordings r ON r.id = w.recording_id
WHERE w.user_id = @user_id AND w.position_ms >= @min_position_ms::bigint
  AND (r.recorded_until IS NULL
    OR w.position_ms < least(
      extract(epoch FROM (r.recorded_until - r.recorded_from)) * 1000 - @end_margin_ms::bigint,
      extract(epoch FROM (r.recorded_until - r.recorded_from)) * 1000 * @finished_ratio::double precision
    ))
ORDER BY w.updated_at DESC, r.id DESC
LIMIT @max_count;

-- name: UpsertLibraryWatchProgress :exec
-- ユーザーの、ライブラリのファイルの再生位置を、ファイルのライブラリ、パス、名前、長さと一緒に保存する (#1734、#2297)。
-- Google Drive では、ファイルの ID が同じでもパスが変わりうるので、パスも書き直す。
INSERT INTO library_watch_progress (user_id, file_id, position_ms, updated_at, library, path, name, duration_ms)
VALUES (@user_id, @file_id, @position_ms, @now, @library::text, @path::text, @name::text, sqlc.narg(duration_ms)::bigint)
ON CONFLICT (user_id, file_id) DO UPDATE SET position_ms = EXCLUDED.position_ms, updated_at = EXCLUDED.updated_at,
  library = EXCLUDED.library, path = EXCLUDED.path, name = EXCLUDED.name, duration_ms = EXCLUDED.duration_ms;

-- name: DeleteOtherLibraryWatchProgress :exec
-- 同じライブラリとパスの、ファイル file_id 以外の再生位置を消す (#2297)。ファイルを書き換えると ID が変わり、前のファイルの位置は使わないので、
-- 続きから見るに同じファイルを 2 つ並べない。
DELETE FROM library_watch_progress
WHERE user_id = @user_id AND library = @library::text AND path = @path::text AND file_id <> @file_id;

-- name: DeleteLibraryWatchProgress :exec
-- ユーザーの、ライブラリのファイル file_id の再生位置を消す。続きから見るの一覧から外すのに使う (#2297)。
DELETE FROM library_watch_progress WHERE user_id = @user_id AND file_id = @file_id;

-- name: ListContinueWatchingLibraryFiles :many
-- ユーザーが途中まで見たライブラリのファイルを、最後に見た新しい順に返す (続きから見る、#2297)。
-- 外し方は録画 (ListContinueWatching) と同じ。長さが分からないファイルは外さない。
-- 設定から外したライブラリのファイルは開けないので、libraries にあるライブラリのものだけを返す。
-- ライブラリとパスを持つ前に保存した行 (library が NULL) も、開き直せないので返さない。
SELECT w.file_id, w.library::text AS library, w.path::text AS path, w.name::text AS name, w.position_ms, w.duration_ms, w.updated_at
FROM library_watch_progress w
WHERE w.user_id = @user_id AND w.library = ANY(@libraries::text[]) AND w.position_ms >= @min_position_ms::bigint
  AND (w.duration_ms IS NULL
    OR w.position_ms < least(w.duration_ms - @end_margin_ms::bigint, w.duration_ms * @finished_ratio::double precision))
ORDER BY w.updated_at DESC, w.file_id DESC
LIMIT @max_count;

-- name: GetLibraryWatchProgress :one
SELECT position_ms FROM library_watch_progress WHERE user_id = @user_id AND file_id = @file_id;

-- name: DeleteAllLibraryWatchProgress :execrows
-- ユーザーの、ライブラリのファイルの再生位置をすべて消す (#1366、#1734)。
DELETE FROM library_watch_progress WHERE user_id = @user_id;

-- name: DeleteLibraryWatchProgressBefore :execrows
-- 最後に更新してから before より経った、ライブラリのファイルの再生位置を、古い順に max_count 件まで消す (#1366、#1734)。
DELETE FROM library_watch_progress WHERE (user_id, file_id) IN (
  SELECT w.user_id, w.file_id FROM library_watch_progress w WHERE w.updated_at < @before ORDER BY w.updated_at LIMIT @max_count
);

-- name: DeleteAllWatchProgress :execrows
-- ユーザーの再生位置をすべて消す (#1366)。
DELETE FROM watch_progress WHERE user_id = @user_id;

-- name: DeleteWatchProgressBefore :execrows
-- 最後に更新してから before より経った再生位置を、古い順に max_count 件まで消す (#1366)。
DELETE FROM watch_progress WHERE (user_id, recording_id) IN (
  SELECT w.user_id, w.recording_id FROM watch_progress w WHERE w.updated_at < @before ORDER BY w.updated_at LIMIT @max_count
);

-- name: ListWatchProgress :many
SELECT * FROM watch_progress WHERE user_id = @user_id AND recording_id = ANY(@recording_ids::uuid[]);

-- name: MarkRecordingWatchedByPosition :exec
-- ユーザーの録画を、再生位置 position_ms が終わりの近くなら、視聴済みにする (#2183)。
-- 終わりの近くかは、続きから見るの一覧から外す判定 (ListContinueWatching) と同じく決める。
-- 録画中の録画は、終わりが決まっていないので付けない。視聴済みの録画は、付けた日時も付け方も変えない。
INSERT INTO recording_watched (user_id, recording_id, source, watched_at)
SELECT @user_id, r.id, 'playback', @now FROM recordings r
WHERE r.id = @recording_id AND r.recorded_until IS NOT NULL
  AND @position_ms::bigint >= least(
    extract(epoch FROM (r.recorded_until - r.recorded_from)) * 1000 - @end_margin_ms::bigint,
    extract(epoch FROM (r.recorded_until - r.recorded_from)) * 1000 * @finished_ratio::double precision
  )
ON CONFLICT (user_id, recording_id) DO NOTHING;

-- name: UpsertRecordingWatched :exec
-- ユーザーの録画を、手で視聴済みにする (#2183)。視聴済みの録画は、付けた日時も付け方も変えない。
INSERT INTO recording_watched (user_id, recording_id, source, watched_at) VALUES (@user_id, @recording_id, 'manual', @now)
ON CONFLICT (user_id, recording_id) DO NOTHING;

-- name: DeleteRecordingWatched :exec
-- ユーザーの録画の、視聴済みの記録を消す (#2183)。
DELETE FROM recording_watched WHERE user_id = @user_id AND recording_id = @recording_id;

-- name: ListRecordingWatched :many
-- ユーザーが視聴済みにした録画を、recording_ids の中から返す (#2183)。
SELECT recording_id FROM recording_watched WHERE user_id = @user_id AND recording_id = ANY(@recording_ids::uuid[]);

-- name: SearchRecordings :many
-- 録画を、録画を始めた日時の新しい順に返す。絞り込まない条件は NULL か空にする。
-- キーワードは、NFKC で正規化して LIKE のために逃がしたものを渡し、正規化した番組名か概要に当てる (設計書 3.5、#1044)。
-- ジャンルは、大分類 (lv1) のどれかに当たる録画を返す (#468)。
-- caption_grams を渡すと、自動生成の字幕か ARIB 字幕のどちらかがあり、その字幕の gram がそれをすべて含む録画に絞る (#2214、#2217)。
-- 自動生成の字幕の gram が今の字幕のものでない録画は、候補に残す。
-- 当たった字幕を先に集めるのは、gram のインデックスを使うためである。録画ごとに EXISTS で確認すると、すべての字幕の gram を展開して比較する。
-- caption_grams が空なら (必ず含む文字が決まらないとき)、gram では絞れないので、字幕があることだけを確認する。
-- before_at と before_id より前 (古い) の録画だけを返し、ページを送る。2 つは、両方を渡すか、両方を NULL にする。
-- 並び順をパラメーターで切り替えると、インデックスの順に読めなくなるので、古い順は SearchRecordingsOldest に分ける。
SELECT r.* FROM recordings r
WHERE (cardinality(@states::text[]) = 0 OR r.state = ANY(@states::text[]))
  AND (cardinality(@service_ids::bigint[]) = 0 OR r.service_id = ANY(@service_ids::bigint[]))
  AND (cardinality(@tag_ids::uuid[]) = 0 OR EXISTS (
    SELECT 1 FROM recording_tags rt WHERE rt.recording_id = r.id AND rt.tag_id = ANY(@tag_ids::uuid[])
  ))
  AND (sqlc.narg(keyword)::text IS NULL
    OR COALESCE(r.name_normalized, r.name) ILIKE '%' || sqlc.narg(keyword)::text || '%'
    OR COALESCE(r.description_normalized, r.description) ILIKE '%' || sqlc.narg(keyword)::text || '%')
  AND (sqlc.narg(caption_grams)::text[] IS NULL
    OR (cardinality(sqlc.narg(caption_grams)::text[]) = 0 AND (
      EXISTS (SELECT 1 FROM recording_auto_captions c WHERE c.recording_id = r.id)
      OR EXISTS (SELECT 1 FROM recording_arib_captions a WHERE a.recording_id = r.id)
    ))
    OR (cardinality(sqlc.narg(caption_grams)::text[]) > 0 AND r.id IN (
      SELECT c.recording_id FROM recording_auto_captions c WHERE c.search_grams @> sqlc.narg(caption_grams)::text[]
      UNION ALL
      SELECT c.recording_id FROM recording_auto_captions c WHERE c.search_grams_generated_at IS DISTINCT FROM c.generated_at
      UNION ALL
      SELECT a.recording_id FROM recording_arib_captions a WHERE a.search_grams @> sqlc.narg(caption_grams)::text[]
    )))
  AND (sqlc.narg(rule_id)::uuid IS NULL OR r.rule_id = sqlc.narg(rule_id)::uuid)
  AND (cardinality(@genres::int[]) = 0 OR EXISTS (
    SELECT 1 FROM jsonb_array_elements(r.genres) g WHERE (g ->> 'lv1')::int = ANY(@genres::int[])
  ))
  AND (sqlc.narg(since)::timestamptz IS NULL OR r.start_at >= sqlc.narg(since)::timestamptz)
  AND (sqlc.narg(until)::timestamptz IS NULL OR r.start_at < sqlc.narg(until)::timestamptz)
  AND (sqlc.narg(before_at)::timestamptz IS NULL
    OR (r.recorded_from, r.id) < (sqlc.narg(before_at)::timestamptz, sqlc.narg(before_id)::uuid))
ORDER BY r.recorded_from DESC, r.id DESC
LIMIT @max_count;

-- name: SearchRecordingsOldest :many
-- SearchRecordings の古い順。after_at と after_id より後 (新しい) の録画だけを返し、ページを送る。
SELECT r.* FROM recordings r
WHERE (cardinality(@states::text[]) = 0 OR r.state = ANY(@states::text[]))
  AND (cardinality(@service_ids::bigint[]) = 0 OR r.service_id = ANY(@service_ids::bigint[]))
  AND (cardinality(@tag_ids::uuid[]) = 0 OR EXISTS (
    SELECT 1 FROM recording_tags rt WHERE rt.recording_id = r.id AND rt.tag_id = ANY(@tag_ids::uuid[])
  ))
  AND (sqlc.narg(keyword)::text IS NULL
    OR COALESCE(r.name_normalized, r.name) ILIKE '%' || sqlc.narg(keyword)::text || '%'
    OR COALESCE(r.description_normalized, r.description) ILIKE '%' || sqlc.narg(keyword)::text || '%')
  AND (sqlc.narg(caption_grams)::text[] IS NULL
    OR (cardinality(sqlc.narg(caption_grams)::text[]) = 0 AND (
      EXISTS (SELECT 1 FROM recording_auto_captions c WHERE c.recording_id = r.id)
      OR EXISTS (SELECT 1 FROM recording_arib_captions a WHERE a.recording_id = r.id)
    ))
    OR (cardinality(sqlc.narg(caption_grams)::text[]) > 0 AND r.id IN (
      SELECT c.recording_id FROM recording_auto_captions c WHERE c.search_grams @> sqlc.narg(caption_grams)::text[]
      UNION ALL
      SELECT c.recording_id FROM recording_auto_captions c WHERE c.search_grams_generated_at IS DISTINCT FROM c.generated_at
      UNION ALL
      SELECT a.recording_id FROM recording_arib_captions a WHERE a.search_grams @> sqlc.narg(caption_grams)::text[]
    )))
  AND (sqlc.narg(rule_id)::uuid IS NULL OR r.rule_id = sqlc.narg(rule_id)::uuid)
  AND (cardinality(@genres::int[]) = 0 OR EXISTS (
    SELECT 1 FROM jsonb_array_elements(r.genres) g WHERE (g ->> 'lv1')::int = ANY(@genres::int[])
  ))
  AND (sqlc.narg(since)::timestamptz IS NULL OR r.start_at >= sqlc.narg(since)::timestamptz)
  AND (sqlc.narg(until)::timestamptz IS NULL OR r.start_at < sqlc.narg(until)::timestamptz)
  AND (sqlc.narg(after_at)::timestamptz IS NULL
    OR (r.recorded_from, r.id) > (sqlc.narg(after_at)::timestamptz, sqlc.narg(after_id)::uuid))
ORDER BY r.recorded_from ASC, r.id ASC
LIMIT @max_count;

-- name: ListRecordingsByIDs :many
SELECT * FROM recordings WHERE id = ANY(@ids::uuid[]);

-- name: ListRecordingFilesByRecordings :many
SELECT * FROM recording_files WHERE recording_id = ANY(@recording_ids::uuid[]) ORDER BY recording_id, started_at, kind, id;
