-- +goose Up
-- create index "recordings_failure_reason_idx" to table: "recordings"
CREATE INDEX "recordings_failure_reason_idx" ON "recordings" ("failure_reason") WHERE (failure_reason IS NOT NULL);
-- create index "recordings_state_idx" to table: "recordings"
CREATE INDEX "recordings_state_idx" ON "recordings" ("state");

-- +goose Down
-- reverse: create index "recordings_state_idx" to table: "recordings"
DROP INDEX "recordings_state_idx";
-- reverse: create index "recordings_failure_reason_idx" to table: "recordings"
DROP INDEX "recordings_failure_reason_idx";
