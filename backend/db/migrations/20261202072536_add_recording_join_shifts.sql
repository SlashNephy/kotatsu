-- +goose Up
-- create "recording_join_shifts" table
CREATE TABLE "recording_join_shifts" ("file_id" uuid NOT NULL, "joined_file_id" uuid NOT NULL, "shift" bigint NOT NULL, "created_at" timestamptz NOT NULL, PRIMARY KEY ("file_id"), CONSTRAINT "recording_join_shifts_joined_file_id_fkey" FOREIGN KEY ("joined_file_id") REFERENCES "recording_files" ("id") ON UPDATE NO ACTION ON DELETE CASCADE);
-- create index "recording_join_shifts_joined_file_id_idx" to table: "recording_join_shifts"
CREATE INDEX "recording_join_shifts_joined_file_id_idx" ON "recording_join_shifts" ("joined_file_id");

-- +goose Down
-- reverse: create index "recording_join_shifts_joined_file_id_idx" to table: "recording_join_shifts"
DROP INDEX "recording_join_shifts_joined_file_id_idx";
-- reverse: create "recording_join_shifts" table
DROP TABLE "recording_join_shifts";
