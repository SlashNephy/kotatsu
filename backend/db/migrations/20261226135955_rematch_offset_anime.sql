-- +goose Up
-- しょぼいカレンダーの StTime には StOffset が入っているのに、重ねて足して照合していた。繰り下げや繰り上げの放送は、前後の別の作品に
-- 結びつくか、どの作品にも結びつかなかった。そのように結びつけた番組と録画を、照合し直す対象に戻す。
-- 放送時間が分かるのは、録画に結びついた作品の放送 (anime_episode_broadcasts) だけなので、それで見分けられるものだけを戻す。

-- 録画履歴の、誤って結びついたエピソード。重複の回避が別のエピソードを録画済みとみなさないよう、空にする。
-- 録画を照合し直したときに、nekonote が埋める。
UPDATE "recording_history" h SET "syobocal_tid" = NULL, "anime_count" = NULL
FROM "recordings" r
JOIN "recording_anime_episodes" e ON e."recording_id" = r."id"
JOIN "anime_episode_broadcasts" b ON b."pid" = e."syobocal_pid" AND b."offset_seconds" <> 0
WHERE h."recording_id" = r."id"
  AND (least(r."end_at", b."end_at") - greatest(r."start_at", b."start_at")) * 2 < least(r."end_at" - r."start_at", b."end_at" - b."start_at");

-- 番組は、未確定に戻す。nekonote が照合し直し、番組を録った録画にもコピーする。
UPDATE "program_anime_matches" m SET "finalized_at" = NULL
FROM (
  SELECT "service_id", "event_id", "start_at", "end_at" FROM "programs"
  UNION ALL
  SELECT "service_id", "event_id", "start_at", "end_at" FROM "program_archives"
) p
WHERE m."finalized_at" IS NOT NULL AND p."service_id" = m."service_id" AND p."event_id" = m."event_id" AND p."start_at" = m."start_at"
  AND (
    EXISTS (
      SELECT 1 FROM "program_anime_episodes" e
      JOIN "anime_episode_broadcasts" b ON b."pid" = e."syobocal_pid" AND b."offset_seconds" <> 0
      WHERE e."service_id" = m."service_id" AND e."start_at" = m."start_at"
        AND (least(p."end_at", b."end_at") - greatest(p."start_at", b."start_at")) * 2 < least(p."end_at" - p."start_at", b."end_at" - b."start_at")
    )
    OR (
      NOT EXISTS (
        SELECT 1 FROM "program_anime_episodes" e
        WHERE e."service_id" = m."service_id" AND e."start_at" = m."start_at" AND e."syobocal_pid" IS NOT NULL
      )
      AND EXISTS (SELECT 1 FROM "anime_episode_broadcasts" b WHERE b."offset_seconds" <> 0 AND b."start_at" = m."start_at")
    )
  );

-- 番組の結びつきがない録画と、番組の結びつきを反映しないインポートした録画は、照合した記録を消す。nekonote が、まだ照合していない録画として照合し直す。
DELETE FROM "recording_anime_matches" m
USING "recordings" r
WHERE r."id" = m."recording_id"
  AND (
    NOT EXISTS (SELECT 1 FROM "program_anime_matches" p WHERE p."service_id" = r."service_id" AND p."start_at" = r."start_at")
    OR EXISTS (SELECT 1 FROM "import_sources" s WHERE s."kind" = 'recorded' AND s."target_id" = r."id")
  )
  AND (
    EXISTS (
      SELECT 1 FROM "recording_anime_episodes" e
      JOIN "anime_episode_broadcasts" b ON b."pid" = e."syobocal_pid" AND b."offset_seconds" <> 0
      WHERE e."recording_id" = r."id"
        AND (least(r."end_at", b."end_at") - greatest(r."start_at", b."start_at")) * 2 < least(r."end_at" - r."start_at", b."end_at" - b."start_at")
    )
    OR (
      NOT EXISTS (SELECT 1 FROM "recording_anime_episodes" e WHERE e."recording_id" = r."id" AND e."syobocal_pid" IS NOT NULL)
      AND EXISTS (SELECT 1 FROM "anime_episode_broadcasts" b WHERE b."offset_seconds" <> 0 AND b."start_at" = r."start_at")
    )
  );

-- ライブラリのファイルの放送も、照合した記録を消す。次にファイルを見たときに照合し直す。終わりの時刻は持たないので、放送と同じ長さとみなす。
DELETE FROM "library_anime_matches" m
WHERE EXISTS (
    SELECT 1 FROM "library_anime_episodes" e
    JOIN "anime_episode_broadcasts" b ON b."pid" = e."syobocal_pid" AND b."offset_seconds" <> 0
    WHERE e."service_id" = m."service_id" AND e."start_at" = m."start_at"
      AND greatest(b."start_at" - m."start_at", m."start_at" - b."start_at") * 2 > b."end_at" - b."start_at"
  )
  OR (
    NOT EXISTS (
      SELECT 1 FROM "library_anime_episodes" e
      WHERE e."service_id" = m."service_id" AND e."start_at" = m."start_at" AND e."syobocal_pid" IS NOT NULL
    )
    AND EXISTS (SELECT 1 FROM "anime_episode_broadcasts" b WHERE b."offset_seconds" <> 0 AND b."start_at" = m."start_at")
  );

-- 放送時間データを消した後も残っている問い合わせの記録を消し、照合し直すときに引き直させる。
DELETE FROM "syobocal_lookups" WHERE "day_start" < now() - interval '2 days';

-- +goose Down
-- 照合し直した結びつきは正しいので、戻さない。
SELECT 1;
