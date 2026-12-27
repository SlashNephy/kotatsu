-- +goose Up
-- create index "programs_series_prefix_idx" to table: "programs"
CREATE INDEX "programs_series_prefix_idx" ON "programs" USING spgist ("series") WHERE (episode_number IS NOT NULL);
-- create index "recording_history_series_prefix_idx" to table: "recording_history"
CREATE INDEX "recording_history_series_prefix_idx" ON "recording_history" USING spgist ("series");

-- +goose Down
-- reverse: create index "recording_history_series_prefix_idx" to table: "recording_history"
DROP INDEX "recording_history_series_prefix_idx";
-- reverse: create index "programs_series_prefix_idx" to table: "programs"
DROP INDEX "programs_series_prefix_idx";
