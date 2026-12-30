-- name: ListCancelledBroadcasts :many
-- 人が無効にした番組の予約のうち、まだ終わっていない、番組名のあるものの放送 (#1504、設計書 4.3)。
-- 照合で、同じ放送が別のイベント ID で送り直されても、予約し直さないために使う。
-- 録り始めに同じエピソードと分かって Kotatsu が無効にした予約 (#1500) も、同じ放送をもう一度予約しないよう、人が無効にしたものと同じに扱う。
SELECT r.service_id, r.event_id, r.name, r.start_at, s.channel_type, s.channel
FROM reservations r
JOIN services s ON s.id = r.service_id
WHERE NOT r.enabled AND r.event_id IS NOT NULL AND r.end_at > @now AND r.name <> ''
ORDER BY r.service_id, r.event_id;

-- name: ListLatestRecordingHistory :many
-- 番組名のキーごと、サービスごとの、最後に録画した番組の終了時刻。
SELECT title_key, service_id, max(end_at)::timestamptz AS last_end_at
FROM recording_history
WHERE title_key = ANY(@title_keys::text[])
GROUP BY title_key, service_id;

-- name: ListProgramAnimeEpisodesForBundling :many
-- 局をまたいで同じエピソードをまとめる (#1498) 番組のうち、1 つのエピソードに結びついたものの、しょぼいカレンダーの TID と話数 (設計書 3.8)。
-- 2 話連続の放送のように、複数のエピソードに結びついた番組は返さない。
SELECT e.service_id, e.start_at, min(e.syobocal_tid)::integer AS syobocal_tid, min(e.count_start)::double precision AS count
FROM program_anime_episodes e
WHERE (e.service_id, e.start_at) IN (SELECT unnest(@service_ids::bigint[]), unnest(@start_ats::timestamptz[]))
GROUP BY e.service_id, e.start_at
HAVING count(*) = 1 AND min(e.syobocal_tid) IS NOT NULL AND min(e.count_start) IS NOT NULL AND min(e.count_start) = min(e.count_end);

-- name: ListConflictingReservedPrograms :many
-- 割り当ての結果が競合の、これから放送する番組の予約 (設計書 4.5)。同じエピソードをまとめるときに、録れない見込みの放送として扱う (#1498)。
SELECT service_id, event_id::bigint AS event_id
FROM reservations
WHERE assignment_state = 'conflict' AND event_id IS NOT NULL AND start_at > @now;

-- name: ListRecordedEpisodes :many
-- 局をまたいで同じエピソードをまとめる (#1498) ときの「録画済みのエピソード」。録画履歴のうち、@since より後に始まった録画と、
-- ほかの録画ソフトからインポートしたもの (期間で切らない)、それに録画中の録画。
-- 録画履歴は、正常に終了し、ドロップが閾値以下の録画だけを持つ (設計書 4.4)。消した録画も、履歴は残る。
-- 同じエピソードの録画が複数あれば、照合は最初に一致したものを取得するので、終わりが新しい順に決まった順で返す (#1985)。
-- recording_id は、スキップの理由から録った録画を開くのに使う (#2559)。録画を消した履歴と、インポートした履歴では NULL。
SELECT h.service_id, h.name, h.description, h.series_episode, h.syobocal_tid, h.anime_count, h.start_at, h.end_at, h.recording_id
FROM recording_history h
WHERE h.imported OR h.start_at >= @since
UNION ALL
SELECT rec.service_id, rec.name, rec.description, p.series_episode, a.syobocal_tid, a.count_start AS anime_count, rec.start_at, rec.end_at, rec.id AS recording_id
FROM recordings rec
LEFT JOIN programs p ON p.service_id = rec.service_id AND p.event_id = rec.event_id
LEFT JOIN LATERAL (
  SELECT min(e.syobocal_tid)::integer AS syobocal_tid, min(e.count_start)::double precision AS count_start
  FROM recording_anime_episodes e
  WHERE e.recording_id = rec.id
  HAVING count(*) = 1 AND min(e.count_start) = min(e.count_end)
) a ON true
WHERE rec.state = 'recording'
ORDER BY end_at DESC, service_id, name, description;

-- name: ListRecordedEpisodesBySeries :many
-- 前のエピソードを録らない (#1499) ときの「録画済みのエピソード」。録画履歴のうち、シリーズ名が @series のどれかのものの全部 (期間で切らない) と、録画中の録画。
-- 録画履歴は、正常に終了し、ドロップが閾値以下の録画だけを持つ (設計書 4.4) ので、失敗した録画は含まない。消した録画も、履歴は残る。
-- インポートした履歴も、録画履歴に入っている。シリーズ名は Go で読み直して比較するので、ここでは候補を絞るだけに使う。
-- シリーズ名がまだ埋まっていない (カラムを知らない古いバイナリが書いた) 履歴は、読み落とさないよう、すべて返す。
SELECT h.service_id, h.name, h.description, h.series_episode, h.start_at
FROM recording_history h
WHERE h.series = ANY(@series::text[]) OR h.series IS NULL
UNION ALL
SELECT rec.service_id, rec.name, rec.description, p.series_episode, rec.start_at
FROM recordings rec
LEFT JOIN programs p ON p.service_id = rec.service_id AND p.event_id = rec.event_id
WHERE rec.state = 'recording';

-- name: ListReservedEpisodes :many
-- 前のエピソードを録らない (#1499) ときの「予約してあるエピソード」。録画しない状態 (無効) でも競合でもなく、まだ録り始めておらず、
-- 終わりが @now より後の予約。手動予約とリレー予約も含む。エピソードは、番組名と概要と、番組のシリーズの記述子の話数から読み取る。
-- 同じ照合で消えるルール予約を照合の側で除くので、番組も返す (#1724)。
SELECT r.service_id, r.name, r.description, p.series_episode, r.start_at, r.event_id
FROM reservations r
LEFT JOIN programs p ON p.service_id = r.service_id AND p.event_id = r.event_id
WHERE r.enabled AND r.assignment_state <> 'conflict' AND r.end_at > @now
  AND NOT EXISTS (SELECT 1 FROM recordings rec WHERE rec.reservation_id = r.id);

-- name: ListFutureProgramReservations :many
-- 放送が始まっていない、番組を指定した予約 (番組予約とルール予約)。照合の対象の番組 (rule パッケージの listMatchableProgramsSQL) とそろえる。
-- 録画は開始マージンとチューニングの時間だけ前に始まるので、録画中かどうか (recording) も返す。録画中の予約は、照合で消さない (設計書 4.3)。
-- 番組が EPG にあり、終了時刻が決まっているか (decided) も返す。終了時刻が未定になったのは延長などの一時的なことなので、
-- ルールに一致しなくなったとはみなさない (#518)。
-- 番組が EPG にあるか (listed) も返す。EPG から消えた番組の予約は、同じ枠にルールに一致する別の番組が出ていれば、差し替えられたとみなして消す (#1875)。
-- そうでなければ、予約に残した番組の情報 (番組名、概要、詳細、ジャンル) とサービスのチャンネル種別で、ルールに照合し直す。
-- 差し替え先の予約に引き継ぐ、予約ごとの設定 (settings) と物理チャンネル (channel) も返す (#3318)。
-- 番組の放送が始まった予約は、予約の開始が今より後でも返さない。番組の開始が今より前に繰り上がると、予約の追従が予約の開始を
-- 書き換えるまで、照合の対象の番組からは外れるのに予約は残り、一致しなくなったとして消したり、ルールとの関係を外したりする (#2301)。
SELECT r.id, r.kind, r.service_id, r.event_id, r.start_at, r.end_at, r.enabled, r.follow_event_relay,
  r.name, r.description, r.extended, r.genres, r.settings, s.channel_type, s.channel,
  EXISTS (SELECT 1 FROM recordings rec WHERE rec.reservation_id = r.id AND rec.state = 'recording') AS recording,
  EXISTS (SELECT 1 FROM programs p WHERE p.service_id = r.service_id AND p.event_id = r.event_id) AS listed,
  EXISTS (SELECT 1 FROM programs p WHERE p.service_id = r.service_id AND p.event_id = r.event_id AND NOT p.end_undecided) AS decided
FROM reservations r
JOIN services s ON s.id = r.service_id
WHERE r.event_id IS NOT NULL AND r.start_at > @now
  AND NOT EXISTS (SELECT 1 FROM programs p WHERE p.service_id = r.service_id AND p.event_id = r.event_id AND p.start_at <= @now)
ORDER BY r.id;

-- name: ListFutureReservationRules :many
-- ListFutureProgramReservations の予約と、結び付いたルール。同じ予約を返すよう、条件をそろえる。
SELECT rr.reservation_id, rr.rule_id
FROM reservation_rules rr
JOIN reservations r ON r.id = rr.reservation_id
WHERE r.event_id IS NOT NULL AND r.start_at > @now
  AND NOT EXISTS (SELECT 1 FROM programs p WHERE p.service_id = r.service_id AND p.event_id = r.event_id AND p.start_at <= @now);

-- name: ListUnlistedManualProgramReservations :many
-- 番組が EPG から消えた、有効な手動予約とリレー予約のうち、終わっていないもの。録画中のものも含める (#1903、#2717)。
-- 手動予約とリレー予約は、番組を見失っても予定の終わりまで録るので、録り始めた後もその枠に収まる差し替え先をルールで予約しない。
-- 放送中に上流から消え、消えた時刻で終わらせた番組 (vanished_at、設計書 3.3) も、EPG から消えたものとする。
SELECT r.service_id, r.start_at, r.end_at
FROM reservations r
WHERE r.kind = 'program' AND r.enabled AND r.event_id IS NOT NULL AND r.end_at > @now
  AND NOT EXISTS (
    SELECT 1 FROM programs p WHERE p.service_id = r.service_id AND p.event_id = r.event_id
      AND NOT (p.vanished_at IS NOT NULL AND p.end_at = p.vanished_at)
  );

-- name: InsertReservationRule :exec
INSERT INTO reservation_rules (reservation_id, rule_id) VALUES (@reservation_id, @rule_id)
ON CONFLICT DO NOTHING;

-- name: DeleteReservationRule :exec
DELETE FROM reservation_rules WHERE reservation_id = @reservation_id AND rule_id = @rule_id;

-- name: InheritReservationSettings :exec
-- 差し替え先の番組のルール予約に、前の予約の設定を引き継ぐ (#3318)。人が先に設定を付けた予約と、手動の予約は変えない。
UPDATE reservations SET settings = @settings, updated_at = @now WHERE id = @id AND kind = 'rule' AND settings = '{}';

-- name: SetReservationFollowEventRelay :exec
UPDATE reservations SET follow_event_relay = @follow_event_relay, updated_at = @now WHERE id = @id;
