-- +goose Up
-- create "persisted_queries" table
CREATE TABLE "persisted_queries" ("id" text NOT NULL, "body" text NOT NULL, "registered_at" timestamptz NOT NULL, PRIMARY KEY ("id"));

-- +goose Down
-- reverse: create "persisted_queries" table
DROP TABLE "persisted_queries";
