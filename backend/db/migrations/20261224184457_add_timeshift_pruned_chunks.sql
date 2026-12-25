-- +goose Up
-- create "timeshift_pruned_chunks" table
CREATE TABLE "timeshift_pruned_chunks" ("id" uuid NOT NULL, "service_id" bigint NOT NULL, "started_at" timestamptz NOT NULL, "ended_at" timestamptz NOT NULL, PRIMARY KEY ("id"), CONSTRAINT "timeshift_pruned_chunks_service_id_fkey" FOREIGN KEY ("service_id") REFERENCES "services" ("id") ON UPDATE NO ACTION ON DELETE CASCADE);
-- create index "timeshift_pruned_chunks_service_ended_at_idx" to table: "timeshift_pruned_chunks"
CREATE INDEX "timeshift_pruned_chunks_service_ended_at_idx" ON "timeshift_pruned_chunks" ("service_id", "ended_at");

-- +goose Down
-- reverse: create index "timeshift_pruned_chunks_service_ended_at_idx" to table: "timeshift_pruned_chunks"
DROP INDEX "timeshift_pruned_chunks_service_ended_at_idx";
-- reverse: create "timeshift_pruned_chunks" table
DROP TABLE "timeshift_pruned_chunks";
