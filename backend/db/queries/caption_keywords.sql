-- name: InsertCaptionKeyword :one
INSERT INTO caption_keywords (id, user_id, text, regexp, case_sensitive, service_ids, created_at, updated_at)
VALUES (@id, @user_id, @text, @regexp, @case_sensitive, @service_ids::bigint[], @now, @now)
RETURNING *;

-- name: LockCaptionKeywords :exec
-- 字幕キーワードの数を数えてから作るまでの間に、同じユーザーがほかの端末で作らないよう、トランザクションの間だけロックを取る。
SELECT pg_advisory_xact_lock(hashtext('kotatsu.caption_keywords'), hashtext((@user_id::uuid)::text));

-- name: CountCaptionKeywords :one
SELECT count(*) FROM caption_keywords WHERE user_id = @user_id;

-- name: GetCaptionKeywordForUpdate :one
-- ほかのユーザーの字幕キーワードは返さない。
SELECT * FROM caption_keywords WHERE id = @id AND user_id = @user_id FOR UPDATE;

-- name: GetCaptionKeyword :one
-- ほかのユーザーの字幕キーワードは返さない。
SELECT * FROM caption_keywords WHERE id = @id AND user_id = @user_id;

-- name: ListCaptionKeywords :many
SELECT * FROM caption_keywords WHERE user_id = @user_id ORDER BY created_at, id;

-- name: ListAllCaptionKeywords :many
-- 照合に使う、すべてのユーザーの字幕キーワード。照合して場面を書き終えるまで、変えたり消したりさせない。語を変えた後に、前の語の場面を書かないようにするためである。
SELECT * FROM caption_keywords ORDER BY id FOR SHARE;

-- name: UpdateCaptionKeyword :one
UPDATE caption_keywords SET text = @text, regexp = @regexp, case_sensitive = @case_sensitive, service_ids = @service_ids::bigint[], updated_at = @now
WHERE id = @id AND user_id = @user_id
RETURNING *;

-- name: DeleteCaptionKeyword :execrows
DELETE FROM caption_keywords WHERE id = @id AND user_id = @user_id;

-- name: DeleteCaptionKeywordScenes :exec
DELETE FROM caption_scenes WHERE keyword_id = @keyword_id;

-- name: TakeUnmatchedRecordingARIBCaptions :one
-- 字幕キーワードと照合していない、録画の ARIB 字幕を 1 つ取り、ロックする。照合している間に字幕を書き直したり、録画を消したりさせない。
-- 録画も一緒にロックする。録画を消すときは録画、字幕の順にロックするので、場面を書くときに初めて録画をロックすると、互いに待ち合うことがある。
SELECT a.recording_id, a.extracted_at AS written_at, a.cues, r.service_id, r.recorded_from
FROM recording_arib_captions a
JOIN recordings r ON r.id = a.recording_id
WHERE a.scenes_matched_at IS DISTINCT FROM a.extracted_at
LIMIT 1
FOR UPDATE OF a SKIP LOCKED
FOR KEY SHARE OF r SKIP LOCKED;

-- name: TakeUnmatchedRecordingAutoCaptions :one
-- 字幕キーワードと照合していない、録画の自動生成の字幕を 1 つ取り、ロックする。
SELECT c.recording_id, c.generated_at AS written_at, c.cues, r.service_id, r.recorded_from
FROM recording_auto_captions c
JOIN recordings r ON r.id = c.recording_id
WHERE c.scenes_matched_at IS DISTINCT FROM c.generated_at
LIMIT 1
FOR UPDATE OF c SKIP LOCKED
FOR KEY SHARE OF r SKIP LOCKED;

-- name: TakeUnmatchedTimeshiftARIBCaptions :one
-- 字幕キーワードと照合していない、タイムシフトのチャンクの ARIB 字幕を 1 つ取り、ロックする。
SELECT a.chunk_id, a.extracted_at AS written_at, a.cues, c.service_id, c.started_at
FROM timeshift_arib_captions a
JOIN timeshift_chunks c ON c.id = a.chunk_id
WHERE a.scenes_matched_at IS DISTINCT FROM a.extracted_at
LIMIT 1
FOR UPDATE OF a SKIP LOCKED
FOR KEY SHARE OF c SKIP LOCKED;

-- name: MarkRecordingARIBCaptionsMatched :exec
UPDATE recording_arib_captions SET scenes_matched_at = extracted_at WHERE recording_id = @recording_id;

-- name: MarkRecordingAutoCaptionsMatched :exec
UPDATE recording_auto_captions SET scenes_matched_at = generated_at WHERE recording_id = @recording_id;

-- name: MarkTimeshiftARIBCaptionsMatched :exec
UPDATE timeshift_arib_captions SET scenes_matched_at = extracted_at WHERE chunk_id = @chunk_id;

-- name: DeleteRecordingCaptionScenes :exec
-- 録画の字幕を照合し直す前に、同じ種類の字幕の前の場面を消す。
DELETE FROM caption_scenes WHERE recording_id = @recording_id AND source = @source;

-- name: InsertCaptionScenes :execrows
-- 場面をまとめて書く。
INSERT INTO caption_scenes (id, keyword_id, recording_id, chunk_id, source, service_id, from_at, to_at, text, text_before, text_after, created_at)
SELECT m.id, m.keyword_id, sqlc.narg(recording_id)::uuid, sqlc.narg(chunk_id)::uuid, @source, @service_id, m.from_at, m.to_at, m.text, m.text_before, m.text_after, @now
FROM (
  SELECT unnest(@ids::uuid[]) AS id, unnest(@keyword_ids::uuid[]) AS keyword_id,
    unnest(@from_ats::timestamptz[]) AS from_at, unnest(@to_ats::timestamptz[]) AS to_at,
    unnest(@texts::text[]) AS text, unnest(@texts_before::text[]) AS text_before, unnest(@texts_after::text[]) AS text_after
) AS m;

-- name: ListCaptionScenes :many
-- ユーザーの字幕キーワードに一致した場面を、放送の新しい順に返す。before_at と before_id を渡すと、その場面より後ろから返す。
-- with_timeshift が false なら、録画の場面だけを返す。タイムシフトから外したサービスの場面は、再生できないので返さない。タイムシフトの場面のうち、同じ字幕キーワードの場面のある録画の範囲に
-- 入るものも返さない。同じ放送の場面を 2 つ並べないためである。chunk_ended_at と retention_seconds は、タイムシフトの場面が
-- 消える日時を求めるのに使い、録画の場面では NULL。
SELECT s.id, s.keyword_id, s.recording_id, s.source, s.service_id, s.from_at, s.to_at, s.text, s.text_before, s.text_after,
  c.ended_at AS chunk_ended_at, t.retention_seconds
FROM caption_scenes s
JOIN caption_keywords k ON k.id = s.keyword_id
LEFT JOIN timeshift_chunks c ON c.id = s.chunk_id
LEFT JOIN timeshift_channels t ON t.service_id = c.service_id
WHERE k.user_id = @user_id
  AND (sqlc.narg(keyword_id)::uuid IS NULL OR s.keyword_id = sqlc.narg(keyword_id)::uuid)
  AND (s.recording_id IS NOT NULL OR (@with_timeshift::boolean AND t.service_id IS NOT NULL))
  AND (sqlc.narg(before_at)::timestamptz IS NULL OR (s.from_at, s.id) < (sqlc.narg(before_at)::timestamptz, sqlc.narg(before_id)::uuid))
  AND (s.recording_id IS NOT NULL OR NOT EXISTS (
    SELECT 1 FROM caption_scenes o
    JOIN recordings r ON r.id = o.recording_id
    WHERE o.keyword_id = s.keyword_id AND o.service_id = s.service_id
      AND s.from_at >= r.recorded_from AND s.from_at < r.recorded_until
  ))
ORDER BY s.from_at DESC, s.id DESC
LIMIT @max_count;
