-- +goose Up
-- modify "recordings" table
ALTER TABLE "recordings" ADD COLUMN "stream_structure" jsonb NULL;

-- +goose Down
-- reverse: modify "recordings" table
ALTER TABLE "recordings" DROP COLUMN "stream_structure";
