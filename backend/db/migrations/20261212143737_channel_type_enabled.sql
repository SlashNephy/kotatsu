-- +goose Up
-- modify "channel_types" table
ALTER TABLE "channel_types" ADD COLUMN "enabled" boolean NOT NULL DEFAULT true;

-- +goose Down
-- reverse: modify "channel_types" table
ALTER TABLE "channel_types" DROP COLUMN "enabled";
