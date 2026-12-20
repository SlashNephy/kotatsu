-- +goose Up
-- modify "captures" table
ALTER TABLE "captures" ADD COLUMN "library_name" text NULL, ADD COLUMN "library_path" text NULL, ADD COLUMN "library_file_id" text NULL, ADD CONSTRAINT "captures_check" CHECK (((library_name IS NULL) = (library_path IS NULL)) AND ((library_name IS NULL) = (library_file_id IS NULL)) AND ((recording_id IS NULL) OR (library_name IS NULL)));

-- +goose Down
-- reverse: modify "captures" table
ALTER TABLE "captures" DROP CONSTRAINT "captures_check";
ALTER TABLE "captures" DROP COLUMN "library_file_id", DROP COLUMN "library_path", DROP COLUMN "library_name";
