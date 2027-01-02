-- name: ListReservationsToFollow :many
-- 番組を指定した予約のうち、予約か番組の終わりがまだ来ていないものと、その番組の今の EPG。
-- 予約の終わりが過ぎた後は、同じ放送の終わりが延びたとき (番組が予約の終わりより前に始まる) だけ追従する。
-- 番組が予約の終わりより後に始まるなら、EID が別の番組に再利用されたものとみなし、古い予約を書き換えない (#510)。
-- イベントリレーは、ListReservationsToRelay で別に追う。
SELECT r.id, r.kind, r.enabled, r.service_id, r.event_id, r.start_at, r.end_at, r.name, r.description, r.extended, r.genres,
  p.start_at AS program_start_at, p.end_at AS program_end_at, p.end_undecided AS program_end_undecided,
  p.name AS program_name, p.description AS program_description, p.extended AS program_extended,
  p.genres AS program_genres
FROM reservations r
JOIN programs p ON p.service_id = r.service_id AND p.event_id = r.event_id
WHERE r.event_id IS NOT NULL
  -- 放送中に上流から消え、消えた時刻で終わらせた番組 (vanished_at、設計書 3.3) には追従しない。予約の終わりを縮めず、録画は予定の終わりまで録る (設計書 5.1)。
  AND NOT (p.vanished_at IS NOT NULL AND p.end_at = p.vanished_at)
  AND (
    coalesce(r.planned_end_at, r.end_at) > @now::timestamptz
    OR (p.end_at > @now::timestamptz AND p.start_at < coalesce(r.planned_end_at, r.end_at))
  )
ORDER BY r.id;

-- name: UpdateReservationProgram :exec
UPDATE reservations SET
  start_at = @start_at,
  end_at = @end_at,
  name = @name,
  description = @description,
  extended = @extended,
  genres = @genres,
  updated_at = @now
WHERE id = @id;

-- name: UpdateRecordingProgram :execrows
-- 予約の録画の番組情報を、追従した予約に合わせる。録画を始めた後に繰り下げや延長が届いても、録画に古い時刻を残さない (#1045)。
UPDATE recordings SET
  start_at = @start_at,
  end_at = @end_at,
  name = @name,
  description = @description,
  extended = @extended,
  name_normalized = @name_normalized,
  series = @series::text,
  description_normalized = @description_normalized,
  updated_at = @now
WHERE reservation_id = @reservation_id;

-- name: InsertRelayedReservation :one
-- リレー予約を、リレー先の番組の情報をコピーして作る。リレー先の予約がすでにあれば何もせず、行を返さない。
-- 番組の終了時刻が未定なら、予約の終わりを、始まりから undecided_seconds 秒後にしておく。決まったら追従で直す (#521)。
INSERT INTO reservations (
  id, kind, service_id, event_id, start_at, end_at, name, reserved_name, description, extended, genres,
  enabled, follow_event_relay, settings, created_at, created_by, updated_at, updated_by, relayed_from
)
SELECT @id, 'program', p.service_id, p.event_id, p.start_at,
  CASE WHEN p.end_undecided OR p.end_at <= p.start_at
    THEN p.start_at + make_interval(secs => @undecided_seconds::double precision)
    ELSE p.end_at END,
  p.name, p.name, p.description, p.extended, p.genres,
  true, true, @settings, @now, NULL, @now, NULL, @relayed_from
FROM programs p
WHERE p.service_id = @service_id AND p.event_id = @event_id
ON CONFLICT (service_id, event_id) WHERE event_id IS NOT NULL DO NOTHING
RETURNING id;

-- name: ListFinishedReservations :many
-- 放送が終わって before より前に録画の予定の終わりが過ぎ、録画も終わった予約。
-- 担当が終わっていないか、録画中の録画があれば、引き継ぎや延長の途中なので含めない。
-- 割り当ての後に放送が延びると、予定の終わりより番組の終わりが後になるので、遅いほうで比較する。
-- 延長した録画では、延長した終わりとも比較する。終わった後も ListReservationsToRelay でリレー先を待つためである。
SELECT r.id
FROM reservations r
LEFT JOIN recordings recorded ON recorded.reservation_id = r.id
WHERE greatest(r.planned_end_at, r.end_at, recorded.overtime_until) <= @before::timestamptz
  AND NOT EXISTS (SELECT 1 FROM recording_assignments a WHERE a.reservation_id = r.id AND a.state <> 'finished')
  AND NOT EXISTS (SELECT 1 FROM recordings rec WHERE rec.reservation_id = r.id AND rec.state = 'recording')
ORDER BY r.id;

-- name: ListReservationsToRelay :many
-- イベントリレーで別のサービスに続く番組の、有効で追従する予約と、その番組の関連。
-- 延長で臨時のサブチャンネルへ移るときは、移る先の番組が、移った時点で初めて EPG に出ることがあるので、
-- 予約の終わりが過ぎても、終わりが since より後の予約は追う (#639)。EID が再利用された番組 (予約の終わりより後に始まる) は除く。
-- 予約の終わりは、過ぎると延長しても動かないので、延長した録画では、録画に残した延長した終わりとの遅いほうで比較する。
-- 録画が終わった直後にリレー先が出ることがあるので、録画の状態では絞らない。
SELECT r.id, r.kind, r.service_id, r.settings,
  (
    SELECT ru.settings FROM reservation_rules rr JOIN rules ru ON ru.id = rr.rule_id
    WHERE rr.reservation_id = r.id
    ORDER BY ru.created_at, ru.id
    LIMIT 1
  )::jsonb AS rule_settings,
  p.related_items AS program_related_items
FROM reservations r
JOIN programs p ON p.service_id = r.service_id AND p.event_id = r.event_id
LEFT JOIN recordings rec ON rec.reservation_id = r.id
WHERE r.event_id IS NOT NULL AND r.enabled AND r.follow_event_relay
  AND greatest(coalesce(r.planned_end_at, r.end_at), rec.overtime_until) > @since::timestamptz
  AND p.start_at < coalesce(r.planned_end_at, r.end_at)
  AND p.related_items @> '[{"type": "relay"}]'::jsonb
ORDER BY r.id;
