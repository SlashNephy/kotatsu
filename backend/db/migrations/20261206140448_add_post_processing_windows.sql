-- +goose Up
-- modify "system_settings" table
ALTER TABLE "system_settings" ADD COLUMN "post_processing_windows" jsonb NOT NULL DEFAULT '{}';

-- +goose Down
-- reverse: modify "system_settings" table
ALTER TABLE "system_settings" DROP COLUMN "post_processing_windows";
