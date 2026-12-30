-- name: ListAssignableReservations :many
-- 割り当ての対象の予約。有効で、録画の予定の終わりがまだ来ていないもの。
-- held_since は、mikan が担当を持って録っている録画の、録画を始めた時刻。録っていなければ NULL (#3306)。
-- held_limit_at は、その録画の延長の上限 (#3317)。
-- stream_opened は、録画のストリームを一度でも開けたか、ファイルを書いたかどうか (#3305)。
-- mikan が落ちるか担当を手放すと、担当の行は更新されなくなる。再起動した mikan かほかの mikan が続きを録るまでの間を見込み、
-- 最後の更新が @held_after より後なら、録っているとみなす。
SELECT r.id, r.kind, r.start_at, r.end_at, r.settings, r.assignment_state, r.assigned_tuner,
  r.planned_start_at, r.planned_end_at, r.assignment_peers, r.service_id, s.channel_type, s.channel,
  held.created_at AS held_since, held.extension_limit_at AS held_limit_at,
  (EXISTS (SELECT 1 FROM recording_assignments a WHERE a.reservation_id = r.id AND a.stream_generation > 0)
    OR EXISTS (SELECT 1 FROM recordings rec JOIN recording_files f ON f.recording_id = rec.id WHERE rec.reservation_id = r.id))::boolean AS stream_opened
FROM reservations r
JOIN services s ON s.id = r.service_id
LEFT JOIN recordings held ON held.reservation_id = r.id AND held.state = 'recording' AND EXISTS (
  SELECT 1 FROM recording_assignments a
  WHERE a.reservation_id = r.id AND a.state IN ('recording', 'handover') AND a.updated_at > @held_after::timestamptz
)
WHERE r.enabled AND coalesce(r.planned_end_at, r.end_at) > @now::timestamptz
ORDER BY r.id;

-- name: ListOvertimeRecordings :many
-- 番組が延長し、録画の予定の終わりを過ぎても、mikan が担当を持って録っている録画 (#3305)。
-- 延長で決まっている終わりがまだ来ていないか、その終わりは来ていても、放送の終わりを検知していないもの。終わりを記録する前でも、番組表の終了時刻が
-- 未定なら含める。延長していない録画は、予定の終わりに録画を終えるまでの間も含めない。番組の終わりを後ろの予約に譲る録画
-- (GetReservationForRecording の yields_tuner) は、終了時刻が未定でも延長しないので含めない。
SELECT r.id AS reservation_id, r.assigned_tuner::bigint AS assigned_tuner, r.planned_end_at::timestamptz AS planned_end_at,
  s.channel_type, s.channel, rec.overtime_until, rec.extension_limit_at
FROM recordings rec
JOIN reservations r ON r.id = rec.reservation_id
JOIN services s ON s.id = r.service_id
WHERE rec.state = 'recording' AND r.enabled AND r.assigned_tuner IS NOT NULL AND r.planned_end_at <= @now::timestamptz
  AND EXISTS (
    SELECT 1 FROM recording_assignments a
    WHERE a.reservation_id = r.id AND a.state IN ('recording', 'handover') AND a.updated_at > @held_after::timestamptz
  )
  AND (rec.overtime_until > @now::timestamptz OR rec.broadcast_ended_at IS NULL AND (
    rec.overtime_until IS NOT NULL OR EXISTS (
      SELECT 1 FROM programs p WHERE p.service_id = rec.service_id AND p.event_id = rec.event_id AND p.end_undecided
    ) AND NOT (r.assignment_state = 'partial' AND EXISTS (
      SELECT 1 FROM reservations n
      WHERE n.id = ANY (r.assignment_peers) AND n.enabled AND n.assigned_tuner = r.assigned_tuner
        AND n.planned_start_at >= r.planned_end_at AND n.planned_start_at < r.end_at
    ))
  ))
ORDER BY r.id;

-- name: ListFirstRuleSettings :many
-- ルール予約の録画設定に使う、一致したルールのうち最も古いものの上書き。
SELECT DISTINCT ON (rr.reservation_id) rr.reservation_id, ru.settings
FROM reservation_rules rr
JOIN rules ru ON ru.id = rr.rule_id
WHERE rr.reservation_id = ANY(@reservation_ids::uuid[])
ORDER BY rr.reservation_id, ru.created_at, ru.id;

-- name: ListUsableTuners :many
SELECT tuner_index, types FROM tuners WHERE is_available AND NOT is_fault ORDER BY tuner_index;

-- name: ListTunerOccupancies :many
-- チューナーサーバー自身の予約 (EDCB の予約) が、チューナーを使う時間帯 (#1536)。
SELECT tuner_index, start_at, end_at FROM tuner_occupancies ORDER BY tuner_index, start_at, end_at;

-- name: UpdateAssignment :exec
UPDATE reservations SET
  assignment_state = @assignment_state,
  assigned_tuner = @assigned_tuner,
  planned_start_at = @planned_start_at,
  planned_end_at = @planned_end_at,
  assignment_peers = @assignment_peers::uuid[]
WHERE id = @id;

-- name: ClearDisabledAssignments :execrows
-- 無効にした予約の割り当ての結果を消す。
UPDATE reservations SET assignment_state = 'pending', assigned_tuner = NULL, planned_start_at = NULL, planned_end_at = NULL,
  assignment_peers = '{}'
WHERE NOT enabled AND assignment_state <> 'pending';
