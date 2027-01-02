-- name: GetAnimeImport :one
SELECT * FROM anime_imports WHERE source = @source;

-- name: ListAnimeImports :many
SELECT * FROM anime_imports ORDER BY source;

-- name: RecordAnimeImport :exec
-- 取り込めたことを記録する。内容が変わっていなければ (304)、呼ぶ側が前の ETag と件数を渡す。
INSERT INTO anime_imports (source, etag, checked_at, imported_at, item_count, error)
VALUES (@source, sqlc.narg(etag), @now, @now, @item_count, NULL)
ON CONFLICT (source) DO UPDATE SET
  etag = excluded.etag, checked_at = excluded.checked_at, imported_at = excluded.imported_at,
  item_count = excluded.item_count, error = NULL;

-- name: RecordAnimeImportFailure :exec
-- 取り込めなかった理由を記録する。前に取り込めた内容と ETag は残し、1 時間後にまた問い合わせる。
INSERT INTO anime_imports (source, etag, checked_at, imported_at, item_count, error)
VALUES (@source, NULL, @now, NULL, 0, @error)
ON CONFLICT (source) DO UPDATE SET checked_at = excluded.checked_at, error = excluded.error;

-- name: LockAnimeImport :exec
-- 取り込み元 source の入れ替えを、1 つずつ行わせる。トランザクションが終わるまでロックする。
-- 取り込みのジョブが重なると、後の入れ替えが、先に入れた行と主キーでぶつかり、取り込めなかったと記録してしまうため。
SELECT pg_advisory_xact_lock(hashtext('kotatsu.anime_import'), hashtext(@source::text));

-- name: DeleteAnimeChannelDefinitions :exec
DELETE FROM anime_channel_definitions;

-- name: InsertAnimeChannelDefinitions :exec
-- 同じサービスは 1 度だけ渡す (先に出てきたものを使うのは、呼ぶ側で決める)。配列は NULL を持てないので、対応のない ID は 0 で渡す。
INSERT INTO anime_channel_definitions (channel_type, network_id, sid, name, syobocal_channel_id, annict_channel_id, jikkyo_channel_id)
SELECT t.channel_type, t.network_id, t.sid, t.name, NULLIF(t.syobocal_channel_id, 0), NULLIF(t.annict_channel_id, 0), NULLIF(t.jikkyo_channel_id, 0)
FROM (
  SELECT unnest(@channel_types::text[]) AS channel_type, unnest(@network_ids::bigint[]) AS network_id,
    unnest(@sids::bigint[]) AS sid, unnest(@names::text[]) AS name,
    unnest(@syobocal_channel_ids::integer[]) AS syobocal_channel_id, unnest(@annict_channel_ids::integer[]) AS annict_channel_id,
    unnest(@jikkyo_channel_ids::integer[]) AS jikkyo_channel_id
) AS t;

-- name: DeleteAnimeWorks :exec
DELETE FROM anime_works WHERE source = @source;

-- name: InsertAnimeWorks :exec
-- 配列は NULL を持てないので、対応のない ID は 0 で渡す。
INSERT INTO anime_works (source, syobocal_tid, position, annict_work_id, anilist_id, mal_id)
SELECT @source, t.syobocal_tid, t.position, NULLIF(t.annict_work_id, 0), NULLIF(t.anilist_id, 0), NULLIF(t.mal_id, 0)
FROM (
  SELECT unnest(@syobocal_tids::integer[]) AS syobocal_tid, unnest(@positions::smallint[]) AS position,
    unnest(@annict_work_ids::integer[]) AS annict_work_id, unnest(@anilist_ids::integer[]) AS anilist_id,
    unnest(@mal_ids::integer[]) AS mal_id
) AS t;

-- name: ListAnimeWorks :many
-- TID ごとに、自前の対応 (annict) があればそれを、なければ arm の対応を返す (#1223)。
SELECT w.syobocal_tid, w.position, w.annict_work_id, w.anilist_id, w.mal_id
FROM anime_works w
WHERE w.syobocal_tid = ANY(@syobocal_tids::integer[])
  AND (w.source = 'annict' OR NOT EXISTS (SELECT 1 FROM anime_works o WHERE o.syobocal_tid = w.syobocal_tid AND o.source = 'annict'))
ORDER BY w.syobocal_tid, w.position;

-- name: ListAnimeChannelServices :many
-- サービスごとに、取り込んだ対応と照合するための ID と種別、管理者の上書きを返す (設計書 3.8)。
-- 取り込んだ対応との照合は、地上波の他の地域やサブチャンネルの規則があるので、呼ぶ側で行う。
SELECT s.id AS service_id, s.network_id, s.sid, s.channel_type,
  o.syobocal_channel_id AS override_syobocal_channel_id,
  o.annict_channel_id AS override_annict_channel_id
FROM services s
LEFT JOIN anime_channel_overrides o ON o.service_id = s.id
ORDER BY s.id;

-- name: ListAnimeChannelDefinitions :many
SELECT channel_type, network_id, sid, name, syobocal_channel_id, annict_channel_id FROM anime_channel_definitions;

-- name: LockAnimeChannels :exec
-- チャンネルの対応 (取り込んだ対応と管理者の上書き) を変える前に、照合した結果を書いているトランザクションが終わるのを待つ。
-- トランザクションの終わりまで持ち、その間は、照合した結果を書くのを待たせる。
SELECT pg_advisory_xact_lock(hashtext('kotatsu.anime_channels'));

-- name: ShareAnimeChannels :exec
-- 照合した結果を書いている間、チャンネルの対応を変えるのを待たせる。書くトランザクションどうしは待たない。
-- 待つ間にコミットされた対応を読めるよう、対応を読むのとは別の文でロックを取る。
SELECT pg_advisory_xact_lock_shared(hashtext('kotatsu.anime_channels'));

-- name: LockAnimeChannelOverride :one
-- 変える前の値を監査ログに残すため、上書きの行をロックして読む。サービスがなければ行を返さない。
SELECT s.id AS service_id, o.syobocal_channel_id, o.annict_channel_id
FROM services s LEFT JOIN anime_channel_overrides o ON o.service_id = s.id
WHERE s.id = @service_id
FOR UPDATE OF s;

-- name: UpsertAnimeChannelOverride :exec
INSERT INTO anime_channel_overrides (service_id, syobocal_channel_id, annict_channel_id, updated_at)
VALUES (@service_id, sqlc.narg(syobocal_channel_id), sqlc.narg(annict_channel_id), @now)
ON CONFLICT (service_id) DO UPDATE SET
  syobocal_channel_id = excluded.syobocal_channel_id, annict_channel_id = excluded.annict_channel_id, updated_at = excluded.updated_at;

-- name: DeleteAnimeChannelOverride :exec
DELETE FROM anime_channel_overrides WHERE service_id = @service_id;

-- name: GetEPGChangeVersion :one
-- EPG の変更の通知の、今のバージョンを返す。一度も通知していなければ 0。
SELECT COALESCE((SELECT version FROM change_versions WHERE channel = 'epg'), 0)::bigint AS version;

-- name: GetAnimeMatchCursor :one
SELECT epg_version FROM anime_match_cursor WHERE id = 1;

-- name: SaveAnimeMatchCursor :exec
INSERT INTO anime_match_cursor (id, epg_version, updated_at) VALUES (1, @epg_version, @now)
ON CONFLICT (id) DO UPDATE SET epg_version = excluded.epg_version, updated_at = excluded.updated_at;

-- name: ListAnimePrograms :many
-- サービス service_ids の、from から to までと放送時間が重なる、アニメと特撮 (ジャンルの大分類 0x7) の番組を返す。
SELECT p.service_id, p.event_id, p.start_at, p.end_at, p.name, p.series_episode, p.series_repeat, p.related_items, m.finalized_at
FROM programs p
LEFT JOIN program_anime_matches m ON m.service_id = p.service_id AND m.start_at = p.start_at
WHERE p.service_id = ANY(@service_ids::bigint[]) AND p.start_at < @range_end AND p.end_at > @range_start
  AND p.genres @> '[{"lv1": 7}]'::jsonb
ORDER BY p.service_id, p.start_at;

-- name: ListAnimeProgramsToFinalize :many
-- 放送が終わり、結びつきを確定させていないアニメと特撮の番組を返す。
-- 過去の番組は、照合した記録があって確定させていないものだけを、新しいものから max_archived 件まで返す。
SELECT p.service_id, p.event_id, p.start_at, p.end_at, p.name, p.series_episode, p.series_repeat, p.related_items, false AS archived
FROM programs p
LEFT JOIN program_anime_matches m ON m.service_id = p.service_id AND m.start_at = p.start_at
WHERE p.service_id = ANY(@service_ids::bigint[]) AND p.end_at <= @now AND NOT p.end_undecided
  AND p.genres @> '[{"lv1": 7}]'::jsonb AND m.finalized_at IS NULL
UNION ALL
SELECT u.service_id, u.event_id, u.start_at, u.end_at, u.name, u.series_episode, u.series_repeat, u.related_items, true AS archived
FROM (
  SELECT a.service_id, a.event_id, a.start_at, a.end_at, a.name, a.series_episode, a.series_repeat, a.related_items
  FROM program_anime_matches m
  JOIN program_archives a ON a.service_id = m.service_id AND a.start_at = m.start_at AND a.event_id = m.event_id
  WHERE m.finalized_at IS NULL AND a.service_id = ANY(@service_ids::bigint[]) AND a.end_at <= @now
    AND NOT EXISTS (SELECT 1 FROM programs p WHERE p.service_id = a.service_id AND p.start_at = a.start_at)
  ORDER BY a.start_at DESC, a.service_id
  LIMIT @max_archived
) u
ORDER BY service_id, start_at;

-- name: ListSyobocalLookups :many
SELECT channel_id, day_start, fetched_at FROM syobocal_lookups
WHERE channel_id = ANY(@channel_ids::integer[]) AND day_start >= @range_start AND day_start < @range_end;

-- name: UpsertSyobocalLookup :exec
INSERT INTO syobocal_lookups (channel_id, day_start, fetched_at) VALUES (@channel_id, @day_start, @now)
ON CONFLICT (channel_id, day_start) DO UPDATE SET fetched_at = excluded.fetched_at;

-- name: UpsertSyobocalProgram :exec
INSERT INTO syobocal_programs (pid, tid, channel_id, start_at, end_at, offset_seconds, count, sub_title, st_sub_title, flag, deleted, fetched_at)
VALUES (@pid, @tid, @channel_id, @start_at, @end_at, @offset_seconds, @count, @sub_title, @st_sub_title, @flag, @deleted, @now)
ON CONFLICT (pid) DO UPDATE SET
  tid = excluded.tid, channel_id = excluded.channel_id, start_at = excluded.start_at, end_at = excluded.end_at,
  offset_seconds = excluded.offset_seconds, count = excluded.count, sub_title = excluded.sub_title,
  st_sub_title = excluded.st_sub_title, flag = excluded.flag, deleted = excluded.deleted, fetched_at = excluded.fetched_at;

-- name: DeleteMissingSyobocalPrograms :exec
-- 引いた ChID と期間にあったのに、返ってこなかった放送時間データを消す。期間は db.php と同じく「from < 終了 AND 開始 < to」で決める。
DELETE FROM syobocal_programs
WHERE channel_id = ANY(@channel_ids::integer[]) AND end_at > @range_start AND start_at < @range_end AND pid <> ALL(@pids::integer[]);

-- name: ListSyobocalPrograms :many
SELECT * FROM syobocal_programs
WHERE channel_id = ANY(@channel_ids::integer[]) AND end_at > @range_start AND start_at < @range_end
ORDER BY channel_id, start_at, pid;

-- name: DeleteMovedProgramAnimeMatches :exec
-- 放送時間が変わった番組の、前の放送時間の結びつきを消す。アーカイブへ移した、同じイベント ID の番組の結びつきは残す。
DELETE FROM program_anime_matches m
WHERE m.service_id = @service_id AND m.event_id = @event_id AND m.start_at <> @start_at
  AND NOT EXISTS (
    SELECT 1 FROM program_archives a WHERE a.service_id = m.service_id AND a.event_id = m.event_id AND a.start_at = m.start_at
  );

-- name: UpsertProgramAnimeMatch :exec
-- 照合したことを記録する。確定させた日時は、一度書いたら消さない。
INSERT INTO program_anime_matches (service_id, start_at, event_id, matched_at, finalized_at)
VALUES (@service_id, @start_at, @event_id, @now, sqlc.narg(finalized_at))
ON CONFLICT (service_id, start_at) DO UPDATE SET
  event_id = excluded.event_id, matched_at = excluded.matched_at,
  finalized_at = COALESCE(program_anime_matches.finalized_at, excluded.finalized_at);

-- name: DeleteProgramAnimeEpisodes :exec
DELETE FROM program_anime_episodes WHERE service_id = @service_id AND start_at = @start_at;

-- name: InsertProgramAnimeEpisode :exec
INSERT INTO program_anime_episodes (
  service_id, start_at, position, source, syobocal_tid, syobocal_pid, count_start, count_end, subtitle, is_first, is_last, is_rerun
)
VALUES (
  @service_id, @start_at, @position, @source, sqlc.narg(syobocal_tid), sqlc.narg(syobocal_pid),
  sqlc.narg(count_start), sqlc.narg(count_end), sqlc.narg(subtitle), @is_first, @is_last, @is_rerun
);

-- name: ListProgramAnimeEpisodes :many
-- 番組 (サービスと開始時刻の組) に結びついたエピソードを、番組ごとに並びの順で返す。
SELECT e.* FROM program_anime_episodes e
WHERE (e.service_id, e.start_at) IN (SELECT unnest(@service_ids::bigint[]), unnest(@start_ats::timestamptz[]))
ORDER BY e.service_id, e.start_at, e.position;

-- name: PruneSyobocalPrograms :execrows
-- 過去の番組を照合するために引いたばかりのデータは、照合に使っている途中かもしれないので残す。
DELETE FROM syobocal_programs WHERE end_at < @before AND fetched_at < @before;

-- name: PruneSyobocalLookups :execrows
DELETE FROM syobocal_lookups WHERE day_start < @before AND fetched_at < @before;

-- name: PruneProgramAnimeMatches :execrows
-- 番組表からも過去の番組からもなくなった番組の結びつきを消す。照合したばかりの結びつきは、番組を書く途中かもしれないので残す。
DELETE FROM program_anime_matches m
WHERE m.matched_at < @before
  AND NOT EXISTS (SELECT 1 FROM programs p WHERE p.service_id = m.service_id AND p.start_at = m.start_at)
  AND NOT EXISTS (SELECT 1 FROM program_archives a WHERE a.service_id = m.service_id AND a.start_at = m.start_at);

-- name: UpsertSyobocalTitle :exec
INSERT INTO syobocal_titles (tid, title, title_key, last_update) VALUES (@tid, @title, @title_key, sqlc.narg(last_update))
ON CONFLICT (tid) DO UPDATE SET title = excluded.title, title_key = excluded.title_key, last_update = excluded.last_update;

-- name: CountSyobocalTitles :one
SELECT count(*)::integer FROM syobocal_titles;

-- name: GetSyobocalTitlesLastUpdate :one
-- 取り込んだタイトルの、最も新しい更新日時を返す。1 つも取り込んでいなければ、行を返さない。
SELECT last_update FROM syobocal_titles WHERE last_update IS NOT NULL ORDER BY last_update DESC LIMIT 1;

-- name: ListSyobocalTitlesByKey :many
SELECT tid, title FROM syobocal_titles WHERE title_key = @title_key ORDER BY tid LIMIT 2;

-- name: ListAnimeTitleAliasSources :many
-- 作品名の対応 (anime_title_aliases) を作るための、しょぼいカレンダーで 1 つのエピソードだけに結びついた、番組表と過去の番組の番組を返す。
-- 2 話連続のような複数のエピソードに結びついた番組は、番組名の話数と、どのエピソードが対応するかを決められないので除く。
-- しょぼいカレンダーの登録は放送の直前まで変わる (延期、話数の訂正) ので、結びつきを確定させた番組だけを使う。
SELECT e.syobocal_tid::integer AS syobocal_tid, e.count_start::double precision AS count_start,
  coalesce(p.name, a.name)::text AS name, coalesce(p.series_episode, a.series_episode) AS series_episode
FROM program_anime_episodes e
JOIN program_anime_matches m ON m.service_id = e.service_id AND m.start_at = e.start_at AND m.finalized_at IS NOT NULL
LEFT JOIN programs p ON p.service_id = e.service_id AND p.start_at = e.start_at
LEFT JOIN program_archives a ON a.service_id = e.service_id AND a.start_at = e.start_at
WHERE e.source = 'syobocal' AND e.syobocal_tid IS NOT NULL AND e.count_start IS NOT NULL AND e.count_start = e.count_end
  AND (p.name IS NOT NULL OR a.name IS NOT NULL)
  AND NOT EXISTS (
    SELECT 1 FROM program_anime_episodes o WHERE o.service_id = e.service_id AND o.start_at = e.start_at AND o.position <> e.position
  );

-- name: DeleteAnimeTitleAliases :exec
DELETE FROM anime_title_aliases;

-- name: InsertAnimeTitleAliases :exec
INSERT INTO anime_title_aliases (title_key, syobocal_tid, count_offset)
SELECT unnest(@title_keys::text[]), unnest(@syobocal_tids::integer[]), unnest(@count_offsets::double precision[])
ON CONFLICT DO NOTHING;

-- name: ListAnimeTitleAliases :many
-- 作品名 title_key の対応を返す。2 つ以上あれば、どれか決められないので、呼ぶ側は 2 つまで読めばよい。
SELECT syobocal_tid, count_offset FROM anime_title_aliases WHERE title_key = @title_key
ORDER BY syobocal_tid, count_offset LIMIT 2;

-- name: ListUnlinkedProgramTitleEpisodes :many
-- 番組名の解析で結びつけ、TID の付かなかった、番組表と過去の番組の番組のエピソードを返す。
SELECT e.service_id, e.start_at, e.position, e.count_start, e.count_end, coalesce(p.name, a.name)::text AS name
FROM program_anime_episodes e
LEFT JOIN programs p ON p.service_id = e.service_id AND p.start_at = e.start_at
LEFT JOIN program_archives a ON a.service_id = e.service_id AND a.start_at = e.start_at
WHERE e.source = 'title' AND e.syobocal_tid IS NULL AND (p.name IS NOT NULL OR a.name IS NOT NULL)
ORDER BY e.service_id, e.start_at, e.position;

-- name: LinkProgramTitleEpisode :execrows
-- 番組名の解析で結びつけたエピソードに、TID と、ずらした話数を付ける。照合し直しと同時に書き換えないよう、TID がまだないときだけ書く。
UPDATE program_anime_episodes
SET syobocal_tid = @syobocal_tid, count_start = sqlc.narg(count_start), count_end = sqlc.narg(count_end)
WHERE service_id = @service_id AND start_at = @start_at AND position = @position AND source = 'title' AND syobocal_tid IS NULL;

-- name: ListUnlinkedRecordingTitleEpisodes :many
-- 番組名の解析で結びつけ、TID の付かなかった、録画のエピソードを返す。
SELECT e.recording_id, e.position, e.count_start, e.count_end, r.name
FROM recording_anime_episodes e
JOIN recordings r ON r.id = e.recording_id
WHERE e.source = 'title' AND e.syobocal_tid IS NULL
ORDER BY e.recording_id, e.position;

-- name: LinkRecordingTitleEpisode :execrows
UPDATE recording_anime_episodes
SET syobocal_tid = @syobocal_tid, count_start = sqlc.narg(count_start), count_end = sqlc.narg(count_end)
WHERE recording_id = @recording_id AND position = @position AND source = 'title' AND syobocal_tid IS NULL;

-- name: ListProgramRecordingIDs :many
-- 番組 (サービスと開始時刻の組) を録った録画を返す。EPGStation からインポートした録画は、自分で照合するので除く。
-- 時刻予約の録画 (event_id が NULL) は、番組と対応しないので除く。
SELECT r.id FROM recordings r
WHERE r.service_id = @service_id AND r.start_at = @start_at AND r.event_id IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM import_sources s WHERE s.kind = 'recorded' AND s.target_id = r.id);

-- name: DeleteRecordingAnimeEpisodes :exec
DELETE FROM recording_anime_episodes WHERE recording_id = @recording_id;

-- name: UpsertRecordingAnimeMatch :exec
INSERT INTO recording_anime_matches (recording_id, matched_at) VALUES (@recording_id, @now)
ON CONFLICT (recording_id) DO UPDATE SET matched_at = excluded.matched_at;

-- name: CopyProgramAnimeEpisodesToRecording :execrows
-- 番組 (サービスと開始時刻の組) に結びついたエピソードを、録画にコピーする。呼ぶ前に、録画の照合した記録を書き、前にコピーしたエピソードを消す。
INSERT INTO recording_anime_episodes (
  recording_id, position, source, syobocal_tid, syobocal_pid, count_start, count_end, subtitle, is_first, is_last, is_rerun
)
SELECT @recording_id, e.position, e.source, e.syobocal_tid, e.syobocal_pid, e.count_start, e.count_end, e.subtitle, e.is_first, e.is_last, e.is_rerun
FROM program_anime_episodes e
WHERE e.service_id = @service_id AND e.start_at = @start_at;

-- name: ProgramAnimeMatchExists :one
SELECT EXISTS (SELECT 1 FROM program_anime_matches WHERE service_id = @service_id AND start_at = @start_at);

-- name: ProgramAnimeMatchFinalized :one
-- 番組の結びつきを確定させたかを返す。確定させていない結びつきは、後で変わることがある。
SELECT EXISTS (SELECT 1 FROM program_anime_matches WHERE service_id = @service_id AND start_at = @start_at AND finalized_at IS NOT NULL);

-- name: FillRecordingHistoryAnime :exec
-- 録画履歴に TID と話数がなければ、録画の結びつきから埋める。条件は InsertRecordingHistoryFromRecording と同じ。
UPDATE recording_history h SET syobocal_tid = a.syobocal_tid, anime_count = a.count_start
FROM (
  SELECT min(e.syobocal_tid)::integer AS syobocal_tid, min(e.count_start)::double precision AS count_start
  FROM recording_anime_episodes e
  WHERE e.recording_id = @recording_id
  HAVING count(*) = 1 AND min(e.count_start) = min(e.count_end)
) a
WHERE h.recording_id = @recording_id AND h.syobocal_tid IS NULL;

-- name: InsertRecordingAnimeEpisode :exec
INSERT INTO recording_anime_episodes (
  recording_id, position, source, syobocal_tid, syobocal_pid, count_start, count_end, subtitle, is_first, is_last, is_rerun
)
VALUES (
  @recording_id, @position, @source, sqlc.narg(syobocal_tid), sqlc.narg(syobocal_pid),
  sqlc.narg(count_start), sqlc.narg(count_end), sqlc.narg(subtitle), @is_first, @is_last, @is_rerun
);

-- name: ListRecordingAnimeEpisodes :many
SELECT * FROM recording_anime_episodes WHERE recording_id = @recording_id ORDER BY position;

-- name: LibraryAnimeMatchExists :one
-- ライブラリのファイルの放送 (サービスと開始時刻) を照合したかを返す (#2930)。
SELECT EXISTS (SELECT 1 FROM library_anime_matches WHERE service_id = @service_id AND start_at = @start_at);

-- name: UpsertLibraryAnimeMatch :exec
INSERT INTO library_anime_matches (service_id, start_at, matched_at) VALUES (@service_id, @start_at, @now)
ON CONFLICT (service_id, start_at) DO UPDATE SET matched_at = excluded.matched_at;

-- name: DeleteLibraryAnimeEpisodes :exec
DELETE FROM library_anime_episodes WHERE service_id = @service_id AND start_at = @start_at;

-- name: InsertLibraryAnimeEpisode :exec
INSERT INTO library_anime_episodes (
  service_id, start_at, position, source, syobocal_tid, syobocal_pid, count_start, count_end, subtitle, is_first, is_last, is_rerun
)
VALUES (
  @service_id, @start_at, @position, @source, sqlc.narg(syobocal_tid), sqlc.narg(syobocal_pid),
  sqlc.narg(count_start), sqlc.narg(count_end), sqlc.narg(subtitle), @is_first, @is_last, @is_rerun
);

-- name: CopyProgramAnimeEpisodesToLibrary :exec
-- 同じ放送の番組の結びつきを、ライブラリのファイルの放送の結びつきにコピーする (#2930)。番組が番組表と過去の番組から消えても残すためである。
INSERT INTO library_anime_episodes (
  service_id, start_at, position, source, syobocal_tid, syobocal_pid, count_start, count_end, subtitle, is_first, is_last, is_rerun
)
SELECT e.service_id, e.start_at, e.position, e.source, e.syobocal_tid, e.syobocal_pid, e.count_start, e.count_end, e.subtitle,
  e.is_first, e.is_last, e.is_rerun
FROM program_anime_episodes e
WHERE e.service_id = @service_id AND e.start_at = @start_at;

-- name: ListLibraryAnimeEpisodes :many
SELECT * FROM library_anime_episodes WHERE service_id = @service_id AND start_at = @start_at ORDER BY position;

-- name: ListRecordingsToMatch :many
-- まだ照合していない録画を、古い順に max_count 件返す。EPGStation からインポートした録画と、番組を録った Kotatsu の録画が対象 (#1658)。
-- Kotatsu の録画のうち、時刻予約の録画 (event_id が NULL) は、番組と対応しないので返さない。
-- インポートした録画はジャンルを持たないことがあるので、ジャンルのない録画も返す。アニメと特撮でないジャンルを持つ録画は返さない。
SELECT r.id, r.service_id, r.start_at, r.end_at, r.name FROM recordings r
LEFT JOIN recording_anime_matches m ON m.recording_id = r.id
WHERE m.recording_id IS NULL AND r.state <> 'recording'
  AND (r.genres = '[]'::jsonb OR r.genres @> '[{"lv1": 7}]'::jsonb)
  AND (r.event_id IS NOT NULL OR EXISTS (SELECT 1 FROM import_sources s WHERE s.kind = 'recorded' AND s.target_id = r.id))
ORDER BY r.start_at, r.id
LIMIT @max_count;

-- name: GetAnimeImportToken :one
SELECT * FROM anime_import_tokens WHERE id = 1;

-- name: UpsertAnimeImportToken :exec
INSERT INTO anime_import_tokens (id, annict_token_encrypted, updated_at) VALUES (1, @annict_token_encrypted, @now)
ON CONFLICT (id) DO UPDATE SET annict_token_encrypted = EXCLUDED.annict_token_encrypted, updated_at = EXCLUDED.updated_at;

-- name: DeleteAnimeImportToken :execrows
DELETE FROM anime_import_tokens WHERE id = 1;

-- name: GetAnnictWorkSync :one
-- Annict の作品の取り込みの進み具合 (#1223) を返す。まだなければ作る。
INSERT INTO annict_work_sync (id) VALUES (1)
ON CONFLICT (id) DO UPDATE SET id = EXCLUDED.id
RETURNING *;

-- name: UpdateAnnictWorkSync :exec
UPDATE annict_work_sync SET
  seasonal_at = sqlc.narg(seasonal_at)::timestamptz, full_cursor = sqlc.narg(full_cursor)::text,
  full_completed_at = sqlc.narg(full_completed_at)::timestamptz
WHERE id = 1;

-- name: UpsertAnnictWorks :exec
-- Annict から取り込んだ作品を書く (#1223)。MyAnimeList の ID が変われば、AniList の ID を引き直す。
-- 配列は NULL を持てないので、対応のない ID は 0 で渡す。
INSERT INTO annict_works (annict_id, syobocal_tid, mal_anime_id, anilist_id, anilist_checked_at, fetched_at)
SELECT t.annict_id, NULLIF(t.syobocal_tid, 0), NULLIF(t.mal_anime_id, 0), NULL, NULL, @now
FROM (
  SELECT unnest(@annict_ids::integer[]) AS annict_id, unnest(@syobocal_tids::integer[]) AS syobocal_tid,
    unnest(@mal_anime_ids::integer[]) AS mal_anime_id
) AS t
ON CONFLICT (annict_id) DO UPDATE SET
  syobocal_tid = EXCLUDED.syobocal_tid, fetched_at = EXCLUDED.fetched_at,
  anilist_id = CASE WHEN annict_works.mal_anime_id IS DISTINCT FROM EXCLUDED.mal_anime_id THEN NULL ELSE annict_works.anilist_id END,
  anilist_checked_at = CASE WHEN annict_works.mal_anime_id IS DISTINCT FROM EXCLUDED.mal_anime_id THEN NULL ELSE annict_works.anilist_checked_at END,
  mal_anime_id = EXCLUDED.mal_anime_id;

-- name: ListAnnictWorksToResolve :many
-- AniList の ID を取得する (#1223) 作品を返す。一度も取得していない作品を先に、取得してから checked_before より前の作品を取得し直す。
-- TID のない作品は、対応を作れないので引かない。
SELECT annict_id, mal_anime_id::integer AS mal_anime_id FROM annict_works
WHERE mal_anime_id IS NOT NULL AND syobocal_tid IS NOT NULL AND (anilist_checked_at IS NULL OR anilist_checked_at < @checked_before::timestamptz)
ORDER BY anilist_checked_at NULLS FIRST, annict_id
LIMIT @max_count;

-- name: UpdateAnnictWorksAniList :exec
-- 作品 annict_ids[i] の AniList の ID を anilist_ids[i] にする。見つからなかった作品は 0 で渡す。
UPDATE annict_works w SET anilist_id = NULLIF(t.anilist_id, 0), anilist_checked_at = @now::timestamptz
FROM (SELECT unnest(@annict_ids::integer[]) AS annict_id, unnest(@anilist_ids::integer[]) AS anilist_id) AS t
WHERE w.annict_id = t.annict_id;

-- name: InsertAnnictAnimeWorks :execrows
-- Annict から取り込んだ作品から、作品 ID の対応 (anime_works の annict) を作る (#1223)。前に作った行は、先に DeleteAnimeWorks で消す。
-- TID のない作品は使わない。1 つの TID に複数の作品が対応すれば、Annict の作品 ID の順に並べる。
INSERT INTO anime_works (source, syobocal_tid, position, annict_work_id, anilist_id, mal_id)
SELECT 'annict', w.syobocal_tid, (row_number() OVER (PARTITION BY w.syobocal_tid ORDER BY w.annict_id) - 1)::smallint,
  w.annict_id, w.anilist_id, w.mal_anime_id
FROM annict_works w
WHERE w.syobocal_tid IS NOT NULL;

-- name: ListTitlesForBroadcastLookup :many
-- ほかの放送を取得する TID を、取得していないものから順に返す。録画を終えてすぐの間は、後から放送されることがあるので、取得し直す。
SELECT e.syobocal_tid::integer AS tid
FROM recording_anime_episodes e
JOIN recordings r ON r.id = e.recording_id
LEFT JOIN anime_title_broadcast_lookups l ON l.tid = e.syobocal_tid
WHERE e.syobocal_tid IS NOT NULL AND r.recorded_until IS NOT NULL
  AND (l.tid IS NULL OR (l.fetched_at < @fetched_before AND r.recorded_until > @recorded_since::timestamptz))
GROUP BY e.syobocal_tid, l.fetched_at
ORDER BY l.fetched_at NULLS FIRST, e.syobocal_tid
LIMIT @max_titles;

-- name: DeleteAnimeEpisodeBroadcasts :exec
DELETE FROM anime_episode_broadcasts WHERE tid = @tid;

-- name: InsertAnimeEpisodeBroadcast :exec
INSERT INTO anime_episode_broadcasts (pid, tid, channel_id, start_at, end_at, offset_seconds, episode_count)
VALUES (@pid, @tid, @channel_id, @start_at, @end_at, @offset_seconds, @episode_count);

-- name: UpsertAnimeTitleBroadcastLookup :exec
INSERT INTO anime_title_broadcast_lookups (tid, fetched_at) VALUES (@tid, @now)
ON CONFLICT (tid) DO UPDATE SET fetched_at = excluded.fetched_at;

-- name: ListRecordingEpisodesForBroadcasts :many
-- 録画に結びついたエピソード (#1361)。TID と話数のないエピソードも返す。呼ぶ側で、1 話だけの録画に絞る。
SELECT syobocal_tid, count_start, count_end FROM recording_anime_episodes
WHERE recording_id = @recording_id ORDER BY position;

-- name: ListOtherAnimeBroadcasts :many
-- 同じエピソードの、放送が終わった放送を、実況のチャンネルがあるものだけ、古い順に返す (#1361)。
SELECT b.pid, b.start_at, b.end_at, j.jikkyo_channel_id::integer AS jikkyo_channel_id
FROM anime_episode_broadcasts b
JOIN (
  SELECT DISTINCT syobocal_channel_id, jikkyo_channel_id FROM anime_channel_definitions
  WHERE syobocal_channel_id IS NOT NULL AND jikkyo_channel_id IS NOT NULL
) j ON j.syobocal_channel_id = b.channel_id
WHERE b.tid = @tid AND b.episode_count = @episode_count
  AND b.end_at <= @now
ORDER BY b.start_at, b.pid, j.jikkyo_channel_id;

-- name: ListRecordingsForNicolog :many
-- NICOLOG のファイルを探す録画 (#1363)。1 話だけに結びつき、CM の区間のある録画を対象にする。見つからなかった録画は、終えて間もない間だけ確認し直す。
SELECT r.id, t.title, e.count_start::double precision AS episode_count
FROM recordings r
JOIN recording_anime_episodes e ON e.recording_id = r.id
JOIN syobocal_titles t ON t.tid = e.syobocal_tid
LEFT JOIN recording_nicolog_files f ON f.recording_id = r.id
WHERE r.recorded_until IS NOT NULL AND e.count_start = e.count_end
  AND (SELECT count(*) FROM recording_anime_episodes o WHERE o.recording_id = r.id) = 1
  AND EXISTS (SELECT 1 FROM recording_cm_sections c WHERE c.recording_id = r.id)
  AND (f.recording_id IS NULL OR (f.path IS NULL AND f.checked_at < @checked_before AND r.recorded_until > @recorded_since::timestamptz))
ORDER BY r.recorded_until DESC
LIMIT @max_recordings;

-- name: UpsertRecordingNicologFile :exec
INSERT INTO recording_nicolog_files (recording_id, path, checked_at) VALUES (@recording_id, sqlc.narg(path), @now)
ON CONFLICT (recording_id) DO UPDATE SET path = excluded.path, checked_at = excluded.checked_at;

-- name: GetRecordingNicologPath :one
SELECT path FROM recording_nicolog_files WHERE recording_id = @recording_id AND path IS NOT NULL;

-- name: ListSyobocalTitleKeys :many
-- しょぼいカレンダーのタイトルとキーを、TID が after より後のものから TID の順に max_count 件返す (#2041)。kotatsu migrate がキーを作り直すのに使う。
SELECT tid, title, title_key FROM syobocal_titles
WHERE tid > @after::integer
ORDER BY tid
LIMIT @max_count;

-- name: SetSyobocalTitleKey :batchexec
-- しょぼいカレンダーのタイトルのキーを書く (#2041)。
UPDATE syobocal_titles SET title_key = @title_key WHERE tid = @tid;
