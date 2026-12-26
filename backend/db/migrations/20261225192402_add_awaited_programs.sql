-- +goose Up
-- create "awaited_programs" table
CREATE TABLE "awaited_programs" ("service_id" bigint NOT NULL, "event_id" bigint NOT NULL, "start_at" timestamptz NOT NULL, "end_at" timestamptz NOT NULL, "end_undecided" boolean NOT NULL, PRIMARY KEY ("service_id", "event_id"), CONSTRAINT "awaited_programs_service_id_fkey" FOREIGN KEY ("service_id") REFERENCES "services" ("id") ON UPDATE NO ACTION ON DELETE CASCADE);

-- +goose Down
-- reverse: create "awaited_programs" table
DROP TABLE "awaited_programs";
