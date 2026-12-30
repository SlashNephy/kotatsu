-- name: ListTuners :many
SELECT tuner_index, name, types, is_available, is_remote, is_fault FROM tuners ORDER BY tuner_index;

-- name: DeleteTuners :exec
DELETE FROM tuners;

-- name: InsertTuner :exec
INSERT INTO tuners (tuner_index, name, types, is_available, is_remote, is_fault, updated_at)
VALUES (@tuner_index, @name, @types, @is_available, @is_remote, @is_fault, @now);

-- name: DeleteTunerOccupancies :exec
DELETE FROM tuner_occupancies;

-- name: InsertTunerOccupancy :exec
INSERT INTO tuner_occupancies (tuner_index, start_at, end_at) VALUES (@tuner_index, @start_at, @end_at)
ON CONFLICT DO NOTHING;

-- name: GetTunerServerStatus :one
SELECT degraded_since, last_error, clock_skew_ms, checked_at, broadcast_clock_skew_ms, broadcast_clock_checked_at, server_kind, server_version FROM tuner_server_status WHERE id;

-- name: UpsertTunerServerStatus :exec
-- 種類とバージョンが NULL なら (接続できない、判定に失敗した)、最後に分かったものを残す (#1538)。
INSERT INTO tuner_server_status (id, degraded_since, last_error, clock_skew_ms, checked_at, server_kind, server_version, outage_notified)
VALUES (true, @degraded_since, @last_error, @clock_skew_ms, @checked_at, sqlc.narg(server_kind), sqlc.narg(server_version), @outage_notified)
ON CONFLICT (id) DO UPDATE SET
  degraded_since = excluded.degraded_since,
  last_error = excluded.last_error,
  clock_skew_ms = excluded.clock_skew_ms,
  checked_at = excluded.checked_at,
  server_kind = COALESCE(excluded.server_kind, tuner_server_status.server_kind),
  server_version = COALESCE(excluded.server_version, tuner_server_status.server_version),
  outage_notified = excluded.outage_notified;

-- name: SetBroadcastClockSkew :exec
-- 録画している TS の TOT で計測した、放送の時刻と OS の時計の差を書く (#1309)。行がなければ作る。
INSERT INTO tuner_server_status (id, degraded_since, last_error, clock_skew_ms, checked_at, broadcast_clock_skew_ms, broadcast_clock_checked_at)
VALUES (true, NULL, '', NULL, @now, @skew_ms, @now)
ON CONFLICT (id) DO UPDATE SET broadcast_clock_skew_ms = excluded.broadcast_clock_skew_ms, broadcast_clock_checked_at = excluded.broadcast_clock_checked_at;

-- name: GetTunerServerOutage :one
-- 縮退し始めた日時と、その縮退を通知したかどうか (#3333)。
SELECT degraded_since, outage_notified FROM tuner_server_status WHERE id;

-- name: ListTunerServerDowntimes :many
-- まだ終わっていない、チューナーサーバーを止める予定を、始まる順に返す (#3333)。
SELECT id, start_at, end_at, created_at FROM tuner_server_downtimes WHERE end_at > @now::timestamptz ORDER BY start_at, end_at, id;

-- name: IsTunerServerDowntime :one
-- 今が、チューナーサーバーを止める予定の間かどうか。終わりの時刻は含まない。
SELECT EXISTS (SELECT 1 FROM tuner_server_downtimes WHERE start_at <= @now::timestamptz AND end_at > @now::timestamptz);

-- name: InsertTunerServerDowntime :exec
INSERT INTO tuner_server_downtimes (id, start_at, end_at, created_at) VALUES (@id, @start_at, @end_at, @now);

-- name: DeleteTunerServerDowntime :one
DELETE FROM tuner_server_downtimes WHERE id = @id RETURNING start_at, end_at;

-- name: DeleteEndedTunerServerDowntimes :exec
DELETE FROM tuner_server_downtimes WHERE end_at <= @now::timestamptz;
