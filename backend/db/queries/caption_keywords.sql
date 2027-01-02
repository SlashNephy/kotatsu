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

-- name: GetCaptionSceneBroadcast :one
-- 時刻 at にサービスで放送していた番組の、始まりと終わりと名前を返す (設計書 6.6)。見つからなければ found を false にする。番組表、タイムシフトの番組の履歴、録画の番組の順に探す。
-- 終わりが決まっていない番組は open_ended を true にする。タイムシフトの番組の履歴は、録り直すと行が分かれるので、同じ番組の行をまとめる。
SELECT (b.from_at IS NOT NULL)::boolean AS found, COALESCE(b.from_at, @at)::timestamptz AS from_at,
  (b.until_at IS NULL)::boolean AS open_ended, COALESCE(b.until_at, @at)::timestamptz AS until_at, COALESCE(b.name, '')::text AS name, s.name AS service_name
FROM services s
LEFT JOIN LATERAL (
  (SELECT 1 AS priority, p.start_at AS from_at, CASE WHEN p.end_undecided THEN NULL ELSE p.end_at END AS until_at, p.name
    FROM programs p
    WHERE p.service_id = s.id AND p.start_at <= @at AND (p.end_undecided OR p.end_at > @at)
    ORDER BY p.start_at DESC LIMIT 1)
  UNION ALL
  (SELECT 2, min(t.started_at), CASE WHEN bool_or(t.ended_at IS NULL) THEN NULL ELSE max(t.ended_at) END, max(t.name)
    FROM timeshift_programs t
    WHERE t.service_id = s.id AND t.started_at BETWEEN @at::timestamptz - interval '12 hours' AND @at::timestamptz + interval '12 hours'
      AND t.event_id = (
        SELECT c.event_id FROM timeshift_programs c
        WHERE c.service_id = s.id AND c.started_at <= @at AND (c.ended_at IS NULL OR c.ended_at > @at)
        ORDER BY c.started_at DESC LIMIT 1
      )
    HAVING count(*) > 0)
  UNION ALL
  (SELECT 3, least(r.start_at, r.recorded_from), greatest(r.end_at, r.recorded_until), r.name
    FROM recordings r WHERE r.id = sqlc.narg(recording_id)::uuid)
  ORDER BY priority LIMIT 1
) b ON true
WHERE s.id = @service_id;

-- name: HasCaptionKeywordNotification :one
-- 字幕キーワードの通知のうち、from_at から until_at までに放送した場面のものが、既にあるかどうか。until_at が NULL なら、終わりを問わない。
SELECT EXISTS (
  SELECT 1 FROM notification_events
  WHERE kind = 'caption_keyword_found' AND occurred_at >= @from_at
    AND payload->>'keywordId' = @keyword_id::text AND (payload->>'serviceId')::bigint = @service_id::bigint
    AND (payload->>'broadcastAt')::timestamptz >= @from_at
    AND (sqlc.narg(until_at)::timestamptz IS NULL OR (payload->>'broadcastAt')::timestamptz < sqlc.narg(until_at)::timestamptz)
);

-- name: DeleteCaptionKeywordNotifications :exec
-- 字幕キーワードの通知を、ユーザーごとの通知も一緒に消す。語と字幕の文が残らないようにするためである。
DELETE FROM notification_events WHERE kind = 'caption_keyword_found' AND payload->>'keywordId' = @keyword_id::text;

-- name: DeleteUserCaptionKeywordNotifications :exec
-- ユーザーに届けた字幕キーワードの通知を、すべて消す。
DELETE FROM notification_events WHERE kind = 'caption_keyword_found' AND @user_id::uuid = ANY(audience);

-- name: GetRecordingAt :one
-- サービスの時刻 at の放送を、再生できるファイルに残している録画の ID を返す。複数あれば、最後に始めたもの。
SELECT r.id FROM recordings r
WHERE r.service_id = @service_id AND r.recorded_from <= @at AND (r.recorded_until IS NULL OR r.recorded_until > @at)
  AND EXISTS (SELECT 1 FROM recording_files f WHERE f.recording_id = r.id AND f.started_at <= @at AND (f.ended_at IS NULL OR f.ended_at > @at))
ORDER BY r.recorded_from DESC, r.id DESC
LIMIT 1;
