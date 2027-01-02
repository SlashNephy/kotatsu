-- name: InsertRule :exec
INSERT INTO rules (
  id, name, memo, enabled, conditions, settings, valid_from, valid_until,
  avoid_duplicates, duplicate_window_days, follow_event_relay, bundle_same_episodes, skip_earlier_episodes, group_id,
  created_at, created_by, updated_at, updated_by
)
VALUES (
  @id, @name, @memo, @enabled, @conditions, @settings, @valid_from, @valid_until,
  @avoid_duplicates, @duplicate_window_days, @follow_event_relay, @bundle_same_episodes, @skip_earlier_episodes, sqlc.narg(group_id),
  @now, @actor, @now, @actor
);

-- name: GetRule :one
SELECT * FROM rules WHERE id = @id;

-- name: ListRules :many
SELECT * FROM rules ORDER BY created_at, id;

-- name: ListRulesPage :many
-- ルールを作った順に、max_rows 件まで返す。after_created_at と after_id を渡すと、その位置のルールより後ろを返す。
SELECT * FROM rules
WHERE sqlc.narg(after_created_at)::timestamptz IS NULL
  OR (created_at, id) > (sqlc.narg(after_created_at)::timestamptz, sqlc.narg(after_id)::uuid)
ORDER BY created_at, id
LIMIT @max_rows;

-- name: UpdateRule :execrows
UPDATE rules SET
  name = @name,
  memo = @memo,
  enabled = @enabled,
  conditions = @conditions,
  settings = @settings,
  valid_from = @valid_from,
  valid_until = @valid_until,
  avoid_duplicates = @avoid_duplicates,
  duplicate_window_days = @duplicate_window_days,
  follow_event_relay = @follow_event_relay,
  bundle_same_episodes = @bundle_same_episodes,
  skip_earlier_episodes = @skip_earlier_episodes,
  -- keep_group なら、グループを変えずに残す (#1493)。API で group_id を省いた変更が、黙ってグループを外さないためである。
  group_id = CASE WHEN @keep_group::boolean THEN group_id ELSE sqlc.narg(group_id)::uuid END,
  updated_at = @now,
  updated_by = @actor
WHERE id = @id;

-- name: DeleteRule :execrows
DELETE FROM rules WHERE id = @id;

-- name: SetRuleEnabled :execrows
UPDATE rules SET enabled = @enabled, updated_at = @now, updated_by = @actor WHERE id = @id;

-- name: ListRulesByIDs :many
SELECT * FROM rules WHERE id = ANY(@ids::uuid[]);

-- name: SetRuleGroup :execrows
-- ルールのグループを変える (#1493)。照合には関わらないので、updated_at は変えない。変えた日での並べ替えを、まとめて移しただけで崩さないためである。
UPDATE rules SET group_id = sqlc.narg(group_id) WHERE id = @id;

-- name: InsertRuleGroup :exec
-- 新しいグループは、一覧の最後 (今のグループの後) に並べる。
INSERT INTO rule_groups (id, name, position, created_at, created_by, updated_at, updated_by)
VALUES (@id, @name, (SELECT coalesce(max(position) + 1, 0) FROM rule_groups), @now, @actor, @now, @actor);

-- name: GetRuleGroup :one
SELECT * FROM rule_groups WHERE id = @id;

-- name: ListRuleGroups :many
SELECT * FROM rule_groups ORDER BY position, created_at, id;

-- name: ListRuleGroupsByIDs :many
SELECT * FROM rule_groups WHERE id = ANY(@ids::uuid[]);

-- name: RenameRuleGroup :execrows
UPDATE rule_groups SET name = @name, updated_at = @now, updated_by = @actor WHERE id = @id;

-- name: ReorderRuleGroups :exec
-- グループを ids の順に並べ、position を 0 から振り直す。
UPDATE rule_groups AS g SET position = o.ord - 1
FROM unnest(@ids::uuid[]) WITH ORDINALITY AS o (id, ord)
WHERE g.id = o.id;

-- name: CountRulesInGroup :one
SELECT count(*) FROM rules WHERE group_id = @group_id;

-- name: DeleteRuleGroup :execrows
-- 中のルールは、外部キーの ON DELETE SET NULL で「その他」に戻る。
DELETE FROM rule_groups WHERE id = @id;

-- name: LockRuleGroups :exec
-- グループの並びを変えるときと足すときに、ほかの並べ替えと足す操作を待たせ、並び順の重なりと抜けを防ぐ。
LOCK TABLE rule_groups IN SHARE ROW EXCLUSIVE MODE;

-- name: SaveRuleMatches :exec
-- これから始まる番組が一致したルールごとに、最も早い放送と最も遅い放送の始まりを書く (#3276)。next_ats と start_ats は rule_ids と同じ順。
-- 前の照合で一致した放送が始まっていれば、aired_at に移す。次の回が始まる前に番組表から消えても、始まった放送に一致した記録を残すためである。
INSERT INTO rule_matches AS m (rule_id, next_at, start_at)
SELECT ru.id, i.next_at, i.start_at
FROM (SELECT unnest(@rule_ids::uuid[]) AS rule_id, unnest(@next_ats::timestamptz[]) AS next_at, unnest(@start_ats::timestamptz[]) AS start_at) AS i
JOIN rules ru ON ru.id = i.rule_id
ON CONFLICT (rule_id) DO UPDATE SET next_at = excluded.next_at, start_at = excluded.start_at, stalled_at = NULL, notified_at = NULL,
  aired_at = GREATEST(m.aired_at, CASE WHEN m.start_at <= @now::timestamptz THEN m.start_at WHEN m.next_at <= @now::timestamptz THEN m.next_at END)
WHERE m.start_at IS DISTINCT FROM excluded.start_at OR m.next_at IS DISTINCT FROM excluded.next_at;

-- name: SaveRulesWithoutMatches :exec
-- これから始まる番組のどれも一致しなかったルールを、照合済みにする (#3276)。
-- 前の照合で一致した放送は、始まっていれば aired_at に移し、始まる前に番組表から消えるか一致しなくなったなら消す。
INSERT INTO rule_matches AS m (rule_id)
SELECT ru.id FROM rules ru WHERE ru.id = ANY(@rule_ids::uuid[])
ON CONFLICT (rule_id) DO UPDATE SET next_at = NULL, start_at = NULL,
  aired_at = GREATEST(m.aired_at, CASE WHEN m.start_at <= @now::timestamptz THEN m.start_at WHEN m.next_at <= @now::timestamptz THEN m.next_at END)
WHERE m.start_at IS NOT NULL;

-- name: ListQuietRules :many
-- rule_ids のうち、有効で、有効期間の内で、照合を済ませ、これから始まる番組のどれにも一致していないルール (#3276)。
SELECT ru.id, ru.conditions, ru.valid_until, m.start_at AS last_matched_at, m.aired_at
FROM rules ru
JOIN rule_matches m ON m.rule_id = ru.id
WHERE ru.id = ANY(@rule_ids::uuid[]) AND ru.enabled
  AND (ru.valid_from IS NULL OR ru.valid_from <= @now::timestamptz) AND (ru.valid_until IS NULL OR ru.valid_until > @now::timestamptz)
  AND (m.start_at IS NULL OR m.start_at <= @now::timestamptz);

-- name: ListUnmatchedRuleIDs :many
-- 前の照合で、これから始まる番組のどれにも一致しなかったルール (#3276)。
SELECT rule_id FROM rule_matches WHERE start_at IS NULL;

-- name: ClaimStalledRules :many
-- 通知する回数だけ抜けたルールのうち、まだ通知していないものを、通知したことにして返す (#3276)。
-- stalled_at が NULL のルールは、初めて見たときにもう止まっていたので、呼び出し側は通知しない。
UPDATE rule_matches m SET notified_at = @now::timestamptz
FROM rules ru
WHERE ru.id = m.rule_id AND m.rule_id = ANY(@rule_ids::uuid[]) AND m.start_at IS NULL AND m.notified_at IS NULL
RETURNING ru.id, ru.name, ru.created_by, m.stalled_at;

-- name: MarkStalledRules :exec
-- まだ通知する回数だけ抜けていないルールに、止まったと最初にみなした日時を書く (#3276)。
UPDATE rule_matches SET stalled_at = @now::timestamptz
WHERE rule_id = ANY(@rule_ids::uuid[]) AND start_at IS NULL AND stalled_at IS NULL;

-- name: ListRuleHistory :many
-- ルールごとに、ルールを最後に変えた後に始まった放送の録画を、新しい順に max_rows 件まで返す (#3276)。
-- 録画履歴にはドロップのある録画が残らないので、録画が残っていれば録画から、消した後は録画履歴から読む。録画中の録画と、録れなかった録画は含めない。
SELECT ru.id AS rule_id, h.service_id, h.start_at, h.name, h.recording_id
FROM rules ru
CROSS JOIN LATERAL (
  SELECT rh.service_id, rh.start_at, rh.name, rh.recording_id FROM recording_history rh
  WHERE rh.rule_id = ru.id AND rh.start_at >= ru.updated_at AND rh.recording_id IS NULL
  UNION ALL
  SELECT rec.service_id, rec.start_at, rec.name, rec.id FROM recordings rec
  WHERE rec.rule_id = ru.id AND rec.start_at >= ru.updated_at AND rec.state NOT IN ('recording', 'failed')
  ORDER BY start_at DESC
  LIMIT @max_rows
) h
WHERE ru.id = ANY(@rule_ids::uuid[]);

-- name: ListGuideEnds :many
-- サービスごとに、番組表が届いている時刻 (最後に始まる番組の終わり) を返す (#3276)。番組のないサービスは返さない。
SELECT s.id AS service_id, p.end_at
FROM services s
CROSS JOIN LATERAL (SELECT end_at FROM programs WHERE service_id = s.id ORDER BY start_at DESC LIMIT 1) p
WHERE s.id = ANY(@service_ids::bigint[]);
