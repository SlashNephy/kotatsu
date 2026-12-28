-- name: GetSystemSettings :one
SELECT * FROM system_settings WHERE id = 1;

-- name: LockSystemSettings :one
-- 行がなければ既定値で作り、行をロックする。同時に変えても、片方の変更を失わない。
INSERT INTO system_settings (id, recording_defaults, archive_retention_days, updated_at)
VALUES (1, '{}', @archive_retention_days, @now)
ON CONFLICT (id) DO UPDATE SET id = system_settings.id
RETURNING *;

-- name: UpdateSystemSettings :one
UPDATE system_settings SET recording_defaults = @recording_defaults, archive_retention_days = @archive_retention_days,
  notification_retention_days = @notification_retention_days, watch_progress_retention_days = @watch_progress_retention_days, network_activity_enabled = @network_activity_enabled,
  network_activity_enabled_at = @network_activity_enabled_at, network_activity_retention_days = @network_activity_retention_days, rule_defaults = @rule_defaults, mcp_enabled = @mcp_enabled,
  data_broadcast_ip_enabled = @data_broadcast_ip_enabled, external_player_urls_enabled = @external_player_urls_enabled,
  iptv_feeds_enabled = @iptv_feeds_enabled, recording_downloads_enabled = @recording_downloads_enabled, tvtplay_chapters_enabled = @tvtplay_chapters_enabled, cm_detector = @cm_detector, epgstation_api_enabled = @epgstation_api_enabled, anime_linking_enabled = @anime_linking_enabled, drama_linking_enabled = @drama_linking_enabled, comment_sources = @comment_sources,
  drcs_replacements = @drcs_replacements, timeshift_while_watching = @timeshift_while_watching,
  timeshift_while_watching_retention_seconds = @timeshift_while_watching_retention_seconds,
  history_max_drops = @history_max_drops, audit_retention_days = @audit_retention_days,
  audit_client_info_retention_days = @audit_client_info_retention_days, hibp_enabled = @hibp_enabled, web_push_subject = @web_push_subject,
  thumbnail_previews_enabled = @thumbnail_previews_enabled, sleep_control_enabled = @sleep_control_enabled, caption_threads = @caption_threads,
  jikkyo_channels = @jikkyo_channels, post_processing_windows = @post_processing_windows, capture_min_free_bytes = @capture_min_free_bytes,
  updated_at = @now
WHERE id = 1
RETURNING *;

-- name: LockChannelType :one
-- 変える前の値を監査ログに残すため、種別の行をロックして読む。
SELECT * FROM channel_types WHERE type = @type FOR UPDATE;

-- name: UpdateChannelType :one
UPDATE channel_types SET display_name = @display_name, sort_order = @sort_order, enabled = @enabled WHERE type = @type
RETURNING *;

-- name: LockService :one
-- 変える前の値を監査ログに残すため、サービスの行をロックして読む。
SELECT id, hidden, sort_order FROM services WHERE id = @id FOR UPDATE;

-- name: UpdateServiceDisplay :exec
-- 番組表に出さないマークと、並び順の上書きを変える。EPG の同期は、この 2 つを上書きしない (設計書 8.2)。
UPDATE services SET hidden = @hidden, sort_order = sqlc.narg(sort_order), updated_at = @now WHERE id = @id;

-- name: GetPostProcessingWindows :one
-- 後処理のジョブを始めてよい時間帯 (#2613)。ジョブを始めるたびに読むので、このカラムだけを読む。行がなければ、いつでも始める。
SELECT post_processing_windows FROM system_settings WHERE id = 1;
