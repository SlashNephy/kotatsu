-- +goose Up
-- modify "notification_events" table
ALTER TABLE "notification_events" DROP CONSTRAINT "notification_events_kind_check", ADD CONSTRAINT "notification_events_kind_check" CHECK (kind = ANY (ARRAY['recording_started'::text, 'recording_completed'::text, 'recording_stopped'::text, 'recording_failed'::text, 'reservation_conflict'::text, 'storage_low'::text, 'tuner_server_unreachable'::text, 'watch_reminder'::text, 'caption_keyword_found'::text, 'anime_recorded'::text, 'anime_record_failed'::text, 'drama_recorded'::text, 'drama_record_failed'::text, 'scrambled_recordings'::text, 'lineup_changed'::text]));
-- modify "notification_preferences" table
ALTER TABLE "notification_preferences" DROP CONSTRAINT "notification_preferences_kind_check", ADD CONSTRAINT "notification_preferences_kind_check" CHECK (kind = ANY (ARRAY['recording_started'::text, 'recording_completed'::text, 'recording_stopped'::text, 'recording_failed'::text, 'reservation_conflict'::text, 'storage_low'::text, 'tuner_server_unreachable'::text, 'watch_reminder'::text, 'caption_keyword_found'::text, 'anime_recorded'::text, 'anime_record_failed'::text, 'drama_recorded'::text, 'drama_record_failed'::text, 'scrambled_recordings'::text, 'lineup_changed'::text]));

-- +goose Down
-- 字幕キーワードの通知は、古いバイナリが読めないので消す。
DELETE FROM "notification_events" WHERE "kind" = 'caption_keyword_found';
DELETE FROM "notification_preferences" WHERE "kind" = 'caption_keyword_found';
UPDATE "webhooks" SET "kinds" = array_remove("kinds", 'caption_keyword_found') WHERE 'caption_keyword_found' = ANY("kinds");
-- reverse: modify "notification_preferences" table
ALTER TABLE "notification_preferences" DROP CONSTRAINT "notification_preferences_kind_check", ADD CONSTRAINT "notification_preferences_kind_check" CHECK (kind = ANY (ARRAY['recording_started'::text, 'recording_completed'::text, 'recording_stopped'::text, 'recording_failed'::text, 'reservation_conflict'::text, 'storage_low'::text, 'tuner_server_unreachable'::text, 'watch_reminder'::text, 'anime_recorded'::text, 'anime_record_failed'::text, 'drama_recorded'::text, 'drama_record_failed'::text, 'scrambled_recordings'::text, 'lineup_changed'::text]));
-- reverse: modify "notification_events" table
ALTER TABLE "notification_events" DROP CONSTRAINT "notification_events_kind_check", ADD CONSTRAINT "notification_events_kind_check" CHECK (kind = ANY (ARRAY['recording_started'::text, 'recording_completed'::text, 'recording_stopped'::text, 'recording_failed'::text, 'reservation_conflict'::text, 'storage_low'::text, 'tuner_server_unreachable'::text, 'watch_reminder'::text, 'anime_recorded'::text, 'anime_record_failed'::text, 'drama_recorded'::text, 'drama_record_failed'::text, 'scrambled_recordings'::text, 'lineup_changed'::text]));
