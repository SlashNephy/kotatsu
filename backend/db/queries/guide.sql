-- name: ListChannelTypes :many
-- include_disabled でなければ、管理者が無効にした種別を外す。
SELECT type, display_name, sort_order, enabled FROM channel_types
WHERE @include_disabled::boolean OR enabled
ORDER BY sort_order, type;

-- name: ListChannelTypesByTypes :many
SELECT type, display_name, sort_order, enabled FROM channel_types WHERE type = ANY(@types::text[]);

-- name: ListChannelTypesWithServices :many
-- types のうち、上流から消えていないサービスを持つ種別 (#1973)。持たない種別は、選択肢に出さない。
SELECT DISTINCT channel_type FROM services
WHERE channel_type = ANY(@types::text[]) AND (gone_at IS NULL OR gone_at >= @gone_before::timestamptz);

-- name: ListGuideServices :many
-- 番組表の並び順のサービス。チャンネル種別の並び順、管理者の上書き、リモコンのキー、サービス ID の順に並べる。
-- media_service_types を渡すと、その種別 (映像か音声を流すサービス) だけを返す。空なら、種別で絞らない。
-- gone は、上流から消えたサービス (gone_at が gone_before より前) かどうか (#1973)。include_gone でなければ、消えたサービスを外す。
-- 管理者が無効にしたチャンネル種別のサービスは、非表示のサービスと同じく扱い、include_hidden でなければ外す。
SELECT s.id, s.network_id, s.sid, s.name, s.service_type, s.channel_type, s.channel, s.remote_control_key_id, s.logo_id, s.hidden, s.sort_order,
  (s.gone_at IS NOT NULL AND s.gone_at < @gone_before::timestamptz)::boolean AS gone
FROM services s
JOIN channel_types ct ON ct.type = s.channel_type
WHERE (@include_hidden::boolean OR (NOT s.hidden AND ct.enabled))
  AND (@include_gone::boolean OR s.gone_at IS NULL OR s.gone_at >= @gone_before::timestamptz)
  AND (cardinality(@media_service_types::bigint[]) = 0 OR s.service_type = ANY(@media_service_types::bigint[]))
  AND (cardinality(@ids::bigint[]) = 0 OR s.id = ANY(@ids::bigint[]))
ORDER BY ct.sort_order, ct.type, s.sort_order NULLS LAST, s.remote_control_key_id NULLS LAST, s.id;

-- name: ListProgramsInRange :many
-- 時間帯 [from, to) に重なる番組。
-- 終了時刻が未定の番組は、終わりを始まりとほぼ同じ時刻で保存するので、次の番組が始まるまでを放送中とする。
-- 次の番組が分からないサービスで、先の時間帯まで伸ばさないよう、from が undecided_until より後なら伸ばさない。
SELECT p.service_id, p.event_id, p.start_at, p.end_at, p.end_undecided, p.is_free, p.name, p.description, p.extended, p.genres, p.audios,
  p.related_items
FROM programs p
WHERE p.service_id = ANY(@service_ids::bigint[]) AND p.start_at < @to_at AND (
  p.end_at > @from_at
  OR (
    p.end_undecided AND @from_at <= @undecided_until
    AND NOT EXISTS (
      SELECT 1 FROM programs n WHERE n.service_id = p.service_id AND n.start_at > p.start_at AND n.start_at <= @from_at
    )
  )
)
ORDER BY p.service_id, p.start_at, p.event_id;

-- name: ListCurrentAndUpcomingPrograms :many
-- now に放送中の番組と、now から to までに始まる番組 (IPTV の XMLTV、#2322)。ListProgramsInRange と同じカラムを返す。
-- 終了時刻が未定の番組は、終わりを始まりとほぼ同じ時刻で保存するので、始まっていれば、アーカイブへ移すまで放送中とする。
SELECT service_id, event_id, start_at, end_at, end_undecided, is_free, name, description, extended, genres, audios,
  related_items
FROM programs
WHERE service_id = ANY(@service_ids::bigint[]) AND start_at < @to_at AND (end_undecided OR end_at > @now)
ORDER BY service_id, start_at, event_id;

-- name: ListArchivedProgramsInRange :many
-- 時間帯 [from, to) に重なる、放送が終わった番組 (過去の番組表、#1121)。ListProgramsInRange と同じカラムを返す。
SELECT service_id, event_id, start_at, end_at, end_undecided, is_free, name, description, extended, genres, audios,
  related_items
FROM program_archives
WHERE service_id = ANY(@service_ids::bigint[]) AND end_at > @from_at AND start_at < @to_at
ORDER BY service_id, start_at, event_id;

-- name: HasProgramsInRange :one
-- サービスに、時間帯 [from, to) に重なる番組が、番組表 (programs) か過去の番組 (program_archives) にあるかどうか。
-- ライブラリのファイルの再生で、放送当時の番組表のタブを出すかを決める (#2933)。
SELECT (
  EXISTS (SELECT 1 FROM programs p WHERE p.service_id = @service_id::bigint AND p.end_at > @from_at::timestamptz AND p.start_at < @to_at::timestamptz)
  OR EXISTS (
    SELECT 1 FROM program_archives a
    WHERE a.service_id = @service_id::bigint AND a.end_at > @from_at::timestamptz AND a.start_at < @to_at::timestamptz
  )
)::boolean AS found;

-- name: GetOldestArchivedProgramStartAt :one
-- 最も古い、放送が終わった番組の開始時刻。過去の番組表で、どこまで遡れるかを示す (#1121)。なければ行を返さない。
SELECT start_at FROM program_archives ORDER BY start_at LIMIT 1;

-- name: ListProgramRecordings :many
-- 番組 (サービス, eventId, 放送時間) ごとに、番組の放送時間に重なる録画を返す (#1121)。eventId は使い回されるので、時間でも絞る。
-- 番組表の番組ごとに引かず、まとめて引く (#2368)。番組はサービス、eventId、開始時刻で見分ける。
WITH k AS (
  SELECT unnest(@service_ids::bigint[]) AS service_id, unnest(@event_ids::bigint[]) AS event_id,
    unnest(@start_ats::timestamptz[]) AS start_at, unnest(@end_ats::timestamptz[]) AS end_at
)
SELECT k.service_id::bigint AS program_service_id, k.event_id::bigint AS program_event_id,
  k.start_at::timestamptz AS program_start_at, sqlc.embed(r)
FROM k
JOIN recordings r ON r.service_id = k.service_id AND r.event_id = k.event_id AND r.start_at < k.end_at AND r.end_at > k.start_at
ORDER BY r.start_at, r.id;

-- name: ListRecordedPrograms :many
-- 番組 (サービス, eventId, 放送時間) のうち、録画のあるものを返す (#1278)。中止した録画と失敗した録画は数えない。
-- eventId は使い回されるので、ListProgramRecordings と同じく、放送時間に重なる録画だけを数える。
WITH k AS (
  SELECT unnest(@service_ids::bigint[]) AS service_id, unnest(@event_ids::bigint[]) AS event_id,
    unnest(@start_ats::timestamptz[]) AS start_at, unnest(@end_ats::timestamptz[]) AS end_at
)
SELECT k.service_id::bigint AS service_id, k.event_id::bigint AS event_id, k.start_at::timestamptz AS start_at
FROM k
WHERE EXISTS (
  SELECT 1 FROM recordings r
  WHERE r.service_id = k.service_id AND r.event_id = k.event_id AND r.start_at < k.end_at AND r.end_at > k.start_at
    AND r.state NOT IN ('stopped', 'failed')
);

-- name: GetGuideProgram :one
SELECT service_id, event_id, start_at, end_at, end_undecided, is_free, name, description, extended, genres, audios,
  related_items
FROM programs
WHERE service_id = @service_id AND event_id = @event_id;

-- name: ListGuideProgramsByKeys :many
-- 番組 (サービス, eventId) をまとめて取得する。GetGuideProgram と同じカラムを返す。ない番組は返さない。
SELECT service_id, event_id, start_at, end_at, end_undecided, is_free, name, description, extended, genres, audios,
  related_items
FROM programs
WHERE (service_id, event_id) IN (SELECT unnest(@service_ids::bigint[]), unnest(@event_ids::bigint[]));

-- name: GetArchivedProgram :one
SELECT service_id, event_id, start_at, end_at, end_undecided, is_free, name, description, extended, genres, audios,
  related_items
FROM program_archives
WHERE service_id = @service_id AND event_id = @event_id AND start_at = @start_at;

-- name: GetPresentVideoResolution :one
-- サービスで now に放送中の番組の、映像の解像度を返す (#806)。番組がなければ行を返さない。
SELECT video_resolution FROM programs
WHERE service_id = @service_id AND start_at <= @now AND (end_undecided OR end_at > @now)
ORDER BY start_at DESC
LIMIT 1;
