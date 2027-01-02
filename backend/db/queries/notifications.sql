-- name: InsertNotificationEvent :exec
INSERT INTO notification_events (id, kind, occurred_at, payload, dispatched_at, audience, by_rule)
VALUES (@id, @kind, @occurred_at, @payload, NULL, sqlc.narg(audience)::uuid[], @by_rule);

-- name: ListPendingNotificationEvents :many
-- 配信していないイベントを、古い順に取得し、ロックする。ほかの nekonote が同じイベントを配信しないよう、ロック中の行は飛ばす。
SELECT * FROM notification_events WHERE dispatched_at IS NULL
ORDER BY occurred_at, id
LIMIT @max_count
FOR UPDATE SKIP LOCKED;

-- name: UpdateNotificationEventPayload :exec
-- 配信する前に書き添えた材料 (録れなかった番組の別の放送など) を、イベントに残す。画面内の通知と Webhook は、ここから文を作る。
UPDATE notification_events SET payload = @payload WHERE id = @id;

-- name: ListFailuresWithoutAlternative :many
-- since 以降の録画の失敗の通知のうち、配信したときに別の放送が見つからなかったもの (#3275) を、新しい順に返す。
-- 別の放送を探す前のバージョンが配信した通知には、alternative の項目がないので、返さない。
SELECT * FROM notification_events
WHERE kind = 'recording_failed' AND dispatched_at IS NOT NULL AND occurred_at >= @since AND payload->'alternative' = 'null'::jsonb
ORDER BY occurred_at DESC, id;

-- name: AttachAlternativeToFailure :execrows
-- 後から見つかった別の放送を、録画の失敗の通知に書き添える。ほかのジョブが先に書き添えていれば、0 を返す。
UPDATE notification_events SET payload = payload || @alternative::jsonb WHERE id = @id AND payload->'alternative' = 'null'::jsonb;

-- name: MarkNotificationEventDispatched :exec
UPDATE notification_events SET dispatched_at = @now WHERE id = @id;

-- name: ListNotificationRecipients :many
-- イベントの種類 kind を画面内の通知で受け取る、有効なユーザーを返す。設定がなければ受け取る。
-- audience が NULL でなければ、その中のユーザーだけにする。by_rule なら、ルール予約の録画の通知を受け取らないユーザーを除く。
SELECT users.id FROM users
LEFT JOIN notification_preferences p ON p.user_id = users.id AND p.kind = @kind
WHERE users.disabled_at IS NULL AND COALESCE(p.in_app, true)
  AND (sqlc.narg(audience)::uuid[] IS NULL OR users.id = ANY(sqlc.narg(audience)::uuid[]))
  AND (NOT @by_rule::boolean OR COALESCE(p.rule_reservations, true))
ORDER BY users.id;

-- name: InsertNotifications :exec
-- イベント event_id を、ユーザー user_ids に配信する。ids と user_ids は同じ順に並べる。
INSERT INTO notifications (id, user_id, event_id, created_at, read_at)
SELECT unnest(@ids::uuid[]), unnest(@user_ids::uuid[]), @event_id, @now, NULL
ON CONFLICT (user_id, event_id) DO NOTHING;

-- name: ListNotifications :many
-- ユーザーの通知を、新しい順に返す。before_at と before_id より前 (古い) の通知だけを返し、ページを送る。
-- before_at と before_id は、両方を渡すか、両方を NULL にする。kinds を渡せば、その種類の通知だけを返す。
SELECT sqlc.embed(notifications), sqlc.embed(notification_events)
FROM notifications
JOIN notification_events ON notification_events.id = notifications.event_id
WHERE notifications.user_id = @user_id
  AND (NOT @unread_only::boolean OR notifications.read_at IS NULL)
  AND (sqlc.narg(kinds)::text[] IS NULL OR notification_events.kind = ANY(sqlc.narg(kinds)::text[]))
  AND (sqlc.narg(before_at)::timestamptz IS NULL
    OR (notifications.created_at, notifications.id) < (sqlc.narg(before_at)::timestamptz, sqlc.narg(before_id)::uuid))
ORDER BY notifications.created_at DESC, notifications.id DESC
LIMIT @max_count;

-- name: CountUnreadNotifications :one
SELECT count(*) FROM notifications WHERE user_id = @user_id AND read_at IS NULL;

-- name: MarkNotificationsRead :execrows
UPDATE notifications SET read_at = @now WHERE user_id = @user_id AND id = ANY(@ids::uuid[]) AND read_at IS NULL;

-- name: MarkAllNotificationsRead :execrows
UPDATE notifications SET read_at = @now WHERE user_id = @user_id AND read_at IS NULL;

-- name: ListNotificationPreferences :many
SELECT * FROM notification_preferences WHERE user_id = @user_id ORDER BY kind;

-- name: UpsertNotificationPreference :exec
INSERT INTO notification_preferences (user_id, kind, in_app, web_push, rule_reservations, updated_at)
VALUES (@user_id, @kind, @in_app, @web_push, @rule_reservations, @now)
ON CONFLICT (user_id, kind) DO UPDATE SET in_app = EXCLUDED.in_app, web_push = EXCLUDED.web_push,
  rule_reservations = EXCLUDED.rule_reservations, updated_at = EXCLUDED.updated_at;

-- name: GetReservationForNotification :one
-- 競合の通知に載せる、予約の番組名とサービス名。
SELECT reservations.id, reservations.name, reservations.start_at, reservations.end_at, reservations.updated_at,
  services.name AS service_name
FROM reservations JOIN services ON services.id = reservations.service_id
WHERE reservations.id = @id;

-- name: HasConflictNotificationSince :one
-- 予約の競合を、since 以降に通知したかどうか。同じ予約の競合を繰り返し通知しないために使う (#430)。
-- partial が false なら、一部を録れない見込みになった通知 (#3305) は数えない。すべて録れない見込みになったら、改めて通知するためである。
SELECT EXISTS (
  SELECT 1 FROM notification_events
  WHERE kind = 'reservation_conflict' AND payload->>'reservationId' = @reservation_id::text AND occurred_at >= @since
    AND (@partial::boolean OR NOT coalesce((payload->>'partial')::boolean, false))
);

-- name: GetNotificationEvent :one
SELECT * FROM notification_events WHERE id = @id;

-- name: GetReservationAudience :one
-- 予約の通知を受け取るユーザーを決める材料。手動予約なら予約したユーザー、ルール予約なら一致したルールを作ったユーザー。
-- rule_ids と rule_names は、ルールを作った順に並べる。rule_creators は順不同で、ルールを作ったユーザーが消えていれば入れない。
SELECT r.kind, r.created_by,
  COALESCE(array_agg(ru.id ORDER BY ru.created_at, ru.id) FILTER (WHERE ru.id IS NOT NULL), '{}')::uuid[] AS rule_ids,
  COALESCE(array_agg(ru.name ORDER BY ru.created_at, ru.id) FILTER (WHERE ru.id IS NOT NULL), '{}')::text[] AS rule_names,
  COALESCE(array_agg(DISTINCT ru.created_by) FILTER (WHERE ru.created_by IS NOT NULL), '{}')::uuid[] AS rule_creators
FROM reservations r
LEFT JOIN reservation_rules rr ON rr.reservation_id = r.id
LEFT JOIN rules ru ON ru.id = rr.rule_id
WHERE r.id = @id
GROUP BY r.id;

-- name: DeleteNotificationEventsBefore :execrows
-- 配信し終えた通知のイベントのうち、before より前に起きたものを、max_count 件まで消す。ユーザーごとの通知も一緒に消える。
-- まだ配信していないイベントは消さない。
DELETE FROM notification_events
WHERE id IN (
  SELECT e.id FROM notification_events e
  WHERE e.dispatched_at IS NOT NULL AND e.occurred_at < @before
  ORDER BY e.occurred_at
  LIMIT @max_count
);

-- name: RemoveUserFromNotificationAudiences :exec
-- 通知を受け取るユーザーの一覧から、消すユーザーを外す (#1382)。外部キーがないので、カスケードでは消えない。
UPDATE notification_events SET audience = array_remove(audience, @user_id::uuid) WHERE @user_id::uuid = ANY(audience);
