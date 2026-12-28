-- +goose Up
-- modify "recordings" table
ALTER TABLE "recordings" ADD COLUMN "overtime_until" timestamptz NULL;

-- +goose Down
-- reverse: modify "recordings" table
ALTER TABLE "recordings" DROP COLUMN "overtime_until";
