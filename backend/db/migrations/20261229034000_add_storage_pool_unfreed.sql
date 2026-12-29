-- +goose Up
-- modify "storage_pools" table
ALTER TABLE "storage_pools" ADD COLUMN "unfreed_bytes" bigint NOT NULL DEFAULT 0, ADD COLUMN "unfreed_counted_bytes" bigint NOT NULL DEFAULT 0, ADD COLUMN "unfreed_at" timestamptz NULL, ADD COLUMN "unfreed_free_bytes" bigint NULL, ADD COLUMN "deletion_paused_at" timestamptz NULL;

-- +goose Down
-- reverse: modify "storage_pools" table
ALTER TABLE "storage_pools" DROP COLUMN "deletion_paused_at", DROP COLUMN "unfreed_free_bytes", DROP COLUMN "unfreed_at", DROP COLUMN "unfreed_counted_bytes", DROP COLUMN "unfreed_bytes";
