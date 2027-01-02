-- +goose Up
-- 番組名に漢数字で書いた話数 (第七話) を、数字 (第7話) と同じく話数として読むようにした。漢数字の話数を含むものを空に戻し、読み直す。
-- 番組は次の全量の照合で、録画履歴は kotatsu migrate で埋める。
UPDATE "programs" SET "series" = NULL, "episode_number" = NULL WHERE "name" ~ '第[〇一二三四五六七八九十百]+話';
UPDATE "recording_history" SET "series" = NULL WHERE "name" ~ '第[〇一二三四五六七八九十百]+話';

-- +goose Down
-- 前の読み方では、漢数字の話数をシリーズ名の一部として読む。空に戻し、前のバージョンに読み直させる。
UPDATE "programs" SET "series" = NULL, "episode_number" = NULL WHERE "name" ~ '第[〇一二三四五六七八九十百]+話';
UPDATE "recording_history" SET "series" = NULL WHERE "name" ~ '第[〇一二三四五六七八九十百]+話';
