-- +goose Up
-- modify "storage_pools" table
ALTER TABLE "storage_pools" ADD CONSTRAINT "storage_pools_deletion_order_check" CHECK (deletion_order = ANY (ARRAY['oldest_first'::text, 'watched_first'::text])), ADD COLUMN "deletion_order" text NOT NULL DEFAULT 'oldest_first';
-- create "recording_requesters" table
CREATE TABLE "recording_requesters" ("recording_id" uuid NOT NULL, "user_id" uuid NOT NULL, PRIMARY KEY ("recording_id", "user_id"), CONSTRAINT "recording_requesters_recording_id_fkey" FOREIGN KEY ("recording_id") REFERENCES "recordings" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, CONSTRAINT "recording_requesters_user_id_fkey" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE CASCADE);
-- create index "recording_requesters_user_id_idx" to table: "recording_requesters"
CREATE INDEX "recording_requesters_user_id_idx" ON "recording_requesters" ("user_id");
-- 更新の前に始めた録画にも、分かる範囲で予約した人を残す。予約が残っていれば予約から、消えていれば録画に残したルールから求める。
-- 録画にはルールを 1 つしか残していないので、ほかのルールを作った人は分からない。予約が消えた手動予約の録画には、何も残さない
INSERT INTO "recording_requesters" ("recording_id", "user_id")
SELECT rec.id, r.created_by FROM "recordings" rec JOIN "reservations" r ON r.id = rec.reservation_id
WHERE r.kind <> 'rule' AND r.created_by IS NOT NULL
UNION
SELECT rec.id, ru.created_by FROM "recordings" rec JOIN "reservations" r ON r.id = rec.reservation_id
JOIN "reservation_rules" rr ON rr.reservation_id = r.id JOIN "rules" ru ON ru.id = rr.rule_id
WHERE r.kind = 'rule' AND ru.created_by IS NOT NULL
UNION
SELECT rec.id, ru.created_by FROM "recordings" rec JOIN "rules" ru ON ru.id = rec.rule_id
WHERE rec.reservation_id IS NULL AND ru.created_by IS NOT NULL;

-- +goose Down
-- reverse: create index "recording_requesters_user_id_idx" to table: "recording_requesters"
DROP INDEX "recording_requesters_user_id_idx";
-- reverse: create "recording_requesters" table
DROP TABLE "recording_requesters";
-- reverse: modify "storage_pools" table
ALTER TABLE "storage_pools" DROP CONSTRAINT "storage_pools_deletion_order_check", DROP COLUMN "deletion_order";
