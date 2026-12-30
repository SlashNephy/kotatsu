-- +goose Up
-- modify "recordings" table
ALTER TABLE "recordings" ADD COLUMN "extension_limit_at" timestamptz NULL;

-- +goose Down
-- reverse: modify "recordings" table
ALTER TABLE "recordings" DROP COLUMN "extension_limit_at";
