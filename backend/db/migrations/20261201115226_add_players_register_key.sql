-- +goose Up
-- modify "players" table
ALTER TABLE "players" ADD COLUMN "register_key" text NULL;
-- create index "players_session_id_register_key_idx" to table: "players"
CREATE UNIQUE INDEX "players_session_id_register_key_idx" ON "players" ("session_id", "register_key");

-- +goose Down
-- reverse: create index "players_session_id_register_key_idx" to table: "players"
DROP INDEX "players_session_id_register_key_idx";
-- reverse: modify "players" table
ALTER TABLE "players" DROP COLUMN "register_key";
