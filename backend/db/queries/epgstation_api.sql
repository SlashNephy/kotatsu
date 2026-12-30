-- EPGStation 互換の API (#431、設計書 9.8) で返す録画。セグメントがなく、再生できない録画は返さない。

-- name: ListAPIRecordings :many
-- 録画を、録画を始めた日時の新しい順に、offset から max_count 件返す。max_count が 0 なら、残りをすべて返す。
-- keywords は LIKE のパターンで、番組名か概要のどちらか一方にすべてが当たる録画に絞る。空なら絞らない。
-- source_rule_id は、EPGStation からインポートしたルールの、インポート元の ID。0 なら、ルールによらない録画に絞る。
-- 2 つ以上の EPGStation から同じ ID のルールをインポートしていれば、先にインポートしたルールにする (#3300)。
-- 並び順をパラメーターで切り替えると、インデックスの順に読めなくなるので、古い順は ListAPIRecordingsOldest に分ける。
SELECT r.api_id, r.id, r.service_id, r.name, r.description, r.start_at, r.end_at, r.genres, r.state, r.protected,
  r.extended,
  (SELECT coalesce(sum(f.size), 0) FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment')::bigint AS size,
  -- 代表画像を置くセグメント (書いたものがある最初のセグメント。thumbnail.ImageSegment と同じ)。なければ全て 0 の ID。
  coalesce((SELECT f.id FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment' AND f.size > 0
    ORDER BY f.started_at, f.id LIMIT 1), '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS image_segment_id
FROM recordings r
WHERE EXISTS (SELECT 1 FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment')
  AND (COALESCE(r.name_normalized, r.name) ILIKE ALL(@keywords::text[])
    OR COALESCE(r.description_normalized, r.description) ILIKE ALL(@keywords::text[]))
  AND (sqlc.narg(source_rule_id)::bigint IS NULL
    OR (sqlc.narg(source_rule_id)::bigint = 0 AND r.rule_id IS NULL)
    OR r.rule_id = (SELECT i.target_id FROM import_sources i
      WHERE i.source = 'epgstation' AND i.kind = 'rule' AND i.source_id = sqlc.narg(source_rule_id)::bigint
      ORDER BY i.created_at, i.instance LIMIT 1))
  AND (sqlc.narg(service_id)::bigint IS NULL OR r.service_id = sqlc.narg(service_id)::bigint)
  AND (sqlc.narg(genre)::bigint IS NULL OR EXISTS (
    SELECT 1 FROM jsonb_array_elements(r.genres) g WHERE (g ->> 'lv1')::bigint = sqlc.narg(genre)::bigint
  ))
ORDER BY r.recorded_from DESC, r.id DESC
LIMIT NULLIF(@max_count::int, 0) OFFSET @skip;

-- name: ListAPIRecordingsOldest :many
-- ListAPIRecordings の古い順。
SELECT r.api_id, r.id, r.service_id, r.name, r.description, r.start_at, r.end_at, r.genres, r.state, r.protected,
  r.extended,
  (SELECT coalesce(sum(f.size), 0) FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment')::bigint AS size,
  -- 代表画像を置くセグメント (書いたものがある最初のセグメント。thumbnail.ImageSegment と同じ)。なければ全て 0 の ID。
  coalesce((SELECT f.id FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment' AND f.size > 0
    ORDER BY f.started_at, f.id LIMIT 1), '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS image_segment_id
FROM recordings r
WHERE EXISTS (SELECT 1 FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment')
  AND (COALESCE(r.name_normalized, r.name) ILIKE ALL(@keywords::text[])
    OR COALESCE(r.description_normalized, r.description) ILIKE ALL(@keywords::text[]))
  AND (sqlc.narg(source_rule_id)::bigint IS NULL
    OR (sqlc.narg(source_rule_id)::bigint = 0 AND r.rule_id IS NULL)
    OR r.rule_id = (SELECT i.target_id FROM import_sources i
      WHERE i.source = 'epgstation' AND i.kind = 'rule' AND i.source_id = sqlc.narg(source_rule_id)::bigint
      ORDER BY i.created_at, i.instance LIMIT 1))
  AND (sqlc.narg(service_id)::bigint IS NULL OR r.service_id = sqlc.narg(service_id)::bigint)
  AND (sqlc.narg(genre)::bigint IS NULL OR EXISTS (
    SELECT 1 FROM jsonb_array_elements(r.genres) g WHERE (g ->> 'lv1')::bigint = sqlc.narg(genre)::bigint
  ))
ORDER BY r.recorded_from, r.id
LIMIT NULLIF(@max_count::int, 0) OFFSET @skip;

-- name: CountAPIRecordings :one
-- ListAPIRecordings と同じ条件に当たる録画の数を返す。
SELECT count(*) FROM recordings r
WHERE EXISTS (SELECT 1 FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment')
  AND (COALESCE(r.name_normalized, r.name) ILIKE ALL(@keywords::text[])
    OR COALESCE(r.description_normalized, r.description) ILIKE ALL(@keywords::text[]))
  AND (sqlc.narg(source_rule_id)::bigint IS NULL
    OR (sqlc.narg(source_rule_id)::bigint = 0 AND r.rule_id IS NULL)
    OR r.rule_id = (SELECT i.target_id FROM import_sources i
      WHERE i.source = 'epgstation' AND i.kind = 'rule' AND i.source_id = sqlc.narg(source_rule_id)::bigint
      ORDER BY i.created_at, i.instance LIMIT 1))
  AND (sqlc.narg(service_id)::bigint IS NULL OR r.service_id = sqlc.narg(service_id)::bigint)
  AND (sqlc.narg(genre)::bigint IS NULL OR EXISTS (
    SELECT 1 FROM jsonb_array_elements(r.genres) g WHERE (g ->> 'lv1')::bigint = sqlc.narg(genre)::bigint
  ));

-- name: GetAPIRecording :one
SELECT r.api_id, r.id, r.service_id, r.name, r.description, r.start_at, r.end_at, r.genres, r.state, r.protected,
  r.extended,
  (SELECT coalesce(sum(f.size), 0) FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment')::bigint AS size,
  -- 代表画像を置くセグメント (書いたものがある最初のセグメント。thumbnail.ImageSegment と同じ)。なければ全て 0 の ID。
  coalesce((SELECT f.id FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment' AND f.size > 0
    ORDER BY f.started_at, f.id LIMIT 1), '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS image_segment_id
FROM recordings r
WHERE r.api_id = @api_id
  AND EXISTS (SELECT 1 FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment');

-- name: GetRecordingIDByAPIID :one
SELECT id FROM recordings WHERE api_id = @api_id;
