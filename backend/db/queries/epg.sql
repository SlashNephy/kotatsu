-- name: EnsureChannelType :exec
-- 種別が無ければ既定値で足す。管理者が変えた表示名と並び順は上書きしない。
-- 並び順の既定値の無い種別 (sort_order が NULL) は、既定値のある種別より後ろに、100 から足した順に 10 ずつ並べる。
-- 上限は、管理者が選べる並び順の上限 (settings.maxSortOrder) と同じ 10000。
INSERT INTO channel_types (type, display_name, sort_order)
SELECT @type, @display_name, COALESCE(
  sqlc.narg(sort_order)::integer,
  LEAST(10000, COALESCE((SELECT MAX(sort_order) FROM channel_types WHERE sort_order >= 100) + 10, 100))
)
ON CONFLICT (type) DO NOTHING;

-- name: ListServices :many
SELECT id, network_id, sid, name, service_type, channel_type, channel, remote_control_key_id, logo_id
FROM services
ORDER BY id;

-- name: UpdateServicesPresence :execrows
-- 上流のサービスの一覧 (present) と照合し、上流に無いサービスに、無いと気づいた時刻を書き、戻ってきたサービスの時刻を消す (#1973)。
-- 前から無いサービスの時刻は、初めて気づいた時刻のまま残す。変わった行の数を返す。
UPDATE services
SET gone_at = CASE WHEN id = ANY(@present::bigint[]) THEN NULL ELSE @now::timestamptz END
WHERE (id = ANY(@present::bigint[])) = (gone_at IS NOT NULL);

-- name: UpsertService :exec
-- 上流から来る項目だけを更新する。非表示のマークと並び順の上書きは、管理者のものなので触らない。
INSERT INTO services (
  id, network_id, sid, name, name_normalized, service_type, channel_type, channel,
  remote_control_key_id, logo_id, created_at, updated_at
)
VALUES (
  @id, @network_id, @sid, @name, @name_normalized, @service_type, @channel_type, @channel,
  @remote_control_key_id, @logo_id, @now, @now
)
ON CONFLICT (id) DO UPDATE SET
  network_id = excluded.network_id,
  sid = excluded.sid,
  name = excluded.name,
  name_normalized = excluded.name_normalized,
  service_type = excluded.service_type,
  channel_type = excluded.channel_type,
  channel = excluded.channel,
  remote_control_key_id = excluded.remote_control_key_id,
  logo_id = excluded.logo_id,
  updated_at = excluded.updated_at;

-- name: ListPrograms :many
-- vanished は、放送中に上流から消え、消えた時刻 (vanished_at) を残した番組かどうか (設計書 3.3)。
SELECT service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
  extended, genres, related_items, audios, video_resolution, series_episode, series_repeat, (vanished_at IS NOT NULL)::boolean AS vanished
FROM programs
ORDER BY service_id, event_id;

-- name: ListProgramsOfService :many
-- ListPrograms と同じカラムを返す。
SELECT service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free, name, description,
  extended, genres, related_items, audios, video_resolution, series_episode, series_repeat, (vanished_at IS NOT NULL)::boolean AS vanished
FROM programs
WHERE service_id = @service_id
ORDER BY event_id;

-- name: ListProgramRelatedItems :many
-- イベント共有を補うときに、照合していないサービスの番組の関連を読む。
SELECT p.service_id, p.event_id, p.related_items
FROM programs AS p
JOIN (SELECT unnest(@service_ids::bigint[]) AS service_id, unnest(@event_ids::bigint[]) AS event_id) AS wanted
  ON p.service_id = wanted.service_id AND p.event_id = wanted.event_id;

-- name: UpsertPrograms :batchexec
INSERT INTO programs (
  service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free,
  name, description, name_normalized, description_normalized, extended_normalized, extended, genres, related_items, audios,
  video_resolution, series_episode, series_repeat, series, episode_number, search_grams, created_at, updated_at
)
VALUES (
  @service_id, @event_id, @mirakurun_id, @start_at, @end_at, @end_undecided, @is_free,
  @name, @description, @name_normalized, @description_normalized, @extended_normalized, @extended, @genres, @related_items, @audios,
  sqlc.narg(video_resolution), sqlc.narg(series_episode), sqlc.narg(series_repeat), @series::text, sqlc.narg(episode_number)::integer,
  sqlc.narg(search_grams)::text[], @now, @now
)
ON CONFLICT (service_id, event_id) DO UPDATE SET
  mirakurun_id = excluded.mirakurun_id,
  start_at = excluded.start_at,
  end_at = excluded.end_at,
  end_undecided = excluded.end_undecided,
  is_free = excluded.is_free,
  name = excluded.name,
  description = excluded.description,
  name_normalized = excluded.name_normalized,
  description_normalized = excluded.description_normalized,
  extended_normalized = excluded.extended_normalized,
  extended = excluded.extended,
  genres = excluded.genres,
  related_items = excluded.related_items,
  audios = excluded.audios,
  video_resolution = excluded.video_resolution,
  series_episode = excluded.series_episode,
  series_repeat = excluded.series_repeat,
  series = excluded.series,
  episode_number = excluded.episode_number,
  -- 番組名、概要、詳細が変わらない番組は、gram を NULL で送り、今の gram を残す (#966)。同じ配列を書き直すと、GIN のインデックスも書き直すからである。
  search_grams = COALESCE(excluded.search_grams, programs.search_grams),
  -- 上流から消えた番組が戻ったら、消えた時刻を消す。
  vanished_at = NULL,
  updated_at = excluded.updated_at;

-- name: ListProgramsWithoutSeries :many
-- シリーズ名と話数のカラム (#1564) を埋めていない番組を返す。カラムを足す前に書いた番組と、カラムを知らない古いバイナリが書いた番組。
SELECT service_id, event_id, name, description_normalized, extended_normalized, series_episode
FROM programs
WHERE series IS NULL
ORDER BY service_id, event_id
LIMIT @batch_size::integer;

-- name: SetProgramSeries :batchexec
-- 番組の、番組名から読んだシリーズ名と話数 (#1564) を書く。ほかのカラムと更新日時は変えない。
UPDATE programs SET series = @series::text, episode_number = sqlc.narg(episode_number)::integer
WHERE service_id = @service_id AND event_id = @event_id;

-- name: ListProgramsWithoutSearchGrams :many
-- 番組の検索の gram のカラム (#966) を埋めていない番組を返す。カラムを足す前に書いた番組と、カラムを知らない古いバイナリが書いた番組。
SELECT service_id, event_id, name_normalized, description_normalized, extended_normalized, extended
FROM programs
WHERE search_grams IS NULL
ORDER BY service_id, event_id
LIMIT @batch_size::integer;

-- name: SetProgramSearchGrams :batchexec
-- 番組の検索の gram (#966) を書く。ほかのカラムと更新日時は変えない。
UPDATE programs SET search_grams = @search_grams::text[]
WHERE service_id = @service_id AND event_id = @event_id;

-- name: ListProgramArchivesWithoutSearchGrams :many
-- 番組の検索の gram のカラム (#966) を埋めていないアーカイブを返す。カラムを足す前に移した番組。
SELECT service_id, event_id, start_at, name_normalized, description_normalized, extended_normalized, extended
FROM program_archives
WHERE search_grams IS NULL
ORDER BY service_id, event_id, start_at
LIMIT @batch_size::integer;

-- name: SetProgramArchiveSearchGrams :batchexec
-- アーカイブの番組の検索の gram (#966) を書く。ほかのカラムは変えない。
UPDATE program_archives SET search_grams = @search_grams::text[]
WHERE service_id = @service_id AND event_id = @event_id AND start_at = @start_at;

-- name: DeletePrograms :batchexec
-- 放送が始まった番組は、アーカイブに移すまで残す (設計書 3.3、3.4)。
DELETE FROM programs WHERE service_id = @service_id AND event_id = @event_id AND start_at > @now;

-- name: DeleteNotBroadcastPrograms :many
-- 放送が始まった後に上流から消え、放送されなかったとみなした番組を消し、消した番組を返す (設計書 3.3、#2910)。
-- 予約か録画のある番組は消さない。予約の追従、録画、イベントリレーへの追従は番組の行を読むので、EndVanishedPrograms で終わらせる。
DELETE FROM programs p
USING (SELECT unnest(@service_ids::bigint[]) AS service_id, unnest(@event_ids::bigint[]) AS event_id) v
WHERE p.service_id = v.service_id AND p.event_id = v.event_id AND p.start_at <= @now
  AND NOT EXISTS (SELECT 1 FROM reservations r WHERE r.service_id = p.service_id AND r.event_id = p.event_id)
  AND NOT EXISTS (
    SELECT 1 FROM recordings rec
    WHERE rec.service_id = p.service_id AND (rec.event_id = p.event_id OR rec.aired_event_id = p.event_id)
  )
RETURNING p.service_id, p.event_id;

-- name: MarkVanishedPrograms :batchexec
-- 放送されなかったとみなしたが、予約か録画があって消さなかった、放送の終わった番組に、消えた時刻 (vanished_at) を残す (設計書 3.3、#2910)。
-- 終わりは変えない。消えた時刻と終わりが違うので、予約の追従と録画は、今までどおり番組表にある番組として読む。
-- 照合は、消えた時刻を残した番組を、後に始まる番組が放送されたかの判断に使わない。
UPDATE programs SET vanished_at = @now::timestamptz, updated_at = @now::timestamptz
WHERE service_id = @service_id AND event_id = @event_id AND vanished_at IS NULL AND NOT end_undecided AND end_at <= @now::timestamptz;

-- name: EndVanishedPrograms :batchexec
-- 放送中の番組を上流が消したら、終わったものとする (設計書 3.3)。
-- 上流は、終了時刻が未定の番組が終わったことを、終了時刻を決めずに番組表から消して表す (ARIB TR-B14、#2607)。その番組の終わり (@end_at) は、上流の番組から推し量る (#2910)。
-- 終了時刻の決まった番組は、局が番組表を組み直したとき (別の番組への差し替えや、別の時刻への移動) に消す。その番組は消えたと分かった時刻 (@now、@end_at と同じ) に終わらせ、
-- 消えた時刻 (vanished_at) を残し、予約の追従が予約の終わりを縮めないようにする。
-- 放送が終わった番組は、アーカイブへ移すまでそのまま残す。
UPDATE programs SET end_at = @end_at, end_undecided = false, vanished_at = CASE WHEN end_undecided THEN NULL ELSE @now END, updated_at = @now
WHERE service_id = @service_id AND event_id = @event_id AND start_at <= @now AND (end_undecided OR end_at > @now);

-- name: InsertEPGChange :exec
INSERT INTO epg_changes (version, service_id, start_at, end_at, created_at)
VALUES (@version, @service_id, @start_at, @end_at, @created_at);

-- name: PruneEPGChanges :execrows
DELETE FROM epg_changes WHERE created_at < @before;

-- name: ListEPGChangesSince :many
SELECT version, service_id, start_at, end_at FROM epg_changes WHERE version > @version ORDER BY version, service_id;

-- name: ServiceExists :one
SELECT EXISTS (SELECT 1 FROM services WHERE id = @id);

-- name: ArchivePrograms :execrows
-- 放送の終わりが before より前の番組を、最大 batch_size 件だけ program_archives へ移す。
-- 終了時刻が未定の番組は、開始時刻が before より前なら移す。猶予 (既定 24 時間) より長い番組は無いからである。
WITH moved AS (
  DELETE FROM programs
  WHERE (service_id, event_id) IN (
    SELECT p.service_id, p.event_id FROM programs p
    WHERE (NOT p.end_undecided AND p.end_at <= @before) OR (p.end_undecided AND p.start_at <= @before)
    ORDER BY p.end_at
    LIMIT @batch_size::integer
  )
  RETURNING *
)
INSERT INTO program_archives (
  service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free,
  name, description, name_normalized, description_normalized, extended_normalized, extended, genres, related_items, audios,
  video_resolution, series_episode, series_repeat, search_grams, created_at, updated_at, archived_at
)
SELECT
  service_id, event_id, mirakurun_id, start_at, end_at, end_undecided, is_free,
  name, description, name_normalized, description_normalized, extended_normalized, extended, genres, related_items, audios,
  video_resolution, series_episode, series_repeat, search_grams, created_at, updated_at, @now
FROM moved
-- 同じ番組を移し直すことは通常ないが、移した後に上流から同じ番組が届き、また移すときは新しい内容で上書きする。
ON CONFLICT (service_id, event_id, start_at) DO UPDATE SET
  mirakurun_id = excluded.mirakurun_id,
  end_at = excluded.end_at,
  end_undecided = excluded.end_undecided,
  is_free = excluded.is_free,
  name = excluded.name,
  description = excluded.description,
  name_normalized = excluded.name_normalized,
  description_normalized = excluded.description_normalized,
  extended_normalized = excluded.extended_normalized,
  extended = excluded.extended,
  genres = excluded.genres,
  related_items = excluded.related_items,
  audios = excluded.audios,
  video_resolution = excluded.video_resolution,
  series_episode = excluded.series_episode,
  series_repeat = excluded.series_repeat,
  search_grams = excluded.search_grams,
  updated_at = excluded.updated_at,
  archived_at = excluded.archived_at;

-- name: PruneProgramArchives :execrows
-- 放送の終わりが before より前のアーカイブを、最大 batch_size 件だけ消す。一度に大量の行をロックしないよう、少しずつ消す。
DELETE FROM program_archives
WHERE (service_id, event_id, start_at) IN (
  SELECT a.service_id, a.event_id, a.start_at FROM program_archives a
  WHERE a.end_at < @before
  ORDER BY a.end_at
  LIMIT @batch_size::integer
);

-- name: ListServiceProgramNamesLike :many
-- サービスの番組表の番組のうち、正規化した番組名が pattern (LIKE のパターン) に当たるものの、正規化した番組名 (#2041)。
-- 番組からルールを作るとき、同じ作品のほかのエピソードを探して、エピソードごとに変わるサブタイトルをキーワードから除くのに使う。event_id の番組は除く。
SELECT name_normalized FROM programs
WHERE service_id = @service_id AND event_id <> @event_id AND name_normalized LIKE @pattern
ORDER BY start_at
LIMIT 200;
