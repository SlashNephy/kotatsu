-- name: GetProgramForReservation :one
SELECT service_id, event_id, start_at, end_at, end_undecided, name, description, extended, genres
FROM programs
WHERE service_id = @service_id AND event_id = @event_id;

-- name: InsertProgramReservation :one
-- 同じ番組の予約がすでにあれば何もしない。そのときは行を返さない。
INSERT INTO reservations (
  id, kind, service_id, event_id, start_at, end_at, name, reserved_name, description, extended, genres,
  enabled, follow_event_relay, settings, created_at, created_by, updated_at, updated_by
)
VALUES (
  @id, 'program', @service_id, @event_id, @start_at, @end_at, @name, @name, @description, @extended, @genres,
  true, @follow_event_relay, @settings, @now, @created_by, @now, @created_by
)
ON CONFLICT (service_id, event_id) WHERE event_id IS NOT NULL DO NOTHING
RETURNING id;

-- name: InsertTimeReservation :exec
INSERT INTO reservations (
  id, kind, service_id, event_id, start_at, end_at, name, description, extended, genres,
  enabled, follow_event_relay, settings, created_at, created_by, updated_at, updated_by
)
VALUES (
  @id, 'time', @service_id, NULL, @start_at, @end_at, @name, '', '{}', '[]',
  true, false, @settings, @now, @created_by, @now, @created_by
);

-- name: GetReservation :one
SELECT * FROM reservations WHERE id = @id;

-- name: GetReservationForUpdate :one
-- 読んでから書き換えるまでの間に、追従やほかのユーザーが書き換えないよう、行をロックする。
SELECT * FROM reservations WHERE id = @id FOR UPDATE;

-- name: GetReservationByProgram :one
SELECT * FROM reservations WHERE service_id = @service_id AND event_id = @event_id;

-- name: UpdateReservation :execrows
-- 有効に戻すときは、Kotatsu が無効にした理由を消す。同じエピソードと分かって無効にした予約を戻したら、録り始めに確認し直さない (#1500)。
UPDATE reservations SET
  start_at = @start_at,
  end_at = @end_at,
  name = @name,
  enabled = @enabled,
  episode_recheck_waived = episode_recheck_waived OR (@enabled::boolean AND disabled_reason IS NOT NULL),
  disabled_reason = CASE WHEN @enabled::boolean THEN NULL ELSE disabled_reason END,
  disabled_service_id = CASE WHEN @enabled::boolean THEN NULL ELSE disabled_service_id END,
  follow_event_relay = @follow_event_relay,
  settings = @settings,
  updated_at = @now,
  updated_by = @updated_by
WHERE id = @id;

-- name: DeleteReservation :execrows
DELETE FROM reservations WHERE id = @id;

-- name: RevertToDisabledRuleReservation :execrows
-- ルールにも一致する手動の番組予約を、無効にしたルール予約に戻す (設計書 4.3)。ルール予約は設定の上書きを持たない。
-- リレー予約と、ルールに一致していない予約は変えない。
UPDATE reservations SET kind = 'rule', enabled = false, settings = '{}', updated_at = @now, updated_by = @updated_by
WHERE id = @id AND kind = 'program' AND relayed_from IS NULL
  AND EXISTS (SELECT 1 FROM reservation_rules rr WHERE rr.reservation_id = reservations.id);

-- name: InsertRuleReservation :one
-- ルール予約を、番組情報をコピーして作る。同じ番組の予約がすでにあれば何もせず、行を返さない。
INSERT INTO reservations (
  id, kind, service_id, event_id, start_at, end_at, name, reserved_name, description, extended, genres,
  enabled, follow_event_relay, settings, created_at, created_by, updated_at, updated_by
)
SELECT @id, 'rule', p.service_id, p.event_id, p.start_at, p.end_at, p.name, p.name, p.description, p.extended, p.genres,
  true, @follow_event_relay, '{}', @now, NULL, @now, NULL
FROM programs p
WHERE p.service_id = @service_id AND p.event_id = @event_id
ON CONFLICT (service_id, event_id) WHERE event_id IS NOT NULL DO NOTHING
RETURNING id;

-- name: PromoteReservation :execrows
-- ルール予約を、有効な手動の番組予約にし、手動の設定を書き込む (設計書 4.1)。有効な手動の予約は変えない。
-- enable_existing なら、無効にした手動予約とリレー予約も、同じく有効に戻す。
-- Kotatsu が無効にした理由も消す (#1500)。一致したルールとの関連は残す。
UPDATE reservations
SET kind = 'program', enabled = true, disabled_reason = NULL, disabled_service_id = NULL,
  follow_event_relay = @follow_event_relay, settings = @settings, updated_at = @now, updated_by = @updated_by
WHERE service_id = @service_id AND event_id = @event_id AND (kind = 'rule' OR (@enable_existing::boolean AND NOT enabled));

-- name: SetReservationEnabled :execrows
-- 有効に戻すときは、UpdateReservation と同じく、Kotatsu が無効にした理由を消す (#1500)。
UPDATE reservations SET
  enabled = @enabled,
  episode_recheck_waived = episode_recheck_waived OR (@enabled::boolean AND disabled_reason IS NOT NULL),
  disabled_reason = CASE WHEN @enabled::boolean THEN NULL ELSE disabled_reason END,
  disabled_service_id = CASE WHEN @enabled::boolean THEN NULL ELSE disabled_service_id END,
  updated_at = @now, updated_by = @updated_by
WHERE id = @id;

-- name: ListReservations :many
-- 時間帯 [from, to) に重なる予約を、開始時刻の順に返す。(after_start_at, after_id) より後ろから limit 件読む。
-- rule_id を指定すると、そのルールに一致した予約だけを返す。kinds を指定すると、その種類の予約だけを返す (#2558)。
SELECT * FROM reservations
WHERE end_at > @from_at AND start_at < @to_at
  AND (cardinality(@states::text[]) = 0 OR assignment_state = ANY(@states::text[]))
  AND (cardinality(@kinds::text[]) = 0 OR kind = ANY(@kinds::text[]))
  AND (sqlc.narg(enabled)::boolean IS NULL OR enabled = sqlc.narg(enabled)::boolean)
  AND (
    sqlc.narg(rule_id)::uuid IS NULL
    OR EXISTS (SELECT 1 FROM reservation_rules rr WHERE rr.reservation_id = reservations.id AND rr.rule_id = sqlc.narg(rule_id)::uuid)
  )
  AND (start_at, id) > (@after_start_at::timestamptz, @after_id::uuid)
ORDER BY start_at, id
LIMIT @row_limit;

-- name: ListReservationsByPrograms :many
-- 番組 (サービス, eventId) の予約。番組の予約は 1 件だけなので、番組ごとに高々 1 行になる。
SELECT * FROM reservations
WHERE (service_id, event_id) IN (SELECT unnest(@service_ids::bigint[]), unnest(@event_ids::bigint[]));

-- name: ListReservationsByIDs :many
SELECT * FROM reservations WHERE id = ANY(@ids::uuid[]);

-- name: CountUpcomingReservationsByRules :many
-- ルールごとに、一致した予約のうち、終わっていないものの件数を数える。無効な予約も数える。予約のないルールは返さない。
SELECT rr.rule_id, count(*) AS reservations
FROM reservation_rules rr
JOIN reservations r ON r.id = rr.reservation_id
WHERE rr.rule_id = ANY(@rule_ids::uuid[]) AND r.end_at > @now::timestamptz
GROUP BY rr.rule_id;

-- name: ListReservationRules :many
-- 予約に一致したルール。ルールを作った順に返す。
SELECT rr.reservation_id, rr.rule_id
FROM reservation_rules rr
JOIN rules ru ON ru.id = rr.rule_id
WHERE rr.reservation_id = ANY(@reservation_ids::uuid[])
ORDER BY rr.reservation_id, ru.created_at, ru.id;

-- name: GetProgramForFileName :one
-- ファイル名のテンプレートのプレビューに当てはめる、番組とサービスの情報。
SELECT p.start_at, p.end_at, p.name, p.event_id, s.name AS service_name, s.channel_type, s.channel
FROM programs p JOIN services s ON s.id = p.service_id
WHERE p.service_id = @service_id AND p.event_id = @event_id;

-- name: IsReservationRecording :one
-- 予約の録画が録画中かどうか。まとめて消すか無効にするとき、録画中の予約を飛ばすのに使う (#471)。
SELECT EXISTS (SELECT 1 FROM recordings WHERE reservation_id = @reservation_id AND state = 'recording')::boolean AS recording;
