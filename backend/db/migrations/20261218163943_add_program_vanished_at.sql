-- +goose Up
-- modify "programs" table
ALTER TABLE "programs" ADD COLUMN "vanished_at" timestamptz NULL;

-- +goose Down
-- reverse: modify "programs" table
ALTER TABLE "programs" DROP COLUMN "vanished_at";
