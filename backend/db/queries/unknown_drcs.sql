-- name: UpsertUnknownDRCS :exec
-- 置き換える文字を引けなかった外字を足す (#2926)。あれば、出た回数を数え、最後に出た日時を進める。初めて見つけた録画は書き換えない。
INSERT INTO unknown_drcs (md5, width, height, depth, pattern, occurrences, first_seen_at, last_seen_at, first_recording_id)
VALUES (@md5, @width, @height, @depth, @pattern, 1, @now, @now, sqlc.narg(recording_id))
ON CONFLICT (md5) DO UPDATE SET
  occurrences = unknown_drcs.occurrences + 1, last_seen_at = excluded.last_seen_at,
  first_recording_id = COALESCE(unknown_drcs.first_recording_id, excluded.first_recording_id);

-- name: PruneUnknownDRCS :execrows
-- 最後に出た日時の新しいものから keep 件だけを残す。
DELETE FROM unknown_drcs WHERE md5 NOT IN (SELECT md5 FROM unknown_drcs ORDER BY last_seen_at DESC, md5 LIMIT @keep);

-- name: ListUnknownDRCS :many
-- 出た回数の多い順に返す。
SELECT * FROM unknown_drcs ORDER BY occurrences DESC, last_seen_at DESC, md5;

-- name: DeleteUnknownDRCS :exec
DELETE FROM unknown_drcs WHERE md5 = ANY(@md5s::text[]);
