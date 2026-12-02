-- +goose Up
-- modify "library_watch_progress" table
ALTER TABLE "library_watch_progress" ADD CONSTRAINT "library_watch_progress_check" CHECK (((library IS NULL) = (path IS NULL)) AND ((path IS NULL) = (name IS NULL))), ADD CONSTRAINT "library_watch_progress_duration_ms_check" CHECK (duration_ms >= 0), ADD COLUMN "library" text NULL, ADD COLUMN "path" text NULL, ADD COLUMN "name" text NULL, ADD COLUMN "duration_ms" bigint NULL;

-- +goose Down
-- reverse: modify "library_watch_progress" table
ALTER TABLE "library_watch_progress" DROP COLUMN "duration_ms", DROP COLUMN "name", DROP COLUMN "path", DROP COLUMN "library", DROP CONSTRAINT "library_watch_progress_duration_ms_check", DROP CONSTRAINT "library_watch_progress_check";
