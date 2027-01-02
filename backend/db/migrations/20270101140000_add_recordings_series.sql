-- +goose Up
-- modify "recordings" table
ALTER TABLE "recordings" ADD COLUMN "series" text NULL;
-- create index "recordings_series_idx" to table: "recordings"
CREATE INDEX "recordings_series_idx" ON "recordings" ("series");
-- create index "recordings_series_prefix_idx" to table: "recordings"
CREATE INDEX "recordings_series_prefix_idx" ON "recordings" USING spgist ("series");

-- +goose Down
-- reverse: create index "recordings_series_prefix_idx" to table: "recordings"
DROP INDEX "recordings_series_prefix_idx";
-- reverse: create index "recordings_series_idx" to table: "recordings"
DROP INDEX "recordings_series_idx";
-- reverse: modify "recordings" table
ALTER TABLE "recordings" DROP COLUMN "series";
