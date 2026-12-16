-- +goose Up
-- modify "system_settings" table
ALTER TABLE "system_settings" ADD CONSTRAINT "system_settings_capture_min_free_bytes_check" CHECK (capture_min_free_bytes >= 0), ADD COLUMN "capture_min_free_bytes" bigint NOT NULL DEFAULT 1000000000;

-- +goose Down
-- reverse: modify "system_settings" table
ALTER TABLE "system_settings" DROP COLUMN "capture_min_free_bytes", DROP CONSTRAINT "system_settings_capture_min_free_bytes_check";
