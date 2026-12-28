-- name: InsertCapture :one
-- キャプチャを記録する (設計書 7.5)。録画が見つからなければ (撮った後に消されたなど)、録画の参照と再生位置を NULL にする。
-- ライブラリのファイルで撮ったときは、ライブラリの名前、パス、ファイルの ID と、ファイルの中の再生位置を残す (#2931)。
INSERT INTO captures (
  id, user_id, recording_id, position_ms, service_name, program_name, service_name_normalized, program_name_normalized,
  caption, caption_normalized, broadcast_at, taken_at, size, created_at, library_name, library_path, library_file_id
)
SELECT @id, @user_id, r.id,
  CASE WHEN r.id IS NOT NULL OR sqlc.narg(library_file_id)::text IS NOT NULL THEN sqlc.narg(position_ms)::bigint END,
  @service_name, sqlc.narg(program_name), @service_name_normalized, @program_name_normalized,
  sqlc.narg(caption), @caption_normalized, @broadcast_at, @taken_at, @size, @now,
  sqlc.narg(library_name)::text, sqlc.narg(library_path)::text, sqlc.narg(library_file_id)::text
FROM (SELECT 1) AS one
LEFT JOIN recordings r ON r.id = sqlc.narg(recording_id)::uuid
RETURNING *;

-- name: GetCapture :one
-- user_id のユーザーのキャプチャ id を返す。ほかのユーザーのものは返さない。
SELECT * FROM captures WHERE id = @id AND user_id = @user_id;

-- name: ListCaptures :many
-- user_id のユーザーのキャプチャを、記録した新しい順に返す。
-- words は、NFKC で正規化して LIKE のために逃がした語。すべての語が、正規化した番組名、サービス名、字幕の文のどれかに
-- 含まれるものだけを返す (#2084)。字幕の正規化したカラムがまだない (NULL の) キャプチャは、字幕では探さない。
-- NULL のまま比較すると、条件の全体が NULL になり、どの語にも当たってしまうので、空として比較する。
-- before_at と before_id より前 (古い) のキャプチャだけを返し、ページを送る。2 つは、両方を渡すか、両方を NULL にする。
SELECT * FROM captures c
WHERE c.user_id = @user_id
  AND NOT EXISTS (
    SELECT 1 FROM unnest(@words::text[]) AS w (word)
    WHERE NOT (c.program_name_normalized ILIKE '%' || w.word || '%' OR c.service_name_normalized ILIKE '%' || w.word || '%'
      OR coalesce(c.caption_normalized, '') ILIKE '%' || w.word || '%')
  )
  AND (sqlc.narg(before_at)::timestamptz IS NULL
    OR (c.created_at, c.id) < (sqlc.narg(before_at)::timestamptz, sqlc.narg(before_id)::uuid))
ORDER BY c.created_at DESC, c.id DESC
LIMIT @max_count;

-- name: DeleteCapture :one
-- user_id のユーザーのキャプチャ id を消し、消した行を返す。ほかのユーザーのものは消さない。
DELETE FROM captures WHERE id = @id AND user_id = @user_id RETURNING *;

-- name: SumCapturesByUsers :many
-- ユーザー user_ids ごとの、キャプチャの枚数と合計の大きさ。キャプチャのないユーザーは返さない。
SELECT user_id, count(*) AS count, sum(size)::bigint AS bytes FROM captures
WHERE user_id = ANY(@user_ids::uuid[])
GROUP BY user_id;

-- name: ListCaptureIDsOfUser :many
-- ユーザーのキャプチャの ID。ユーザーを消すときに、画像の場所を知るのに使う (#1382)。
SELECT id FROM captures WHERE user_id = @user_id;

-- name: ListCaptureLocations :many
-- すべてのキャプチャの持ち主と ID。データディレクトリの、DB にないファイルを探すときに、画像を使っているものとみなすのに使う。
SELECT id, user_id FROM captures;

-- name: ListCapturesWithoutNormalized :many
-- 正規化した字幕の文のカラムがまだないキャプチャを、ID の順に max_count 件返す (#2084)。kotatsu migrate が埋める。
SELECT id, caption FROM captures
WHERE caption_normalized IS NULL
ORDER BY id
LIMIT @max_count;

-- name: SetCaptureNormalized :batchexec
-- キャプチャの正規化した字幕の文を書く (#2084)。
UPDATE captures SET caption_normalized = @caption_normalized WHERE id = @id;
