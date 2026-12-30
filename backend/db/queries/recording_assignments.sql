-- name: ListDueReservations :many
-- 担当の行を書く予約。有効で、チューナーの割り当てを計算済みで、予定の開始が due_before までに来て、まだ終わっておらず、担当の行のないもの。
SELECT r.id, r.assignment_state
FROM reservations r
WHERE r.enabled
  AND r.assignment_state IN ('ok', 'partial', 'conflict')
  AND r.planned_start_at <= @due_before::timestamptz
  AND r.planned_end_at > @now::timestamptz
  AND NOT EXISTS (SELECT 1 FROM recording_assignments a WHERE a.reservation_id = r.id)
ORDER BY r.planned_start_at, r.id;

-- name: InsertRecordingAssignment :exec
INSERT INTO recording_assignments (id, reservation_id, priority, state, generation, holder, lease_expires_at, created_at, updated_at)
VALUES (@id, @reservation_id, @priority, 'waiting', 0, NULL, NULL, @now, @now);

-- name: DeleteStaleRecordingAssignments :execrows
-- まだ mikan が取っていない担当の行のうち、録画しなくなった予約のものを消す。
-- 予約を無効にしたか、割り当てを計算し直す前の状態に戻ったか、予定の開始が due_before より後に動いたか、
-- mikan が取らないまま予定の終わりが過ぎたもの。
DELETE FROM recording_assignments a
USING reservations r
WHERE a.reservation_id = r.id
  AND a.state = 'waiting'
  AND (
    NOT r.enabled OR r.assignment_state = 'pending' OR r.planned_start_at > @due_before::timestamptz
    OR coalesce(r.planned_end_at, r.end_at) <= @now::timestamptz
  );

-- name: RearmMovedReservations :many
-- 番組が一度も放送中にならないまま、番組の始まりが延長の上限より後ろへ動き、録画を失敗で終えた予約を、動いた先の放送を録れる状態に戻す
-- (設計書 5.1、#3396)。予約と録画、予約と担当の行はどちらも 1 対 1 なので、録画を予約から切り離し、終わった担当の行を消す。
-- 割り当ても消す。録画の予定の終わりが過ぎたままだと、割り当てと番組の変更への追従の対象から外れる。
-- 放送中にならなかったかどうかは、GetRecordingCutOff の never_aired と同じ条件で決める。失敗の理由では絞らない。
-- mikan がいなくなり、FailStuckRecordings が stream_interrupted で失敗にした録画も含めるためである。
WITH moved AS (
  SELECT r.id, rec.id AS recording_id
  FROM reservations r
  JOIN recordings rec ON rec.reservation_id = r.id
  WHERE r.enabled AND r.end_at > @now::timestamptz
    AND rec.state = 'failed' AND rec.broadcast_started_at IS NULL AND (rec.not_broadcast OR rec.waited_for_broadcast)
    AND r.start_at > rec.extension_limit_at
    AND NOT EXISTS (SELECT 1 FROM recording_assignments a WHERE a.reservation_id = r.id AND a.state <> 'finished')
  FOR UPDATE OF r, rec
), detached AS (
  UPDATE recordings rec SET reservation_id = NULL, updated_at = @now FROM moved WHERE rec.id = moved.recording_id
), deleted AS (
  DELETE FROM recording_assignments a USING moved WHERE a.reservation_id = moved.id
)
UPDATE reservations r SET assignment_state = 'pending', assigned_tuner = NULL, planned_start_at = NULL, planned_end_at = NULL,
  assignment_peers = '{}'
FROM moved WHERE r.id = moved.id
RETURNING r.id, moved.recording_id, r.start_at;

-- name: UpdateWaitingRecordingPriorities :execrows
-- まだ mikan が取っていない担当の優先度を、予約の今の割り当ての状態に合わせる。
UPDATE recording_assignments a
SET priority = CASE WHEN r.assignment_state = 'conflict' THEN @conflict_priority::integer ELSE @priority::integer END, updated_at = @now
FROM reservations r
WHERE a.reservation_id = r.id
  AND a.state = 'waiting'
  AND a.priority <> CASE WHEN r.assignment_state = 'conflict' THEN @conflict_priority::integer ELSE @priority::integer END;

-- name: ListRecordingAssignments :many
SELECT * FROM recording_assignments ORDER BY created_at, id;

-- name: AcquireRecordingAssignment :one
-- mikan が、誰も持っていないか、リースの切れた担当を 1 つ取る。ほかの mikan が同時に取ろうとしている行は飛ばす。
-- 取るたびに世代番号を上げ、古い mikan のリースの延長を失敗させる。優先度の高い録画から取る。
-- 引き継ぎ待ちの担当は、リースが切れていなくても、ほかの mikan が取る (設計書 5.4)。
-- 取る前の状態と、リースの期限も返す。引き継ぎか、落ちた mikan の代わりかで、途切れた区間の扱いが変わる。
-- まだ誰も取っていない担当は、同じサービスのタイムシフトを録っている生きているほかの mikan があれば、@deferred_after より後に
-- 書いたものを取らずに、その mikan に任せる。同じ mikan が 1 本のストリームを分け合うためである (設計書 5.7、#2664)。
-- 任せるのは、予定の開始が @starts_after より後のものだけにする。開始の間際に書いた担当の行を待たせて、録れない時間を作らないためである。
-- 引き継ぎ待ちの担当は待たずに取る。タイムシフトの担当のほうが、録画を取った mikan を待つ。
WITH target AS (
  SELECT a.id, a.state AS previous_state, a.lease_expires_at AS previous_lease_expires_at FROM recording_assignments a
  JOIN reservations res ON res.id = a.reservation_id
  WHERE ((a.state IN ('waiting', 'recording') AND (a.holder IS NULL OR a.lease_expires_at <= @now::timestamptz))
    OR (a.state = 'handover' AND a.holder IS DISTINCT FROM @holder::uuid))
    -- 自分が録っている録画の担当は取らない。DB が止まっていた間にリースの期限が切れても、取得し直すと世代番号が進み、録画が止まる (#1073)。
    AND NOT (a.id = ANY(@active::uuid[]))
    AND (
      NOT (a.state = 'waiting' AND a.holder IS NULL AND COALESCE(res.planned_start_at, res.start_at) > @starts_after::timestamptz)
      OR a.updated_at <= @deferred_after::timestamptz
      OR EXISTS (
        SELECT 1 FROM timeshift_assignments t
        WHERE t.service_id = res.service_id AND t.state = 'recording' AND t.holder = @holder::uuid
      )
      OR NOT EXISTS (
        SELECT 1 FROM timeshift_assignments t
        WHERE t.service_id = res.service_id AND t.state = 'recording' AND t.holder IS DISTINCT FROM @holder::uuid
          AND t.lease_expires_at > @now::timestamptz
      )
    )
  ORDER BY a.priority DESC, a.created_at, a.id
  LIMIT 1
  FOR UPDATE OF a SKIP LOCKED
)
UPDATE recording_assignments a
SET holder = @holder, generation = a.generation + 1, lease_expires_at = @expires_at, state = 'recording', updated_at = @now
FROM target
WHERE a.id = target.id
RETURNING a.id, a.reservation_id, a.priority, a.generation, target.previous_state, target.previous_lease_expires_at;

-- name: RenewRecordingAssignment :execrows
-- 担当のリースを延長する。世代番号が進んでいたら、ほかの mikan が取ったので、延長しない。引き継ぎ待ちの間も延長する。
-- 期限が切れていても、世代番号が進んでいなければ誰も取っていないので、延長する。DB が止まっていた間に期限が切れても、録り続けるため (#1073)。
UPDATE recording_assignments SET lease_expires_at = @expires_at, updated_at = @now
WHERE id = @id AND generation = @generation AND holder = @holder AND state IN ('recording', 'handover');

-- name: RecordingAssignmentExists :one
-- 担当の行が残っているかどうか。予約を消すと、担当の行も一緒に消える。
SELECT EXISTS (SELECT 1 FROM recording_assignments WHERE id = @id);

-- name: MarkRecordingHandover :execrows
-- 止まる mikan が、担当に引き継ぎ待ちのマークを付ける (設計書 5.4)。
UPDATE recording_assignments SET state = 'handover', updated_at = @now
WHERE id = @id AND generation = @generation AND holder = @holder AND state = 'recording';

-- name: ReleaseRecordingAssignment :exec
-- 止まる mikan が、引き継ぐ mikan がいないときに、担当を手放す。再起動した mikan が、リースが切れるのを待たずに取れる。
UPDATE recording_assignments SET state = 'recording', holder = NULL, lease_expires_at = NULL, updated_at = @now
WHERE id = @id AND generation = @generation AND holder = @holder AND state IN ('recording', 'handover');

-- name: MarkRecordingStreamOpened :exec
-- 担当を取った mikan が、ストリームを開いたことを記録する。
UPDATE recording_assignments SET stream_generation = @generation, updated_at = @now
WHERE id = @id AND generation = @generation AND stream_generation < @generation;

-- name: GetRecordingAssignmentStream :one
SELECT generation, stream_generation FROM recording_assignments WHERE id = @id;

-- name: FinishRecordingAssignment :execrows
-- 録画を終えた担当の行を、終わったことにする。世代番号が進んでいたら、何もしない。引き継ぎ待ちの間に予定の終わりが来ても終える。
UPDATE recording_assignments SET state = 'finished', holder = NULL, lease_expires_at = NULL, updated_at = @now
WHERE id = @id AND generation = @generation AND holder = @holder AND state IN ('recording', 'handover');

-- name: GetReservationForRecording :one
-- 録画に使う予約の情報。予定の時刻は、録画中も neko が計算し直すので、録画しながら読み直す。
-- yields_tuner は、同じチューナーの後ろの予約に、本編の終わりを削られているかどうか (設計書 4.5)。
-- extension_limit_at は、延長の上限 (#3317)。録画中でないか、上限を持たなければ NULL。
-- recorded_from は、録画中の録画を始めた時刻。録画中でなければ NULL。
SELECT r.id, r.kind, r.service_id, r.event_id, r.name, r.description, r.start_at, r.end_at, r.enabled,
  r.planned_start_at, r.planned_end_at, r.settings, s.name AS service_name, s.channel_type, s.channel,
  (r.assignment_state = 'partial' AND EXISTS (
    SELECT 1 FROM reservations p
    WHERE p.id = ANY (r.assignment_peers) AND p.enabled AND p.assigned_tuner = r.assigned_tuner
      AND p.planned_start_at >= r.planned_end_at AND p.planned_start_at < r.end_at
  ))::boolean AS yields_tuner,
  rec.extension_limit_at, rec.recorded_from
FROM reservations r
JOIN services s ON s.id = r.service_id
LEFT JOIN recordings rec ON rec.reservation_id = r.id AND rec.state = 'recording'
WHERE r.id = @id;

-- name: LockRecordingAssignmentGeneration :one
-- 録画を終える前に、担当の行をロックして、今の世代番号を読む。ほかの mikan が取っていたら、録画を終えない。
SELECT generation FROM recording_assignments WHERE id = @id FOR UPDATE;

-- name: ListMissedRecordingAssignments :many
-- mikan が 1 台も担当を取らないまま、予定の終わりが過ぎた予約。録画の行がまだなければ、失敗として記録する (#517)。
SELECT r.id, r.service_id, r.event_id, r.name, r.description, r.extended, r.start_at, r.end_at, r.planned_start_at, s.name AS service_name
FROM recording_assignments a
JOIN reservations r ON r.id = a.reservation_id
JOIN services s ON s.id = r.service_id
WHERE a.state = 'waiting'
  AND r.enabled
  AND coalesce(r.planned_end_at, r.end_at) <= @now::timestamptz
  AND NOT EXISTS (SELECT 1 FROM recordings rec WHERE rec.reservation_id = r.id)
ORDER BY r.id;

-- name: ListSkippedConflictReservations :many
-- チューナーを奪えない EDCB で録りに行かない、競合した予約のうち、予定の開始が過ぎ、録画の行も担当の行もないもの (#1536)。
-- 録画の失敗として記録する。
SELECT r.id, r.service_id, r.event_id, r.name, r.description, r.extended, r.start_at, r.end_at, r.planned_start_at, s.name AS service_name
FROM reservations r
JOIN services s ON s.id = r.service_id
WHERE r.enabled
  AND r.assignment_state = 'conflict'
  AND r.planned_start_at <= @now::timestamptz
  AND NOT EXISTS (SELECT 1 FROM recordings rec WHERE rec.reservation_id = r.id)
  AND NOT EXISTS (SELECT 1 FROM recording_assignments a WHERE a.reservation_id = r.id)
ORDER BY r.id;

-- name: DeleteUnrecordedRecordingAssignment :execrows
-- 録画の行を作らずに終えた担当の行 (録画を始める前に予約を無効にした、など) を消す。世代番号が進んでいたら、何もしない。
-- 終わったことにして残すと、予約を有効に戻しても、担当の行を書き直せない (#523)。
DELETE FROM recording_assignments a
WHERE a.id = @id AND a.generation = @generation AND a.holder = @holder AND a.state IN ('recording', 'handover')
  AND NOT EXISTS (SELECT 1 FROM recordings rec WHERE rec.reservation_id = a.reservation_id);

-- name: ReleaseUnrecordableRecordingAssignment :exec
-- 録画できない理由がこの mikan にあるので、担当を手放し、まだ取っていない状態に戻す (#524)。ほかの mikan が取る。
-- まだ何も録っていないので、続きとしてではなく、初めから録る。予定の終わりまで誰も取らなければ、neko が消す。
UPDATE recording_assignments SET state = 'waiting', holder = NULL, lease_expires_at = NULL, updated_at = @now
WHERE id = @id AND generation = @generation AND holder = @holder AND state = 'recording';

-- name: GetDatabaseNow :one
-- DB の今の時刻。mikan の時計がずれていても、担当のリースの期限を同じ時刻で比較するのに使う (#526)。
SELECT clock_timestamp()::timestamptz AS now;
