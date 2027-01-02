-- +goose Up
-- create "rule_matches" table
CREATE TABLE "rule_matches" ("rule_id" uuid NOT NULL, "next_at" timestamptz NULL, "start_at" timestamptz NULL, "aired_at" timestamptz NULL, PRIMARY KEY ("rule_id"), CONSTRAINT "rule_matches_rule_id_fkey" FOREIGN KEY ("rule_id") REFERENCES "rules" ("id") ON UPDATE NO ACTION ON DELETE CASCADE);
-- modify "recording_history" table
ALTER TABLE "recording_history" ADD COLUMN "rule_id" uuid NULL, ADD CONSTRAINT "recording_history_rule_id_fkey" FOREIGN KEY ("rule_id") REFERENCES "rules" ("id") ON UPDATE NO ACTION ON DELETE SET NULL;
-- 残っている録画の分は、録画からルールを埋める (#3276)。
UPDATE "recording_history" AS h SET "rule_id" = rec."rule_id" FROM "recordings" AS rec WHERE rec."id" = h."recording_id" AND rec."rule_id" IS NOT NULL;
-- create index "recording_history_rule_id_start_at_idx" to table: "recording_history"
CREATE INDEX "recording_history_rule_id_start_at_idx" ON "recording_history" ("rule_id", "start_at") WHERE (rule_id IS NOT NULL);

-- +goose Down
-- reverse: create index "recording_history_rule_id_start_at_idx" to table: "recording_history"
DROP INDEX "recording_history_rule_id_start_at_idx";
-- reverse: modify "recording_history" table
ALTER TABLE "recording_history" DROP CONSTRAINT "recording_history_rule_id_fkey", DROP COLUMN "rule_id";
-- reverse: create "rule_matches" table
DROP TABLE "rule_matches";
