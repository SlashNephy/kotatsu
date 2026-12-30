-- +goose Up
-- modify "tuner_server_status" table
ALTER TABLE "tuner_server_status" ADD COLUMN "outage_notified" boolean NOT NULL DEFAULT false;
-- 更新の前から続いている縮退は、もう通知しているので、もう一度通知しない
UPDATE "tuner_server_status" SET "outage_notified" = true WHERE "degraded_since" IS NOT NULL;
-- create "tuner_server_downtimes" table
CREATE TABLE "tuner_server_downtimes" ("id" uuid NOT NULL, "start_at" timestamptz NOT NULL, "end_at" timestamptz NOT NULL, "created_at" timestamptz NOT NULL, PRIMARY KEY ("id"), CONSTRAINT "tuner_server_downtimes_check" CHECK (end_at > start_at));

-- +goose Down
-- reverse: create "tuner_server_downtimes" table
DROP TABLE "tuner_server_downtimes";
-- reverse: modify "tuner_server_status" table
ALTER TABLE "tuner_server_status" DROP COLUMN "outage_notified";
