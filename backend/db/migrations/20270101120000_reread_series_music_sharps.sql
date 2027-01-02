-- +goose Up
-- 番組名と概要の、話数の前の音楽のシャープ (♯01) を、# と同じく話数として読むようにした。♯ と数字を含むものを空に戻し、読み直す。
-- 番組は次の全量の照合で、録画履歴は kotatsu migrate で埋める。
UPDATE "programs" SET "series" = NULL, "episode_number" = NULL WHERE "name" || "description" || "extended"::text ~ '♯[\s　]*[0-9０-９]';
UPDATE "recording_history" SET "series" = NULL WHERE "name" ~ '♯[\s　]*[0-9０-９]';

-- +goose Down
-- 前の読み方では、♯ を話数の記号として読まない。空に戻し、前のバージョンに読み直させる。
UPDATE "programs" SET "series" = NULL, "episode_number" = NULL WHERE "name" || "description" || "extended"::text ~ '♯[\s　]*[0-9０-９]';
UPDATE "recording_history" SET "series" = NULL WHERE "name" ~ '♯[\s　]*[0-9０-９]';
