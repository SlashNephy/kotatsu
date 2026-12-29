-- name: SearchProgramCandidates :many
-- 番組の検索の候補。映像か音声を流すサービス (media_service_types) の番組だけを、チャンネル種別、サービス、ジャンルの大分類で絞り、開始時刻、サービス、eventId の順に、カーソルの後ろから返す。
-- ジャンルの中分類とキーワードは、ルールの照合と同じ照合関数で、Go で判定する (設計書 3.5)。
-- include_archive なら、開始時刻が [archive_from, archive_to) の放送の終わった番組 (アーカイブと、まだ移していない番組) も含める。
-- キーワードのうち、正規表現でなく、番組名と概要だけを見るものは、正規化したカラムの LIKE で粗く絞る (keyword_*)。
-- 大文字と小文字を区別しないキーワードも ILIKE を使わない。ILIKE は照合関数と畳み方が違うので、パターンの側で、
-- 大文字と小文字で形の変わる文字を任意の 1 文字にして渡す (#2382)。
-- 最終的な判定は Go の照合関数で行うので、ここでは一致しうる番組を落とさないことだけを守る。
-- 照合には、ルールの照合と同じく正規化したカラムを使い、候補ごとに正規化し直さない (#852)。
-- UNION ALL の各サブクエリは、絞り込みも結合も持たない 1 つのテーブルにする。サブクエリに WHERE や JOIN があると、PostgreSQL はサブクエリを親に引き上げず、
-- 開始時刻のインデックスの順に読めないので、カーソルより後ろの候補をすべて読んで並べ替える。1 回に読む件数ずつ読むたびにそうなり、
-- 候補の数の 2 乗に比例して遅くなる (#852)。サブクエリごとの条件は、archived で分けて外に書く。
SELECT c.archived, c.service_id, c.event_id, c.start_at, c.end_at, c.end_undecided, c.is_free,
  c.name, c.description, c.extended, c.genres, c.audios, c.related_items, s.channel_type,
  c.name_normalized, c.description_normalized, c.extended_normalized
FROM (
  SELECT false AS archived, p.service_id, p.event_id, p.start_at, p.end_at, p.end_undecided, p.is_free,
    p.name, p.description, p.extended, p.genres, p.audios, p.related_items,
    p.name_normalized, p.description_normalized, p.extended_normalized
  FROM programs p
  UNION ALL
  SELECT true AS archived, a.service_id, a.event_id, a.start_at, a.end_at, a.end_undecided, a.is_free,
    a.name, a.description, a.extended, a.genres, a.audios, a.related_items,
    a.name_normalized, a.description_normalized, a.extended_normalized
  FROM program_archives a
) c
JOIN services s ON s.id = c.service_id
WHERE s.service_type = ANY(@media_service_types::bigint[])
  -- 番組の検索では、管理者が無効にしたチャンネル種別の番組を外す。ルールのプレビューは、照合と同じく外さないので、空を渡す。
  AND s.channel_type <> ALL(@excluded_channel_types::text[])
  -- programs には、アーカイブへ移すまでの猶予の間、放送の終わった番組も残る。
  -- 過去の放送を含めないときは、まだ終わっていない番組だけにし、含めるときは、終わった番組も期間で絞る。
  AND CASE WHEN c.archived
    THEN @include_archive::boolean AND c.start_at >= @archive_from::timestamptz AND c.start_at < @archive_to::timestamptz
    ELSE c.end_undecided OR c.end_at > @now::timestamptz
      OR (@include_archive::boolean AND c.start_at >= @archive_from::timestamptz AND c.start_at < @archive_to::timestamptz)
  END
  AND (
    (cardinality(@channel_types::text[]) = 0 AND cardinality(@service_ids::bigint[]) = 0)
    OR s.channel_type = ANY(@channel_types::text[])
    OR c.service_id = ANY(@service_ids::bigint[])
  )
  AND NOT c.service_id = ANY(@excluded_service_ids::bigint[])
  AND (
    cardinality(@genre_lv1s::bigint[]) = 0
    OR EXISTS (SELECT 1 FROM jsonb_array_elements(c.genres) g WHERE (g ->> 'lv1')::bigint = ANY(@genre_lv1s::bigint[]))
  )
  AND NOT EXISTS (
    SELECT 1 FROM jsonb_array_elements(c.genres) g WHERE (g ->> 'lv1')::bigint = ANY(@excluded_genre_lv1s::bigint[])
  )
  AND (NOT @free_only::boolean OR c.is_free)
  -- キーワードがなければ、この条件を飛ばす。残すと、PostgreSQL は候補がほとんど残らないと見積もり、開始時刻のインデックスの順に読まずに、
  -- 期間の番組をすべて読む計画を選ぶことがある (チャンネル種別で絞るときなど)。
  AND (cardinality(@keyword_patterns::text[]) = 0 OR NOT EXISTS (
    SELECT 1
    FROM generate_subscripts(@keyword_patterns::text[], 1) AS k (i)
    WHERE NOT (
      ((@keyword_in_name::boolean[])[k.i] AND c.name_normalized LIKE (@keyword_patterns::text[])[k.i])
      OR ((@keyword_in_description::boolean[])[k.i] AND c.description_normalized LIKE (@keyword_patterns::text[])[k.i])
    )
  ))
  AND (c.start_at, c.service_id, c.event_id) > (@after_start_at::timestamptz, @after_service_id::bigint, @after_event_id::bigint)
ORDER BY c.start_at, c.service_id, c.event_id
LIMIT @batch_size::integer;

-- name: SearchProgramCandidatesByGrams :many
-- SearchProgramCandidates に、キーワードが必ず含む gram (#966、match.RequiredGrams) の絞り込みを足したもの。
-- 番組の検索の gram の GIN のインデックスで、キーワードを含みうる番組だけを読む。gram を埋めていない番組 (NULL) は、部分インデックスで検索して候補に残す。
-- キーワードのない検索では使わない。gram の配列が空だと、インデックスで絞れないうえ、1 件ごとに配列を読んで比較するので、
-- SearchProgramCandidates より大きく遅くなるからである。ほかの条件と並び、カーソルは SearchProgramCandidates と同じにする。
SELECT c.archived, c.service_id, c.event_id, c.start_at, c.end_at, c.end_undecided, c.is_free,
  c.name, c.description, c.extended, c.genres, c.audios, c.related_items, s.channel_type,
  c.name_normalized, c.description_normalized, c.extended_normalized
FROM (
  SELECT false AS archived, p.service_id, p.event_id, p.start_at, p.end_at, p.end_undecided, p.is_free,
    p.name, p.description, p.extended, p.genres, p.audios, p.related_items,
    p.name_normalized, p.description_normalized, p.extended_normalized, p.search_grams
  FROM programs p
  UNION ALL
  SELECT true AS archived, a.service_id, a.event_id, a.start_at, a.end_at, a.end_undecided, a.is_free,
    a.name, a.description, a.extended, a.genres, a.audios, a.related_items,
    a.name_normalized, a.description_normalized, a.extended_normalized, a.search_grams
  FROM program_archives a
) c
JOIN services s ON s.id = c.service_id
WHERE s.service_type = ANY(@media_service_types::bigint[])
  -- 番組の検索では、管理者が無効にしたチャンネル種別の番組を外す。ルールのプレビューは、照合と同じく外さないので、空を渡す。
  AND s.channel_type <> ALL(@excluded_channel_types::text[])
  -- programs には、アーカイブへ移すまでの猶予の間、放送の終わった番組も残る。
  -- 過去の放送を含めないときは、まだ終わっていない番組だけにし、含めるときは、終わった番組も期間で絞る。
  AND CASE WHEN c.archived
    THEN @include_archive::boolean AND c.start_at >= @archive_from::timestamptz AND c.start_at < @archive_to::timestamptz
    ELSE c.end_undecided OR c.end_at > @now::timestamptz
      OR (@include_archive::boolean AND c.start_at >= @archive_from::timestamptz AND c.start_at < @archive_to::timestamptz)
  END
  AND (
    (cardinality(@channel_types::text[]) = 0 AND cardinality(@service_ids::bigint[]) = 0)
    OR s.channel_type = ANY(@channel_types::text[])
    OR c.service_id = ANY(@service_ids::bigint[])
  )
  AND NOT c.service_id = ANY(@excluded_service_ids::bigint[])
  AND (
    cardinality(@genre_lv1s::bigint[]) = 0
    OR EXISTS (SELECT 1 FROM jsonb_array_elements(c.genres) g WHERE (g ->> 'lv1')::bigint = ANY(@genre_lv1s::bigint[]))
  )
  AND NOT EXISTS (
    SELECT 1 FROM jsonb_array_elements(c.genres) g WHERE (g ->> 'lv1')::bigint = ANY(@excluded_genre_lv1s::bigint[])
  )
  AND (NOT @free_only::boolean OR c.is_free)
  -- 番組の詳細か、正規表現のキーワードだけで探すと、gram があってもキーワードのパターンは空になる。SearchProgramCandidates と同じく、飛ばす。
  AND (cardinality(@keyword_patterns::text[]) = 0 OR NOT EXISTS (
    SELECT 1
    FROM generate_subscripts(@keyword_patterns::text[], 1) AS k (i)
    WHERE NOT (
      ((@keyword_in_name::boolean[])[k.i] AND c.name_normalized LIKE (@keyword_patterns::text[])[k.i])
      OR ((@keyword_in_description::boolean[])[k.i] AND c.description_normalized LIKE (@keyword_patterns::text[])[k.i])
    )
  ))
  -- キーワードが必ず含む gram をすべて持つ番組に絞る。gram を埋めていない番組は、落とさずに候補に残す。
  AND (c.search_grams @> @required_grams::text[] OR c.search_grams IS NULL)
  AND (c.start_at, c.service_id, c.event_id) > (@after_start_at::timestamptz, @after_service_id::bigint, @after_event_id::bigint)
ORDER BY c.start_at, c.service_id, c.event_id
LIMIT @batch_size::integer;
