-- +goose Up
-- create "timeshift_viewers" table
CREATE TABLE "timeshift_viewers" ("service_id" bigint NOT NULL, "holder" uuid NOT NULL, "active_until" timestamptz NOT NULL, PRIMARY KEY ("service_id", "holder"), CONSTRAINT "timeshift_viewers_service_id_fkey" FOREIGN KEY ("service_id") REFERENCES "services" ("id") ON UPDATE NO ACTION ON DELETE CASCADE);

-- +goose Down
-- reverse: create "timeshift_viewers" table
DROP TABLE "timeshift_viewers";
