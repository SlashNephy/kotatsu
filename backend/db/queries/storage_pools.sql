-- name: ListStoragePools :many
SELECT * FROM storage_pools ORDER BY id;

-- name: UpsertStoragePool :one
-- 設定を保存する。消しても空きが増えなかった記録も消し、止めていた自動削除を再開する (設計書 6.1)。
INSERT INTO storage_pools (id, priority, min_free_bytes, deletion_order, low_since, updated_at)
VALUES (@id, @priority, @min_free_bytes, @deletion_order, NULL, @now)
ON CONFLICT (id) DO UPDATE SET priority = EXCLUDED.priority, min_free_bytes = EXCLUDED.min_free_bytes,
  deletion_order = EXCLUDED.deletion_order, updated_at = EXCLUDED.updated_at,
  unfreed_bytes = 0, unfreed_counted_bytes = 0, unfreed_at = NULL, unfreed_free_bytes = NULL, deletion_paused_at = NULL
RETURNING *;

-- name: MarkStoragePoolLow :execrows
-- 空き容量が閾値を下回ったままになったことを記録する。すでに記録していれば何もしない (0 行)。
UPDATE storage_pools SET low_since = @now WHERE id = @id AND low_since IS NULL;

-- name: SaveStoragePoolUnfreed :exec
-- 録画を消しても空きが増えなかった記録を残す。確認を始めてから管理者が設定を保存していれば、自動削除を再開したので、何もしない。
UPDATE storage_pools SET unfreed_bytes = @bytes, unfreed_counted_bytes = @counted_bytes, unfreed_at = @at, unfreed_free_bytes = @free_bytes,
  deletion_paused_at = @paused_at
WHERE id = @id AND updated_at = @settings_updated_at;

-- name: RecordStoragePoolMeasurement :exec
-- 容量の管理が計測した、プールの容量と空き容量を残す (#957)。設定の行がなければ、既定値で作る。設定を変えた日時 (updated_at) は変えない。
INSERT INTO storage_pools (id, priority, min_free_bytes, low_since, updated_at, total_bytes, free_bytes, measured_at)
VALUES (@id, 0, 0, NULL, @now, @total_bytes::bigint, @free_bytes::bigint, @now)
ON CONFLICT (id) DO UPDATE SET total_bytes = EXCLUDED.total_bytes, free_bytes = EXCLUDED.free_bytes, measured_at = EXCLUDED.measured_at;

-- name: ClearUnmountedStoragePoolMeasurements :exec
-- マウントされていないプール (設定から外したもの) の、前に計測した値を消す。設定は残す。
UPDATE storage_pools SET total_bytes = NULL, free_bytes = NULL, measured_at = NULL
WHERE NOT (id = ANY(@mounted::text[])) AND measured_at IS NOT NULL;

-- name: ClearStoragePoolLow :exec
UPDATE storage_pools SET low_since = NULL WHERE id = @id AND low_since IS NOT NULL;

-- name: ListDeletableRecordings :many
-- 容量の管理で消せる録画を、消す順に返す。watched_first なら、予約した人が見終えた録画 (watched) を先に並べ、それぞれを古い順に並べる。
-- watched_first でなければ、watched はどれも false にし、すべてを古い順に並べる。プール pool_id にファイルを持ち、保護されておらず、録画中でなく、
-- すべてのファイルがこのインスタンスにマウントされたプール mounted にあるもの。先頭から skip 件を飛ばす。
-- プールにあった TS をインポートしたファイル (external) は、録画を消しても残すので、それしか持たない録画は、消しても空かない (#1734)。
-- 予約した人が 2 人以上いる録画は、全員が見終えたときだけ watched にする。予約した人が分からない録画は watched にしない (#3274)。
SELECT r.id, r.name, (
  @watched_first::boolean
  AND EXISTS (SELECT 1 FROM recording_requesters q WHERE q.recording_id = r.id)
  AND NOT EXISTS (
    SELECT 1 FROM recording_requesters q WHERE q.recording_id = r.id
      AND NOT EXISTS (SELECT 1 FROM recording_watched w WHERE w.recording_id = q.recording_id AND w.user_id = q.user_id)
  )
)::boolean AS watched
FROM recordings r
WHERE NOT r.protected AND r.state <> 'recording'
  AND EXISTS (SELECT 1 FROM recording_files f WHERE f.recording_id = r.id AND f.pool_id = @pool_id AND NOT f.external)
  AND NOT EXISTS (SELECT 1 FROM recording_files f WHERE f.recording_id = r.id AND NOT (f.pool_id = ANY(@mounted::text[])))
ORDER BY watched DESC, r.recorded_from, r.id
LIMIT @max_count OFFSET @skip;

-- name: LockDeletableRecording :one
-- 消す直前に、録画をロックして、まだ消せることを確認する。
SELECT id, name FROM recordings WHERE id = @id AND NOT protected AND state <> 'recording' FOR UPDATE;

-- name: ListRequestersWatchedForShare :many
-- 録画を予約した人ごとに、見終えたかを返す。見終えた記録は、トランザクションが終わるまで取り消せないようロックする。
-- 消す順で先に選んだ録画を消す直前に、まだ見終えたままかを確認するのに使う (#3274)。
WITH watched AS (
  SELECT w.user_id FROM recording_watched w WHERE w.recording_id = @recording_id FOR SHARE
)
SELECT q.user_id, EXISTS (SELECT 1 FROM watched w WHERE w.user_id = q.user_id)::boolean AS watched
FROM recording_requesters q WHERE q.recording_id = @recording_id;

-- name: DeleteRecording :execrows
DELETE FROM recordings WHERE id = @id;

-- name: LockStoragePool :one
-- 変える前の値を監査ログに残すため、行をロックして読む。行がなければ、既定値で作ってから読む。
INSERT INTO storage_pools (id, priority, min_free_bytes, low_since, updated_at)
VALUES (@id, 0, 0, NULL, @now)
ON CONFLICT (id) DO UPDATE SET id = EXCLUDED.id
RETURNING *;
