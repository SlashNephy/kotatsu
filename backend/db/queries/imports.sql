-- name: GetImportedTarget :one
-- インポート元のデータを、既にインポートしたかどうか。インポートしていれば、作った行の ID を返す。
SELECT target_id FROM import_sources WHERE source = @source AND instance = @instance AND kind = @kind AND source_id = @source_id;

-- name: ImportedTargetDiffers :one
-- 前にインポートして作った行が、同じ ID のインポート元のデータと、別のものか (#3300)。番組名は Kotatsu で変えられるので、比較しない。
-- 録画と録画履歴はサービスと開始で、予約はサービスとイベント ID で比較する。時刻予約どうしは、
-- イベント ID がどちらも NULL で、開始は Kotatsu で変えられるので、サービスだけで比較する。
-- 行を消していれば、比較できないので false を返す。
SELECT (EXISTS (SELECT 1 FROM recordings r WHERE r.id = @target_id AND (r.service_id <> @service_id OR r.start_at <> @start_at))
  OR EXISTS (SELECT 1 FROM recording_history h WHERE h.id = @target_id AND (h.service_id <> @service_id OR h.start_at <> @start_at))
  OR EXISTS (SELECT 1 FROM reservations v WHERE v.id = @target_id AND (v.service_id <> @service_id OR v.event_id IS DISTINCT FROM sqlc.narg(event_id)))
)::boolean AS differs;

-- name: InsertImportSource :exec
INSERT INTO import_sources (source, instance, kind, source_id, target_id, created_at)
VALUES (@source, @instance, @kind, @source_id, @target_id, @now);

-- name: DeleteFileImportSources :execrows
-- プールにある TS からインポートした録画の、インポートの記録を消す (#3302)。見つからない録画として片付けた後にファイルが戻ったら、
-- インポートし直せるようにする。ほかの録画ソフトからインポートした録画の記録は残す。
DELETE FROM import_sources WHERE source = 'files' AND kind = 'recorded' AND target_id = @recording_id;

-- name: IsEPGStationRecording :one
-- 録画が、EPGStation からインポートしたものか。インポートした録画は、録った範囲に番組の開始と終了を入れているので、
-- 解析でファイルの中の時刻と比較して、録れていない区間を求める (#2680)。
SELECT EXISTS (SELECT 1 FROM import_sources WHERE source = 'epgstation' AND kind = 'recorded' AND target_id = @recording_id);

-- name: ListServiceIDs :many
-- インポートするデータが参照するサービスが、Kotatsu にあるかを確認するのに使う。
SELECT id FROM services ORDER BY id;

-- name: InsertImportedRecording :exec
-- インポートした、録画を終えた録画を記録する。予約とは結び付けない。
-- PID ごとの内訳がないので、ドロップはすべて判定対象にする (設計書 5.3)。
INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, extended, genres, name_normalized, series, description_normalized,
  start_at, end_at, state, failure_reason, protected, drops, judged_drops, errors, scrambled, recorded_from, recorded_until, created_at, updated_at)
VALUES (@id, NULL, @service_id, sqlc.narg(event_id), @name, @description, @extended, @genres, @name_normalized, @series::text, @description_normalized,
  @start_at, @end_at, @state, NULL,
  @protected, @drops, @drops, @errors, @scrambled, @start_at, @end_at, @now, @now);

-- name: InsertImportedRecordingFile :exec
-- インポートした録画ファイルを記録する。書き終えたファイルなので、大きさと終わりも記録する。
INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
VALUES (@id, @recording_id, @kind, @pool_id, @path, @size, @started_at, @ended_at, @now);

-- name: RecordingFileExistsAt :one
-- プールのパスのファイルが、もう録画ファイルとして記録されているか (#1734)。Kotatsu が録った録画と、インポートした録画を、インポートし直さない。
SELECT EXISTS (SELECT 1 FROM recording_files WHERE pool_id = @pool_id AND path = @path);

-- name: InsertFileImportedRecording :exec
-- プールにあった TS からインポートした録画を記録する (#1734)。予約とは結び付けない。録った範囲は、ファイルの中の TOT から求めたもの。
INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, extended, name_normalized, series, description_normalized,
  start_at, end_at, state, failure_reason, protected, drops, errors, scrambled, recorded_from, recorded_until, created_at, updated_at)
VALUES (@id, NULL, @service_id, sqlc.narg(event_id), @name, @description, @extended, @name_normalized, @series::text, @description_normalized,
  @start_at, @end_at, 'completed', NULL, false, 0, 0, 0, @recorded_from, @recorded_until, @now, @now);

-- name: InsertExternalRecordingFile :exec
-- プールにあった TS を、Kotatsu が書いていないファイル (external) として、録画のセグメントに記録する (#1734)。
INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, external, created_at)
VALUES (@id, @recording_id, 'segment', @pool_id, @path, @size, @started_at, @ended_at, true, @now);
