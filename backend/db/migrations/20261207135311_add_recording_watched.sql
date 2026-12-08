-- +goose Up
-- create "recording_watched" table
CREATE TABLE "recording_watched" ("user_id" uuid NOT NULL, "recording_id" uuid NOT NULL, "source" text NOT NULL, "watched_at" timestamptz NOT NULL, PRIMARY KEY ("user_id", "recording_id"), CONSTRAINT "recording_watched_recording_id_fkey" FOREIGN KEY ("recording_id") REFERENCES "recordings" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, CONSTRAINT "recording_watched_user_id_fkey" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, CONSTRAINT "recording_watched_source_check" CHECK (source = ANY (ARRAY['playback'::text, 'manual'::text])));
-- create index "recording_watched_recording_id_idx" to table: "recording_watched"
CREATE INDEX "recording_watched_recording_id_idx" ON "recording_watched" ("recording_id");
-- これまでに終わりの近く (終わりの 10 秒以内か、長さの 90% 以上) まで見た録画を、視聴済みにする (#2183)。
INSERT INTO "recording_watched" ("user_id", "recording_id", "source", "watched_at")
SELECT w.user_id, w.recording_id, 'playback', w.updated_at FROM "watch_progress" w
JOIN "recordings" r ON r.id = w.recording_id
WHERE r.recorded_until IS NOT NULL
  AND w.position_ms >= least(
    extract(epoch FROM (r.recorded_until - r.recorded_from)) * 1000 - 10000,
    extract(epoch FROM (r.recorded_until - r.recorded_from)) * 1000 * 0.9
  );

-- +goose Down
-- reverse: create index "recording_watched_recording_id_idx" to table: "recording_watched"
DROP INDEX "recording_watched_recording_id_idx";
-- reverse: create "recording_watched" table
DROP TABLE "recording_watched";
