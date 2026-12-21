-- +goose Up
-- modify "notification_events" table
ALTER TABLE "notification_events" DROP CONSTRAINT "notification_events_kind_check", ADD CONSTRAINT "notification_events_kind_check" CHECK (kind = ANY (ARRAY['recording_started'::text, 'recording_completed'::text, 'recording_stopped'::text, 'recording_failed'::text, 'reservation_conflict'::text, 'storage_low'::text, 'tuner_server_unreachable'::text, 'watch_reminder'::text, 'anime_recorded'::text, 'anime_record_failed'::text, 'drama_recorded'::text, 'drama_record_failed'::text, 'scrambled_recordings'::text, 'lineup_changed'::text]));
-- modify "notification_preferences" table
ALTER TABLE "notification_preferences" DROP CONSTRAINT "notification_preferences_kind_check", ADD CONSTRAINT "notification_preferences_kind_check" CHECK (kind = ANY (ARRAY['recording_started'::text, 'recording_completed'::text, 'recording_stopped'::text, 'recording_failed'::text, 'reservation_conflict'::text, 'storage_low'::text, 'tuner_server_unreachable'::text, 'watch_reminder'::text, 'anime_recorded'::text, 'anime_record_failed'::text, 'drama_recorded'::text, 'drama_record_failed'::text, 'scrambled_recordings'::text, 'lineup_changed'::text]));
-- modify "recordings" table
ALTER TABLE "recordings" DROP CONSTRAINT "recordings_state_check", ADD CONSTRAINT "recordings_state_check" CHECK (state = ANY (ARRAY['recording'::text, 'completed'::text, 'completed_with_errors'::text, 'partial'::text, 'stopped'::text, 'failed'::text]));

-- +goose Down
-- 中止した録画は、分ける前と同じく、取り消しを理由とする失敗に戻す。中止の通知のイベントは、古いバイナリが読めないので消す。
UPDATE "recordings" SET "state" = 'failed', "failure_reason" = 'cancelled' WHERE "state" = 'stopped';
DELETE FROM "notification_events" WHERE "kind" = 'recording_stopped';
DELETE FROM "notification_preferences" WHERE "kind" = 'recording_stopped';
UPDATE "webhooks" SET "kinds" = array_remove("kinds", 'recording_stopped') WHERE 'recording_stopped' = ANY("kinds");
-- reverse: modify "recordings" table
ALTER TABLE "recordings" DROP CONSTRAINT "recordings_state_check", ADD CONSTRAINT "recordings_state_check" CHECK (state = ANY (ARRAY['recording'::text, 'completed'::text, 'completed_with_errors'::text, 'partial'::text, 'failed'::text]));
-- reverse: modify "notification_preferences" table
ALTER TABLE "notification_preferences" DROP CONSTRAINT "notification_preferences_kind_check", ADD CONSTRAINT "notification_preferences_kind_check" CHECK (kind = ANY (ARRAY['recording_started'::text, 'recording_completed'::text, 'recording_failed'::text, 'reservation_conflict'::text, 'storage_low'::text, 'tuner_server_unreachable'::text, 'watch_reminder'::text, 'anime_recorded'::text, 'anime_record_failed'::text, 'drama_recorded'::text, 'drama_record_failed'::text, 'scrambled_recordings'::text, 'lineup_changed'::text]));
-- reverse: modify "notification_events" table
ALTER TABLE "notification_events" DROP CONSTRAINT "notification_events_kind_check", ADD CONSTRAINT "notification_events_kind_check" CHECK (kind = ANY (ARRAY['recording_started'::text, 'recording_completed'::text, 'recording_failed'::text, 'reservation_conflict'::text, 'storage_low'::text, 'tuner_server_unreachable'::text, 'watch_reminder'::text, 'anime_recorded'::text, 'anime_record_failed'::text, 'drama_recorded'::text, 'drama_record_failed'::text, 'scrambled_recordings'::text, 'lineup_changed'::text]));
