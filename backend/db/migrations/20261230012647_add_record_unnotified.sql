-- +goose Up
-- modify "anime_records" table
ALTER TABLE "anime_records" ADD COLUMN "unnotified" boolean NOT NULL DEFAULT false;
-- modify "drama_records" table
ALTER TABLE "drama_records" ADD COLUMN "unnotified" boolean NOT NULL DEFAULT false;

-- +goose Down
-- reverse: modify "drama_records" table
ALTER TABLE "drama_records" DROP COLUMN "unnotified";
-- reverse: modify "anime_records" table
ALTER TABLE "anime_records" DROP COLUMN "unnotified";
