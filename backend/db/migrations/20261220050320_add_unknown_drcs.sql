-- +goose Up
-- create "unknown_drcs" table
CREATE TABLE "unknown_drcs" ("md5" text NOT NULL, "width" smallint NOT NULL, "height" smallint NOT NULL, "depth" smallint NOT NULL, "pattern" bytea NOT NULL, "occurrences" bigint NOT NULL, "first_seen_at" timestamptz NOT NULL, "last_seen_at" timestamptz NOT NULL, "first_recording_id" uuid NULL, PRIMARY KEY ("md5"), CONSTRAINT "unknown_drcs_first_recording_id_fkey" FOREIGN KEY ("first_recording_id") REFERENCES "recordings" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, CONSTRAINT "unknown_drcs_md5_check" CHECK (md5 ~ '^[0-9a-f]{32}$'::text));
-- create index "unknown_drcs_last_seen_at_idx" to table: "unknown_drcs"
CREATE INDEX "unknown_drcs_last_seen_at_idx" ON "unknown_drcs" ("last_seen_at");

-- +goose Down
-- reverse: create index "unknown_drcs_last_seen_at_idx" to table: "unknown_drcs"
DROP INDEX "unknown_drcs_last_seen_at_idx";
-- reverse: create "unknown_drcs" table
DROP TABLE "unknown_drcs";
