-- +goose Up
-- modify "notification_events" table
ALTER TABLE "notification_events" DROP CONSTRAINT "notification_events_kind_check", ADD CONSTRAINT "notification_events_kind_check" CHECK (kind = ANY (ARRAY['recording_started'::text, 'recording_completed'::text, 'recording_stopped'::text, 'recording_failed'::text, 'reservation_conflict'::text, 'rule_stalled'::text, 'storage_low'::text, 'tuner_server_unreachable'::text, 'watch_reminder'::text, 'anime_recorded'::text, 'anime_record_failed'::text, 'drama_recorded'::text, 'drama_record_failed'::text, 'scrambled_recordings'::text, 'lineup_changed'::text]));
-- modify "notification_preferences" table
ALTER TABLE "notification_preferences" DROP CONSTRAINT "notification_preferences_kind_check", ADD CONSTRAINT "notification_preferences_kind_check" CHECK (kind = ANY (ARRAY['recording_started'::text, 'recording_completed'::text, 'recording_stopped'::text, 'recording_failed'::text, 'reservation_conflict'::text, 'rule_stalled'::text, 'storage_low'::text, 'tuner_server_unreachable'::text, 'watch_reminder'::text, 'anime_recorded'::text, 'anime_record_failed'::text, 'drama_recorded'::text, 'drama_record_failed'::text, 'scrambled_recordings'::text, 'lineup_changed'::text]));
-- modify "rule_matches" table
ALTER TABLE "rule_matches" ADD COLUMN "stalled_at" timestamptz NULL, ADD COLUMN "notified_at" timestamptz NULL;

-- +goose Down
-- reverse: modify "rule_matches" table
ALTER TABLE "rule_matches" DROP COLUMN "notified_at", DROP COLUMN "stalled_at";
-- 止まったルールの通知は、古いバイナリが読めないので消す。
DELETE FROM "notification_events" WHERE "kind" = 'rule_stalled';
DELETE FROM "notification_preferences" WHERE "kind" = 'rule_stalled';
UPDATE "webhooks" SET "kinds" = array_remove("kinds", 'rule_stalled') WHERE 'rule_stalled' = ANY("kinds");
-- reverse: modify "notification_preferences" table
ALTER TABLE "notification_preferences" DROP CONSTRAINT "notification_preferences_kind_check", ADD CONSTRAINT "notification_preferences_kind_check" CHECK (kind = ANY (ARRAY['recording_started'::text, 'recording_completed'::text, 'recording_stopped'::text, 'recording_failed'::text, 'reservation_conflict'::text, 'storage_low'::text, 'tuner_server_unreachable'::text, 'watch_reminder'::text, 'anime_recorded'::text, 'anime_record_failed'::text, 'drama_recorded'::text, 'drama_record_failed'::text, 'scrambled_recordings'::text, 'lineup_changed'::text]));
-- reverse: modify "notification_events" table
ALTER TABLE "notification_events" DROP CONSTRAINT "notification_events_kind_check", ADD CONSTRAINT "notification_events_kind_check" CHECK (kind = ANY (ARRAY['recording_started'::text, 'recording_completed'::text, 'recording_stopped'::text, 'recording_failed'::text, 'reservation_conflict'::text, 'storage_low'::text, 'tuner_server_unreachable'::text, 'watch_reminder'::text, 'anime_recorded'::text, 'anime_record_failed'::text, 'drama_recorded'::text, 'drama_record_failed'::text, 'scrambled_recordings'::text, 'lineup_changed'::text]));
