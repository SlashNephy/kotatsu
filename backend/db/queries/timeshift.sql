-- name: ListTimeshiftChannels :many
-- タイムシフトで録るチャンネル。担当の行を書くかどうかと、録画のチューナーとの衝突の判定には、サービスのチャンネル種別とチャンネルが要る。
-- チューナーが足りないときに先に録るものを決めるため、チャンネル種別の並び順、サービス ID の順に返す。
SELECT t.service_id, t.retention_seconds, t.created_at, t.updated_at, t.updated_by, s.name AS service_name, s.channel_type, s.channel
FROM timeshift_channels t
JOIN services s ON s.id = t.service_id
JOIN channel_types ct ON ct.type = s.channel_type
WHERE NOT t.while_watching
ORDER BY ct.sort_order, t.service_id;

-- name: ListTimeshiftServiceIDs :many
-- タイムシフトで録っているサービス。視聴している間だけ録っているものも含む。並びは ListTimeshiftChannels と同じにする。
SELECT t.service_id
FROM timeshift_channels t
JOIN services s ON s.id = t.service_id
JOIN channel_types ct ON ct.type = s.channel_type
ORDER BY ct.sort_order, t.service_id;

-- name: TouchTimeshiftWatch :one
-- ライブ視聴が続いていることを記録する。視聴している間だけ録る設定が切れていれば、何も書かず、行を返さない。
-- 配信を今流していること (timeshift_viewers) も、holder の行として一緒に書く。
-- neko に通知するべきかどうかを返す。視聴が新しく始まったときは、次の見直しを待たずに録り始めるため、
-- どの tenban も流していなかったサービスを流し始めたときは、担当の優先度を上げるために通知する (#2664)。
WITH previous AS (
  SELECT w.watching_until FROM timeshift_watches w WHERE w.service_id = @service_id
), viewing AS (
  SELECT 1 FROM timeshift_viewers v WHERE v.service_id = @service_id AND v.active_until > @now::timestamptz
), touched AS (
  INSERT INTO timeshift_watches (service_id, watching_until)
  SELECT s.id, @watching_until::timestamptz
  FROM services s
  JOIN system_settings st ON st.id = 1 AND st.timeshift_while_watching
  WHERE s.id = @service_id
  ON CONFLICT (service_id) DO UPDATE SET watching_until = GREATEST(timeshift_watches.watching_until, EXCLUDED.watching_until)
  RETURNING service_id
), viewer AS (
  INSERT INTO timeshift_viewers (service_id, holder, active_until)
  SELECT t.service_id, @holder::uuid, @active_until::timestamptz FROM touched t
  ON CONFLICT (service_id, holder) DO UPDATE SET active_until = GREATEST(timeshift_viewers.active_until, EXCLUDED.active_until)
)
SELECT (NOT EXISTS (SELECT 1 FROM previous p WHERE p.watching_until > @now::timestamptz) OR NOT EXISTS (SELECT 1 FROM viewing))::boolean AS started
FROM touched;

-- name: ExtendTimeshiftWatch :execrows
-- ライブ視聴を一時停止している間も、視聴が続いているとみなす期限を延ばす (#3381)。期限を過ぎた視聴は、始め直さない。
-- 配信は流していないので、timeshift_viewers には書かない。視聴している間だけ録る設定が切れていれば、何も書かない。
UPDATE timeshift_watches w SET watching_until = GREATEST(w.watching_until, @watching_until::timestamptz)
WHERE w.service_id = @service_id AND w.watching_until > @now::timestamptz
  AND EXISTS (SELECT 1 FROM system_settings st WHERE st.id = 1 AND st.timeshift_while_watching);

-- name: DeleteTimeshiftViewer :execrows
-- tenban が、サービスの配信を流し終えたので、自分の行を消す。ほかの tenban の行は残す。
DELETE FROM timeshift_viewers WHERE service_id = @service_id AND holder = @holder;

-- name: DeleteStaleTimeshiftViewers :exec
-- 期限を過ぎた行を消す。tenban が落ちて、消せなかったものである。設定が切れていれば、すべて消す。
DELETE FROM timeshift_viewers
WHERE active_until <= @now::timestamptz
  OR NOT coalesce((SELECT st.timeshift_while_watching FROM system_settings st WHERE st.id = 1), false);

-- name: ListViewedTimeshiftServices :many
-- どれかの tenban が配信を今流しているサービス。視聴している間だけ録るタイムシフトの担当を、視聴と同じ優先度にする (#2664)。
SELECT DISTINCT v.service_id FROM timeshift_viewers v
JOIN system_settings st ON st.id = 1 AND st.timeshift_while_watching
WHERE v.active_until > @now::timestamptz
ORDER BY v.service_id;

-- name: SyncWatchedTimeshiftChannels :exec
-- 視聴が続いているサービスを、視聴している間だけ録るチャンネルとして足す。管理者が設定したチャンネルは変えない。
INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at, updated_by, while_watching)
SELECT w.service_id, st.timeshift_while_watching_retention_seconds, @now, @now, NULL, true
FROM timeshift_watches w
JOIN system_settings st ON st.id = 1 AND st.timeshift_while_watching
WHERE w.watching_until > @now::timestamptz
ON CONFLICT (service_id) DO UPDATE SET retention_seconds = EXCLUDED.retention_seconds, updated_at = EXCLUDED.updated_at
WHERE timeshift_channels.while_watching AND timeshift_channels.retention_seconds <> EXCLUDED.retention_seconds;

-- name: DeleteUnwatchedTimeshiftChannels :exec
-- 視聴が終わって残す時間も過ぎたか、設定が切れたサービスの、視聴している間だけ録るチャンネルを消す。録ったチャンクは、破棄のジョブが消す。
DELETE FROM timeshift_channels t
WHERE t.while_watching AND NOT EXISTS (
  SELECT 1 FROM timeshift_watches w
  JOIN system_settings st ON st.id = 1 AND st.timeshift_while_watching
  WHERE w.service_id = t.service_id AND w.watching_until > @kept_after::timestamptz
);

-- name: DeleteStaleTimeshiftWatches :exec
-- 残す時間を過ぎた視聴の記録を消す。設定が切れていれば、すべて消す。
DELETE FROM timeshift_watches
WHERE watching_until <= @kept_after::timestamptz
  OR NOT coalesce((SELECT st.timeshift_while_watching FROM system_settings st WHERE st.id = 1), false);

-- name: ListWatchedTimeshiftChannels :many
-- 視聴が続いているサービス。視聴のチューナーに相乗りするので、担当の行を書くときはチューナーを数えない。
SELECT s.id AS service_id, s.channel_type, s.channel
FROM timeshift_watches w
JOIN services s ON s.id = w.service_id
JOIN system_settings st ON st.id = 1 AND st.timeshift_while_watching
WHERE w.watching_until > @now::timestamptz
ORDER BY s.id;

-- name: ListServiceChannels :many
-- サービスのあるチャンネル種別とチャンネルの組。チューナーサーバーが番組表を取るチャンネルで、
-- タイムシフトの担当の行を書くときに、番組表の取得に残すチューナーを決めるのに使う。
-- 上流から消えたサービス (gone_at が gone_before より前) のチャンネルは、チューナーサーバーが番組表を取らないので数えない (#1973)。
SELECT DISTINCT channel_type, channel FROM services
WHERE gone_at IS NULL OR gone_at >= @gone_before::timestamptz
ORDER BY channel_type, channel;

-- name: UpsertTimeshiftChannel :exec
INSERT INTO timeshift_channels (service_id, retention_seconds, created_at, updated_at, updated_by)
VALUES (@service_id, @retention_seconds, @now, @now, @updated_by)
ON CONFLICT (service_id) DO UPDATE
SET retention_seconds = EXCLUDED.retention_seconds, updated_at = EXCLUDED.updated_at, updated_by = EXCLUDED.updated_by, while_watching = false;

-- name: DeleteTimeshiftChannel :execrows
DELETE FROM timeshift_channels WHERE service_id = @service_id;

-- name: LockTimeshiftChannel :one
-- 変える前の保持時間を監査ログに残すため、チャンネルの行をロックして読む。
SELECT retention_seconds FROM timeshift_channels WHERE service_id = @service_id FOR UPDATE;

-- name: ListTimeshiftAssignments :many
SELECT * FROM timeshift_assignments ORDER BY created_at, id;

-- name: InsertTimeshiftAssignment :exec
INSERT INTO timeshift_assignments (id, service_id, priority, state, generation, holder, lease_expires_at, created_at, updated_at)
VALUES (@id, @service_id, @priority, 'waiting', 0, NULL, NULL, @now, @now);

-- name: UpdateTimeshiftAssignmentPriority :execrows
-- neko が、担当の優先度を変える。視聴している間だけ録るサービスの配信が終わったときと、また流し始めたとき、
-- 視聴している間だけ録るサービスを管理者が選んだときと、その逆のときに変わる (#2664)。
-- 録っている mikan は、優先度が変わったことを見て、ストリームを新しい優先度で開き直す。
UPDATE timeshift_assignments SET priority = @priority, updated_at = @now
WHERE service_id = @service_id AND priority <> @priority;

-- name: DeleteTimeshiftAssignment :execrows
-- neko が、チューナーを渡すため、またはチャンネルの設定がなくなったために、担当を取り消す。状態によらず行を消す。
DELETE FROM timeshift_assignments WHERE service_id = @service_id;

-- name: AcquireTimeshiftAssignment :one
-- mikan が、誰も持っていないか、リースの切れたタイムシフトの担当を 1 つ取る。ほかの mikan が同時に取ろうとしている行は飛ばす。
-- 取るたびに世代番号を上げ、古い mikan のリースの延長を失敗させる。優先度の高いものから取る。
-- 引き継ぎ待ちの担当は、リースが切れていなくても、ほかの mikan が取る (設計書 5.4)。
-- 取る前の状態と、リースの期限も返す。引き継ぎか、落ちた mikan の代わりかで、途切れた区間の扱いが変わる。
-- まだ誰も取っていない担当と引き継ぎ待ちの担当は、同じサービスの録画をほかの mikan が録っているか、まだ誰も取っていなければ、
-- @deferred_after より後に書いたものを取らずに待つ。録画を取った mikan が取り、同じ mikan が 1 本のストリームを分け合うためである
-- (設計書 5.7、#2664)。引き継ぎでは、録画が先に移り、タイムシフトが後を追う。録っている途中で手放した担当と、落ちた mikan の
-- 担当は、待つ間に録れない時間ができるので、待たずに取る。リースの切れた録画の担当は、落ちた mikan のものなので、待たない。
-- 世代番号は取るたびに進むので、0 なら、まだ誰も取っていない。
WITH target AS (
  SELECT a.id, a.state AS previous_state, a.lease_expires_at AS previous_lease_expires_at FROM timeshift_assignments a
  WHERE ((a.state IN ('waiting', 'recording') AND (a.holder IS NULL OR a.lease_expires_at <= @now::timestamptz))
    OR (a.state = 'handover' AND a.holder IS DISTINCT FROM @holder::uuid))
    -- 自分が録っているタイムシフトの担当は取らない。DB が止まっていた間にリースの期限が切れても、取得し直すと世代番号が進み、録画が止まる (#1073)。
    AND NOT (a.id = ANY(@active::uuid[]))
    AND (
      NOT ((a.state = 'waiting' AND a.holder IS NULL AND a.generation = 0) OR a.state = 'handover')
      OR a.updated_at <= @deferred_after::timestamptz
      OR EXISTS (
        SELECT 1 FROM recording_assignments r JOIN reservations res ON res.id = r.reservation_id
        WHERE res.service_id = a.service_id AND r.state = 'recording' AND r.holder = @holder::uuid
      )
      OR NOT EXISTS (
        SELECT 1 FROM recording_assignments r JOIN reservations res ON res.id = r.reservation_id
        WHERE res.service_id = a.service_id
          AND ((r.state = 'recording' AND r.holder IS DISTINCT FROM @holder::uuid AND r.lease_expires_at > @now::timestamptz)
            OR r.state = 'handover' OR (r.state = 'waiting' AND r.holder IS NULL))
      )
    )
  ORDER BY a.priority DESC, a.created_at, a.id
  LIMIT 1
  FOR UPDATE SKIP LOCKED
)
UPDATE timeshift_assignments a
SET holder = @holder, generation = a.generation + 1, lease_expires_at = @expires_at, state = 'recording', updated_at = @now
FROM target
WHERE a.id = target.id
RETURNING a.id, a.service_id, a.priority, a.generation, target.previous_state, target.previous_lease_expires_at;

-- name: RenewTimeshiftAssignment :execrows
-- 担当のリースを延長する。世代番号が進んでいたら、ほかの mikan が取ったので、延長しない。引き継ぎ待ちの間も延長する。
-- 期限が切れていても、世代番号が進んでいなければ誰も取っていないので、延長する。DB が止まっていた間に期限が切れても、録り続けるため (#1073)。
-- 引き継ぎ待ちの間は updated_at を進めない。AcquireTimeshiftAssignment が、引き継ぎ待ちにした時刻からの時間で、ほかの mikan に任せるのをやめるためである。
UPDATE timeshift_assignments SET lease_expires_at = @expires_at, updated_at = CASE WHEN state = 'handover' THEN updated_at ELSE @now::timestamptz END
WHERE id = @id AND generation = @generation AND holder = @holder AND state IN ('recording', 'handover');

-- name: TimeshiftAssignmentExists :one
-- 担当の行が残っているかどうか。neko が取り消すと、担当の行は消える。
SELECT EXISTS (SELECT 1 FROM timeshift_assignments WHERE id = @id);

-- name: GetTimeshiftAssignmentPriority :one
-- 担当の今の優先度。録っている mikan が、担当の行が消えていないかと、優先度が変わっていないかを確認するのに使う。
-- neko が取り消すと担当の行は消えるので、行を返さない。
SELECT priority FROM timeshift_assignments WHERE id = @id;

-- name: MarkTimeshiftHandover :execrows
-- 止まる mikan が、担当に引き継ぎ待ちのマークを付ける (設計書 5.4)。
UPDATE timeshift_assignments SET state = 'handover', updated_at = @now
WHERE id = @id AND generation = @generation AND holder = @holder AND state = 'recording';

-- name: ReleaseTimeshiftAssignment :exec
-- 止まる mikan が、引き継ぐ mikan がいないときに、担当を手放す。再起動した mikan が、リースが切れるのを待たずに取れる。
UPDATE timeshift_assignments SET state = 'recording', holder = NULL, lease_expires_at = NULL, updated_at = @now
WHERE id = @id AND generation = @generation AND holder = @holder AND state IN ('recording', 'handover');

-- name: MarkTimeshiftStreamOpened :exec
-- 担当を取った mikan が、ストリームを開いたことを記録する。
UPDATE timeshift_assignments SET stream_generation = @generation, updated_at = @now
WHERE id = @id AND generation = @generation AND stream_generation < @generation;

-- name: GetTimeshiftAssignmentStream :one
SELECT generation, stream_generation FROM timeshift_assignments WHERE id = @id;

-- name: FinishTimeshiftAssignment :execrows
-- タイムシフトを終えた担当の行を、終わったことにする。世代番号が進んでいたら、何もしない。
UPDATE timeshift_assignments SET state = 'finished', holder = NULL, lease_expires_at = NULL, updated_at = @now
WHERE id = @id AND generation = @generation AND holder = @holder AND state IN ('recording', 'handover');

-- name: LockTimeshiftAssignmentGeneration :one
-- 担当を手放す前に、行をロックして、今の世代番号を読む。ほかの mikan が取っていたら、手放さない。
SELECT generation FROM timeshift_assignments WHERE id = @id FOR UPDATE;

-- name: DeleteTimeshiftAssignmentByGeneration :execrows
-- 担当を終えるために行を消す。タイムシフトには録画の行がないので、終えることは消すこと。録り続けるべきチャンネルなら、neko が次の周期で書き直す。
-- 世代番号が進んでいたら、何もしない。
DELETE FROM timeshift_assignments
WHERE id = @id AND generation = @generation AND holder = @holder AND state IN ('recording', 'handover');

-- name: ReleaseUnrecordableTimeshiftAssignment :exec
-- 録れない理由がこの mikan にあるので、担当を手放し、まだ取っていない状態に戻す。ほかの mikan が取る。
UPDATE timeshift_assignments SET state = 'waiting', holder = NULL, lease_expires_at = NULL, updated_at = @now
WHERE id = @id AND generation = @generation AND holder = @holder AND state = 'recording';

-- name: InsertTimeshiftChunk :exec
-- DB に届かずに後から書き直すとき、同じチャンクを二重に作らない (#1073)。
INSERT INTO timeshift_chunks (id, service_id, path, size, started_at, ended_at, created_at)
VALUES (@id, @service_id, @path, @size, @started_at, NULL, @now)
ON CONFLICT (id) DO NOTHING;

-- name: CloseTimeshiftChunk :execrows
-- 書き終えたチャンクの大きさと終わりの時刻を記録する。
UPDATE timeshift_chunks SET size = @size, ended_at = @ended_at
WHERE id = @id;

-- name: ListTimeshiftChunksSince :many
-- since より後まで録ったチャンク (書いている途中のものを含む) を、始まりの順に返す。バッファから再生するときに、流すチャンクを取得するのに使う (設計書 7.2)。
SELECT id, path, started_at, ended_at FROM timeshift_chunks
WHERE service_id = @service_id AND (ended_at IS NULL OR ended_at > @since::timestamptz)
ORDER BY started_at, id;

-- name: ListTimeshiftChunksBetween :many
-- from より後まで録り、to より前に始まったチャンク (書いている途中のものを含む) を、始まりの順に返す。破棄するチャンクの前後のチャンクを探すのに使う (#3417)。
SELECT id, started_at, ended_at FROM timeshift_chunks
WHERE service_id = @service_id AND (ended_at IS NULL OR ended_at > @from_at::timestamptz) AND started_at < @to_at::timestamptz
ORDER BY started_at, id;

-- name: GetTimeshiftChunkEnd :one
-- チャンクの終わりの時刻。書いている途中なら NULL。バッファから再生している間に、チャンクを書き終えたかを確認するのに使う。
SELECT ended_at FROM timeshift_chunks WHERE id = @id;

-- name: TimeshiftChannelExists :one
-- サービスをタイムシフトで録っているか。外したサービスのバッファは、破棄を待つだけなので、再生させない。
SELECT EXISTS (SELECT 1 FROM timeshift_channels WHERE service_id = @service_id);

-- name: ListTimeshiftPrograms :many
-- バッファに残っている番組の記録を、始まりの順に返す。視聴の画面から、番組を頭から再生するのに使う。
SELECT service_id, started_at, event_id, name, ended_at FROM timeshift_programs
WHERE service_id = @service_id
ORDER BY started_at;

-- name: ListOpenTimeshiftChunks :many
-- 書きかけのチャンク。mikan が落ちるなどして残ったものを、サービスを録り直す前か、破棄のジョブが、
-- ファイルの大きさと最後に書いた時刻で閉じる。
SELECT id, path, started_at FROM timeshift_chunks
WHERE service_id = @service_id AND ended_at IS NULL
ORDER BY started_at, id;

-- name: ListAbandonedTimeshiftServices :many
-- 書きかけのチャンクか、放送中のままの番組が残り、担当の行のないサービス。タイムシフトから外したチャンネルに限らない。
-- mikan が強制終了した後に、ほかの mikan が担当を取る前に neko が担当の行を消すと、閉じる mikan がいなくなるので、破棄のジョブが閉じる。
-- 担当の行が残っていれば、mikan がまだ書いているかもしれないので、含めない。neko が担当の行を消せば、mikan が自分で閉じる。
SELECT s.service_id FROM (
  SELECT c.service_id FROM timeshift_chunks c WHERE c.ended_at IS NULL
  UNION
  SELECT p.service_id FROM timeshift_programs p WHERE p.ended_at IS NULL
) s
WHERE NOT EXISTS (SELECT 1 FROM timeshift_assignments a WHERE a.service_id = s.service_id)
ORDER BY s.service_id;

-- name: GetLastTimeshiftChunkEnd :one
-- サービスのチャンクの、最も遅い終わり。落ちた mikan が残した放送中の番組を、録れていた最後の時刻で閉じるのに使う。
SELECT ended_at FROM timeshift_chunks
WHERE service_id = @service_id AND ended_at IS NOT NULL
ORDER BY ended_at DESC
LIMIT 1;

-- name: ListExpiredTimeshiftChunks :many
-- 破棄するチャンク。書いている途中のものは除く。チャンネルの設定がなくなったサービスのものは全部、設定があるものは保持時間を過ぎたもの。
-- 設定がなくなったサービスの、録る mikan のいない書きかけのチャンクは、先に閉じてから破棄する (ListAbandonedTimeshiftServices)。
SELECT c.id, c.service_id, c.path, c.started_at, c.ended_at::timestamptz AS ended_at
FROM timeshift_chunks c
LEFT JOIN timeshift_channels t ON t.service_id = c.service_id
WHERE c.ended_at IS NOT NULL
  AND (t.service_id IS NULL OR c.ended_at + t.retention_seconds * interval '1 second' < @now::timestamptz)
  -- 録画に昇格している番組の範囲と重なるチャンクは、出力し終えるまで消さない (#1057)。
  AND NOT EXISTS (
    SELECT 1 FROM timeshift_promotions p
    WHERE p.service_id = c.service_id AND c.started_at < p.to_at AND c.ended_at > p.from_at
  )
ORDER BY c.started_at, c.id;

-- name: ListRecordedTimeshiftChunkPaths :many
-- paths のうち、チャンクとして記録されているもの。記録のないファイルを見分けるのに使う (#3299)。
SELECT path FROM timeshift_chunks WHERE path = ANY(@paths::text[]);

-- name: RecordPrunedTimeshiftChunk :exec
-- 破棄するチャンクが録っていた範囲と、前後のチャンクとの間の途切れを再生の時間に残していたか (gap_before_kept と gap_after_kept) を残す。
INSERT INTO timeshift_pruned_chunks (id, service_id, started_at, ended_at, gap_before_kept, gap_after_kept)
SELECT c.id, c.service_id, c.started_at, c.ended_at, @gap_before_kept::boolean, @gap_after_kept::boolean
FROM timeshift_chunks c WHERE c.id = @id AND c.ended_at > c.started_at;

-- name: ListPrunedTimeshiftChunks :many
-- 破棄したチャンクのうち、since より後に終わり、until より前に始まったものが録っていた範囲を、始まりの順に返す。
SELECT started_at, ended_at, gap_before_kept, gap_after_kept FROM timeshift_pruned_chunks
WHERE service_id = @service_id AND ended_at > @since::timestamptz AND started_at < @until::timestamptz
ORDER BY started_at, id;

-- name: DeleteStalePrunedTimeshiftChunks :execrows
-- 残っている最も早いチャンクの始まり (チャンクが 1 つもなければ今) より、kept_seconds 秒以上前に終わったチャンクの記録を消す。
-- 起点は再生し始めたときのまま変わらないので、破棄した後もしばらく残す。
DELETE FROM timeshift_pruned_chunks p
WHERE p.ended_at + sqlc.arg(kept_seconds)::bigint * interval '1 second' < coalesce(
    (SELECT min(c.started_at) FROM timeshift_chunks c WHERE c.service_id = p.service_id),
    sqlc.arg(now)::timestamptz
  );

-- name: DeleteTimeshiftChunk :execrows
DELETE FROM timeshift_chunks WHERE id = @id;

-- name: LockTimeshiftPromotions :exec
-- サービスの昇格を作るのと、破棄のジョブがチャンクを消すのを、インスタンスをまたいで 1 つずつにする (#2309、#2384)。トランザクションの終わりまで持つ。
-- 書き込む範囲はマージンで変わり、一意キーでは同じ番組の昇格の重なりを防げないので、確認してから作るまでを待ち合わせる。
-- 破棄のジョブは、一覧を読んだ後に昇格がコミットされても気づけるよう、チャンクを消す前にこのロックを取り、重なる昇格がないかを確認し直す。
-- 待った後に読む行が待つ間にコミットされた昇格を含むよう、確認とは別の文でロックを取る。
SELECT pg_advisory_xact_lock(hashtext('kotatsu.timeshift_promotion'), hashtext((sqlc.arg(service_id)::bigint)::text));

-- name: IsTimeshiftChunkPromoting :one
-- チャンクが録画に昇格している番組の範囲と重なるか。破棄のジョブが消す直前に確認し直すのに使う。
SELECT EXISTS (
  SELECT 1 FROM timeshift_chunks c
  JOIN timeshift_promotions p ON p.service_id = c.service_id AND c.started_at < p.to_at AND c.ended_at > p.from_at
  WHERE c.id = @id
)::boolean AS promoting;

-- name: ListTimeshiftChunkIDs :many
-- 記録のあるチャンクの ID とパス。ディスク上のファイルとの照合に使う。
SELECT id, path FROM timeshift_chunks ORDER BY started_at, id;

-- name: StartTimeshiftProgram :exec
-- 番組の始まりを記録する。同じ時刻の行があれば、その番組は始まってすぐに替わったので、新しい番組で置き換え、放送中に戻す。
INSERT INTO timeshift_programs (service_id, started_at, event_id, name, ended_at)
VALUES (@service_id, @started_at, @event_id, @name, NULL)
ON CONFLICT (service_id, started_at) DO UPDATE SET event_id = EXCLUDED.event_id, name = EXCLUDED.name, ended_at = NULL;

-- name: GetOpenTimeshiftProgram :one
-- 放送中として記録している番組。引き継いだ mikan が、同じ番組を 2 つの行に分けないよう、続きから追うのに使う。
-- 落ちた mikan が残した番組を閉じるとき、チャンクがなければ、始まりで閉じるのにも使う。
SELECT event_id, started_at FROM timeshift_programs
WHERE service_id = @service_id AND ended_at IS NULL
ORDER BY started_at DESC
LIMIT 1;

-- name: EndTimeshiftProgram :execrows
-- 終わっていない番組を閉じる。
UPDATE timeshift_programs SET ended_at = @ended_at
WHERE service_id = @service_id AND ended_at IS NULL;

-- name: EndTimeshiftProgramAtLastChunk :execrows
-- 終わっていない番組を、サービスのチャンクの最も遅い終わりで閉じる。番組の始まりより前にはしない。
-- チャンクを書かないまま担当の行が消えた mikan が、録れていない時間を番組に含めないよう、録れていた最後の時刻で閉じるのに使う (#1414)。
UPDATE timeshift_programs p SET ended_at = GREATEST(p.started_at, COALESCE(
  (SELECT max(c.ended_at) FROM timeshift_chunks c WHERE c.service_id = @service_id), p.started_at
))
WHERE p.service_id = @service_id AND p.ended_at IS NULL;

-- name: GetTimeshiftPromotionProgram :one
-- タイムシフトのバッファから録画に昇格する番組の、番組表の情報。終わった番組は program_archives に移っていることがあるので、両方から引く。
-- 同じイベント ID が繰り返し使われることがあるので、mikan が番組の始まりに気づいた時刻 at に最も近い始まりのものを選ぶ。
SELECT p.service_id, p.event_id, p.start_at, p.end_at, p.end_undecided, p.name, p.description, p.extended, p.genres, p.audios, p.video_resolution
FROM (
  SELECT g.service_id, g.event_id, g.start_at, g.end_at, g.end_undecided, g.name, g.description, g.extended, g.genres, g.audios, g.video_resolution
  FROM programs g WHERE g.service_id = @service_id AND g.event_id = @event_id
  UNION ALL
  SELECT a.service_id, a.event_id, a.start_at, a.end_at, a.end_undecided, a.name, a.description, a.extended, a.genres, a.audios, a.video_resolution
  FROM program_archives a WHERE a.service_id = @service_id AND a.event_id = @event_id
) p
ORDER BY abs(extract(epoch FROM p.start_at - @at::timestamptz))
LIMIT 1;

-- name: InsertTimeshiftPromotion :execrows
-- 同じ番組を昇格している途中なら、何もしない。そのときは 0 を返す。
INSERT INTO timeshift_promotions (recording_id, service_id, from_at, to_at, created_by, created_at)
VALUES (@recording_id, @service_id, @from_at, @to_at, @created_by, @now)
ON CONFLICT (service_id, from_at) DO NOTHING;

-- name: GetTimeshiftPromotion :one
-- 昇格している録画と、ファイル名に使うサービスの名前とチャンネル。
SELECT sqlc.embed(p), sqlc.embed(r), s.name AS service_name, s.channel_type, s.channel
FROM timeshift_promotions p
JOIN recordings r ON r.id = p.recording_id
JOIN services s ON s.id = p.service_id
WHERE p.recording_id = @recording_id;

-- name: DeleteTimeshiftPromotion :execrows
DELETE FROM timeshift_promotions WHERE recording_id = @recording_id;

-- name: ListTimeshiftPromotions :many
-- サービスの、録画に昇格している途中の番組と、そのイベント ID。番組の一覧に、出力している途中であることを出すのに使う。
SELECT p.from_at, p.to_at, r.event_id
FROM timeshift_promotions p
JOIN recordings r ON r.id = p.recording_id
WHERE p.service_id = @service_id
ORDER BY p.from_at;

-- name: DeleteStaleTimeshiftPrograms :execrows
-- 再生できる範囲の外になった、終わった番組を、全サービスでまとめて消す。チャンクの破棄に合わせて呼ぶ。
-- 範囲の外は、サービスの残っているチャンクの最も早い始まりより前。チャンクが 1 つも残っていなければ、今より前。
-- タイムシフトから外し、チャンクのなくなったサービスの行も残さない。
DELETE FROM timeshift_programs p
WHERE p.ended_at IS NOT NULL
  AND p.ended_at < coalesce(
    (SELECT min(c.started_at) FROM timeshift_chunks c WHERE c.service_id = p.service_id),
    @now::timestamptz
  );

-- name: ListReservationsUsingTunersBetween :many
-- from から to までの間にチューナーを使う予約。有効で、チューナーを割り当て済みで、予定が期間と重なるもの。
-- mikan が担当を持って録画を続けている予約は、予定の時間によらず含める (#3393)。録画が始まった後に番組が繰り下がると、
-- チューナーを使ったまま新しい開始を待ち、番組が延長すると、予定の終わりを過ぎても録り続けるため。
-- 録画を続けているかの条件は、割り当て (ListAssignableReservations の held_since) とそろえる。
SELECT r.id, r.assigned_tuner, r.service_id, s.channel_type, s.channel
FROM reservations r
JOIN services s ON s.id = r.service_id
WHERE r.enabled
  AND r.assigned_tuner IS NOT NULL
  AND (
    (r.planned_start_at < @to_at::timestamptz AND r.planned_end_at > @from_at::timestamptz)
    OR r.id IN (
      SELECT rec.reservation_id
      FROM recordings rec
      JOIN recording_assignments a ON a.reservation_id = rec.reservation_id
      WHERE rec.state = 'recording' AND a.state IN ('recording', 'handover') AND a.updated_at > @held_after::timestamptz
    )
  )
ORDER BY r.planned_start_at, r.id;

-- name: ListTimeshiftChannelStatuses :many
-- タイムシフトで録るチャンネルと、mikan が録っているか。管理の画面に使う。
-- 録っているかは、担当の mikan がいて、リースが切れていないかで決める。
SELECT t.service_id, t.retention_seconds,
  EXISTS (
    SELECT 1 FROM timeshift_assignments a
    WHERE a.service_id = t.service_id AND a.state IN ('recording', 'handover')
      AND a.holder IS NOT NULL AND a.lease_expires_at > @now::timestamptz
  ) AS recording
FROM timeshift_channels t
JOIN services s ON s.id = t.service_id
JOIN channel_types ct ON ct.type = s.channel_type
WHERE NOT t.while_watching
ORDER BY ct.sort_order, t.service_id;

-- name: ListTimeshiftBufferRanges :many
-- タイムシフトで録るチャンネルの、バッファにある範囲。管理の画面とメトリクスに使う。チャンクのないサービスは返さない。
-- 範囲は、最も古いチャンクの始まりから、最新のチャンクの終わりまで。書いている途中のチャンクは、今まで録れているものとする。
SELECT c.service_id,
  min(c.started_at)::timestamptz AS buffered_from,
  max(coalesce(c.ended_at, @now::timestamptz))::timestamptz AS buffered_until
FROM timeshift_chunks c
JOIN timeshift_channels t ON t.service_id = c.service_id AND NOT t.while_watching
GROUP BY c.service_id
ORDER BY c.service_id;

-- name: ListTimeshiftChunksWithoutCaptions :many
-- 書き終えたチャンクのうち、ARIB 字幕の文を取り出していないもの (#3277)。タイムシフトから外したサービスのものは、破棄を待つだけなので除く。
-- 新しい場面を早く探せるよう、終わりの遅いものから返す。previous_path は、途切れずに続いていた直前のチャンク。なければ空。
SELECT c.id, c.path, s.sid, coalesce(p.path, '')::text AS previous_path
FROM timeshift_chunks c
JOIN timeshift_channels t ON t.service_id = c.service_id
JOIN services s ON s.id = c.service_id
LEFT JOIN LATERAL (
  SELECT b.path FROM timeshift_chunks b WHERE b.service_id = c.service_id AND b.ended_at = c.started_at ORDER BY b.started_at DESC, b.id LIMIT 1
) p ON true
WHERE c.ended_at IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM timeshift_arib_captions a WHERE a.chunk_id = c.id)
ORDER BY c.ended_at DESC, c.id;

-- name: InsertTimeshiftARIBCaptions :execrows
-- チャンクから取り出した ARIB 字幕の文を書く。読んでいる間にチャンクが破棄されていれば、書かずに 0 を返す。
INSERT INTO timeshift_arib_captions (chunk_id, extracted_at, cues)
SELECT c.id, @now, @cues FROM timeshift_chunks c WHERE c.id = @chunk_id
ON CONFLICT (chunk_id) DO NOTHING;

-- name: ListTimeshiftARIBCaptions :many
-- タイムシフトで録っているサービスのチャンクの ARIB 字幕の文を、サービスごとに始まりの順に返す (#3277)。
-- service_id を渡せば、そのサービスのものだけにする。字幕のないチャンクは返さない。
SELECT c.id, c.service_id, c.started_at, a.cues
FROM timeshift_arib_captions a
JOIN timeshift_chunks c ON c.id = a.chunk_id
JOIN timeshift_channels t ON t.service_id = c.service_id
WHERE a.cues <> '[]'::jsonb AND (sqlc.narg(service_id)::bigint IS NULL OR c.service_id = sqlc.narg(service_id)::bigint)
ORDER BY c.service_id, c.started_at, c.id;
