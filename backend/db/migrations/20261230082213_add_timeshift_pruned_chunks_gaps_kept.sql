-- +goose Up
-- modify "timeshift_pruned_chunks" table
ALTER TABLE "timeshift_pruned_chunks" ADD COLUMN "gap_before_kept" boolean NOT NULL DEFAULT false, ADD COLUMN "gap_after_kept" boolean NOT NULL DEFAULT false;

-- +goose Down
-- reverse: modify "timeshift_pruned_chunks" table
ALTER TABLE "timeshift_pruned_chunks" DROP COLUMN "gap_after_kept", DROP COLUMN "gap_before_kept";
