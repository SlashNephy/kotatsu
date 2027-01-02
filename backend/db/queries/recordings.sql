-- name: StartRecording :one
-- 予約の録画を始める。引き継ぎや再開で、すでに録画があれば、それを続ける。新しく始めたかどうかを inserted で返す。
-- 番組の音声の構成と映像の解像度は、始めたときの番組からコピーする。続けるときは、最初にコピーしたものを残す。
-- ジャンルと、一致したルール (最も古いもの) とその名前も、予約からコピーする。予約やルールを消しても、録画を絞れるようにする (#468)。
-- 番組の詳細も予約からコピーする。予約を消しても、録画の画面で番組の詳細を出せるようにする (#1646)。
-- 予約を作ったときの番組名 (reserved_name) もコピーし、録り終えたときに、本来の番組が録画されたかを見分ける (#2908)。
-- DB に届かずに始めた録画を記録するまでに予約を消されていれば、予約のない録画にする。録れたファイルを残すためである。
-- extension_limit_at は、延長の上限 (#3317)。録画中の録画を続けるときは、始めたときのものを残し、終えた録画を録り直すときは、新しくする。
-- recorded_from は、録画ファイルに書き始める時刻。チューニングのために早く開いたストリームは、予定の開始まで破棄するので (#847)、now より後になることがある。
INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, name_normalized, description_normalized,
  start_at, end_at, state, failure_reason, protected, drops, errors, scrambled, audios, video_resolution, genres, extended, rule_id, rule_name, recorded_from, recorded_until, created_at, updated_at,
  reserved_name, extension_limit_at)
SELECT @id, (SELECT res.id FROM reservations res WHERE res.id = @reservation_id), @service_id, @event_id, @name, @description, @name_normalized, @description_normalized,
  @start_at, @end_at, 'recording', NULL,
  false, 0, 0, 0,
  COALESCE((SELECT p.audios FROM programs p WHERE p.service_id = @service_id AND p.event_id = sqlc.narg(event_id)), '[]'::jsonb),
  (SELECT p.video_resolution FROM programs p WHERE p.service_id = @service_id AND p.event_id = sqlc.narg(event_id)),
  COALESCE((SELECT r.genres FROM reservations r WHERE r.id = @reservation_id), '[]'::jsonb),
  COALESCE((SELECT r.extended FROM reservations r WHERE r.id = @reservation_id), '{}'::jsonb),
  m.id, m.name,
  @recorded_from, NULL, @now, @now,
  (SELECT r.reserved_name FROM reservations r WHERE r.id = @reservation_id), sqlc.narg(extension_limit_at)::timestamptz
FROM (SELECT 1) AS one
LEFT JOIN LATERAL (
  SELECT ru.id, ru.name FROM reservation_rules rr JOIN rules ru ON ru.id = rr.rule_id
  WHERE rr.reservation_id = @reservation_id
  ORDER BY ru.created_at, ru.id
  LIMIT 1
) AS m ON true
ON CONFLICT (reservation_id) DO UPDATE SET state = 'recording', failure_reason = NULL, failure_detail = NULL, recorded_until = NULL, updated_at = EXCLUDED.updated_at,
  extension_limit_at = CASE WHEN recordings.state = 'recording' THEN coalesce(recordings.extension_limit_at, EXCLUDED.extension_limit_at) ELSE EXCLUDED.extension_limit_at END
RETURNING sqlc.embed(recordings), (xmax = 0)::boolean AS inserted;

-- name: InsertRecordingRequesters :exec
-- 予約 reservation_id を録る録画に、予約したユーザーを残す (#3274)。誰を予約した人とするかは、予約の通知を受け取る人 (GetReservationAudience) と同じ。
-- 予約が消えているか、予約した人やルールを作った人のアカウントが消えていれば、何も残さない。
INSERT INTO recording_requesters (recording_id, user_id)
SELECT DISTINCT @recording_id::uuid, u.id FROM reservations r
LEFT JOIN reservation_rules rr ON rr.reservation_id = r.id AND r.kind = 'rule'
LEFT JOIN rules ru ON ru.id = rr.rule_id
JOIN users u ON u.id = CASE WHEN r.kind = 'rule' THEN ru.created_by ELSE r.created_by END
WHERE r.id = @reservation_id;

-- name: InsertRecordingFile :exec
-- DB に届かずに後から記録し直すとき、同じファイルを二重に記録しない (#1073)。
-- チューナーは、セグメントを書くストリームを受信していたもの (#1467)。見つけられなければ NULL。
INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, tuner_index, tuner_name, created_at)
VALUES (@id, @recording_id, @kind, @pool_id, @path, 0, @started_at, NULL, sqlc.narg(tuner_index), sqlc.narg(tuner_name), @now)
ON CONFLICT (id) DO NOTHING;

-- name: CloseRecordingFile :exec
-- 書き終えたファイルの大きさと、表す時間の終わりを記録する。
UPDATE recording_files SET size = @size, ended_at = @ended_at WHERE id = @id;

-- name: AddRecordingStats :exec
-- 書き終えたセグメントのドロップ、エラー、スクランブルを、録画の集計に足す。judged_drops は、判定対象のドロップ (設計書 5.3)。
-- DB の応答だけが失われると、同じ書き込みをやり直す。二重に足さないよう、セグメントの PID ごとの集計 (#473) を同じ文で書き、
-- 書いてあれば足さない。
WITH counted AS (
  UPDATE recording_files SET pid_stats = @pid_stats WHERE recording_files.id = @file_id AND pid_stats IS NULL
  RETURNING recording_id
)
UPDATE recordings r SET drops = r.drops + @drops, judged_drops = r.judged_drops + @judged_drops, errors = r.errors + @errors,
  scrambled = r.scrambled + @scrambled, updated_at = @now
FROM counted WHERE r.id = counted.recording_id;

-- name: FinishRecording :exec
-- 録画を state で終える。失敗のエラーの本文 (#1467) は、失敗でなければ NULL を渡して消す。失敗に変わったときは、同じ文で失敗の累計に足す (#960)。すでに失敗の録画を、もう一度失敗で終えても足さない。
-- prev には FOR UPDATE を付けない。付けると、同じ文の UPDATE がその行を飛ばす。同じ録画を同時に終えないことは、呼び出し側が担当の世代のロックで守る。
WITH prev AS (
  SELECT p.state FROM recordings p WHERE p.id = @id
), finished AS (
  UPDATE recordings r SET state = @state, failure_reason = sqlc.narg(failure_reason), failure_detail = sqlc.narg(failure_detail),
    recorded_until = @now, updated_at = @now
  WHERE r.id = @id
  RETURNING r.state, r.failure_reason
)
UPDATE recording_failure_counts c SET count = c.count + 1, last_failed_at = @now
FROM finished, prev
WHERE finished.state = 'failed' AND prev.state <> 'failed' AND c.reason = finished.failure_reason;

-- name: IsRecordingStopRequested :one
-- 録画を終えるときに、ユーザーが録画を中止したか (予約を消したか、無効にしたか) を確認する (設計書 5.5)。
-- 古いバイナリが読めないカラムがあっても終えられるよう (#2195)、使うカラムだけを読む。
SELECT (NOT EXISTS (SELECT 1 FROM reservations WHERE id = @reservation_id AND enabled))::boolean AS stopped;

-- name: StopCancelledRecordings :execrows
-- 「中止」の状態を足す前のバイナリが、録画の取り消しを失敗 (cancelled) として書いた録画を、中止に直す。
-- マイグレーションで直すと、更新の途中で動いている古いバイナリが書いたものが残る。失敗の累計は変えない。
UPDATE recordings SET state = 'stopped', failure_reason = NULL, failure_detail = NULL, updated_at = @now
WHERE state = 'failed' AND failure_reason = 'cancelled';

-- name: LockRecordingFinish :one
-- 録画を終えるときに、すでに終えているかを確認する (#2968)。録画を終えるトランザクションがまだ終わっていなければ、終わるのを待つ。
-- 古いバイナリが読めないカラムがあっても終えられるよう (#2195)、使うカラムだけを読む。
SELECT state, recorded_until FROM recordings WHERE id = @id FOR UPDATE;

-- name: GetRecording :one
SELECT * FROM recordings WHERE id = @id;

-- name: ListRecordingFiles :many
SELECT * FROM recording_files WHERE recording_id = @recording_id ORDER BY started_at, kind, id;

-- name: MarkRecordingProgramLost :exec
UPDATE recordings SET program_lost = true, updated_at = @now WHERE id = @id AND NOT program_lost;

-- name: GetProgramEnd :one
-- 録画中の番組の、今の EPG の終了時刻と、未定かどうか。番組が EPG から消えていれば行を返さない。
-- 放送中に上流から消え、消えた時刻で終わらせた番組 (vanished_at、設計書 3.3) も、消えたものとして行を返さない。
SELECT end_at, end_undecided FROM programs
WHERE service_id = @service_id AND event_id = @event_id AND NOT (vanished_at IS NOT NULL AND end_at = vanished_at);

-- name: InsertRecordingHistory :exec
-- ほかの録画ソフトからインポートした録画履歴を記録する (設計書 4.4)。番組名しか持たないので、概要は空にし、録画は NULL にする。
-- series は、番組名から読んだシリーズ名 (#1499)。
INSERT INTO recording_history (id, service_id, title_key, name, series, imported, start_at, end_at, created_at)
VALUES (@id, @service_id, @title_key, @name, @series::text, true, @start_at, @end_at, @now);

-- name: InsertRecordingHistoryFromRecording :exec
-- 重複の回避に使う録画履歴を、録り終えた録画から記録する (設計書 4.4)。録画を削除しても残す。
-- 同じエピソードをまとめる (#1498) ときにエピソードを読み取れるよう、概要と、番組のシリーズの記述子の話数と、1 つのエピソードに結びついたときの TID と話数もコピーする。
-- 解析し直してスクランブルの警告が変わったときに直せるよう、録画も持つ (#1517)。
-- series は、録画の番組名から読んだシリーズ名。前のエピソードを録らない (#1499) ときに、シリーズ名で検索するのに使う。
-- ドラマの続きの放送 (#1564) で録画済みのエピソードを外せるよう、録画が結びついた TMDB の作品とシーズンとエピソードの番号もコピーする。
INSERT INTO recording_history (
  id, service_id, title_key, name, series, description, series_episode, syobocal_tid, anime_count,
  tmdb_series_id, tmdb_season_number, tmdb_episode_number, imported, start_at, end_at, created_at, recording_id
)
SELECT @id, rec.service_id, @title_key, rec.name, @series::text, rec.description,
  coalesce(
    (SELECT p.series_episode FROM programs p WHERE p.service_id = rec.service_id AND p.event_id = rec.event_id),
    (SELECT pa.series_episode FROM program_archives pa
      WHERE pa.service_id = rec.service_id AND pa.event_id = rec.event_id AND pa.start_at = rec.start_at)
  ),
  a.syobocal_tid, a.count_start, d.tmdb_series_id, d.season_number, d.episode_number,
  false, rec.start_at, rec.end_at, @now, rec.id
FROM recordings rec
LEFT JOIN recording_drama_matches d ON d.recording_id = rec.id
LEFT JOIN LATERAL (
  SELECT min(e.syobocal_tid)::integer AS syobocal_tid, min(e.count_start)::double precision AS count_start
  FROM recording_anime_episodes e
  WHERE e.recording_id = rec.id
  HAVING count(*) = 1 AND min(e.count_start) = min(e.count_end)
) a ON true
WHERE rec.id = @recording_id;

-- name: CountRecordingHistoryByRecording :one
-- 録画 recording_id から記録した録画履歴の数 (#1517)。
SELECT count(*) FROM recording_history WHERE recording_id = @recording_id;

-- name: DeleteRecordingHistoryByRecording :execrows
-- 録画 recording_id から記録した録画履歴を消す (#1517)。スクランブルの警告が付いたら、録画済みとみなさない。
DELETE FROM recording_history WHERE recording_id = @recording_id;

-- name: ListRecordingSegments :many
-- 通知に載せる、録画のセグメントの保存先プールとプール内の相対パス。何も書けなかったセグメントは含めない。
SELECT pool_id, path FROM recording_files
WHERE recording_id = @recording_id AND kind = 'segment' AND size > 0
ORDER BY started_at, id;

-- name: GetRecordingInProgressByReservation :one
-- 予約の、録画中のままの録画。予定の終わりの後に担当を取った mikan が、前の mikan の録画を終えるのに使う (#1073)。
SELECT * FROM recordings WHERE reservation_id = @reservation_id AND state = 'recording';

-- name: GetRecordingOvertime :one
-- 録画中の録画の、延長や繰り下げで決まっている終わり、放送の終わった日時と、番組表の番組の終わり。
-- 予定の終わりの後に担当を取った mikan が、続きを録るかを決めるのに使う。番組表に番組がなければ、番組の終わりは NULL にする。
SELECT rec.overtime_until, rec.broadcast_ended_at, p.end_at AS program_end_at, coalesce(p.end_undecided, false)::boolean AS end_undecided
FROM recordings rec
LEFT JOIN programs p ON p.service_id = rec.service_id AND p.event_id = rec.event_id AND NOT (p.vanished_at IS NOT NULL AND p.end_at = p.vanished_at)
WHERE rec.reservation_id = @reservation_id AND rec.state = 'recording';

-- name: GetRecordingCutOff :one
-- 番組が延長の上限より後ろへ動いたか延びて、上限で止めた録画かどうかと、予約した番組が一度も放送中にならなかったと分かっているか (#3317)。
-- stopped_at は、録画を止めた時刻。
-- EIT[p/f] を読めなかった録画では、放送中になったかは分からないので、never_aired は false にする。
-- 古いバイナリが読めないカラムがあっても録画を終えられるよう (#2195)、使うカラムだけを読む。
SELECT coalesce(end_at > extension_limit_at AND extension_limit_at <= @stopped_at::timestamptz, false)::boolean AS cut_off,
  (broadcast_started_at IS NULL AND (not_broadcast OR waited_for_broadcast))::boolean AS never_aired
FROM recordings WHERE id = @id;

-- name: SetRecordingOvertimeUntil :exec
-- 延長や繰り下げで、予定の終わりを過ぎて録っている録画の、今決まっている終わりを記録する。
UPDATE recordings SET overtime_until = @until, updated_at = @now WHERE id = @id;

-- name: GetRecordingWithService :one
-- 通知に載せる、録画とサービス名。
SELECT sqlc.embed(recordings), s.name AS service_name
FROM recordings
JOIN services s ON s.id = recordings.service_id
WHERE recordings.id = @id;

-- name: ListOpenRecordingFiles :many
-- 録画の、書き終えていないファイル。落ちた mikan が書きかけたまま残したものを、引き継ぐ mikan が閉じる。
SELECT * FROM recording_files WHERE recording_id = @recording_id AND ended_at IS NULL ORDER BY started_at, id;

-- name: SetRecordingGaps :exec
-- 録画の途切れた区間を記録する。録画を終えるときは、セグメントの時間の範囲から求める。インポートした録画では、解析して求める (#2680)。
UPDATE recordings SET gaps = @gaps, updated_at = @now WHERE id = @id;

-- name: SetRecordingGapsAndState :exec
-- 録画のセグメントの記録を消したときに、途切れた区間と、それで決め直した状態を記録する。
UPDATE recordings SET gaps = @gaps, state = @state, updated_at = @now WHERE id = @id;

-- name: LockRecordingState :one
-- 録画の状態を決め直す前に、今の状態を読む。書き換えるまでに状態が変わらないよう、行をロックする。
SELECT state FROM recordings WHERE id = @id FOR UPDATE;

-- name: GetRecordingJudgedDrops :one
-- 録画の状態を決めるための、判定対象のドロップ。古いバイナリが読めないカラムがあっても録画を終えられるよう (#2195)、使うカラムだけを読む。
SELECT judged_drops FROM recordings WHERE id = @id;

-- name: SetRecordingStats :exec
-- 録画を終えた後に解析したドロップ、エラー、スクランブルで、録画の集計を置き換える。
-- 状態は、LockRecordingState で読んだものから domain.RejudgeRecordingState で決め直したものを渡す。
UPDATE recordings SET drops = @drops, judged_drops = @judged_drops, errors = @errors, scrambled = @scrambled,
  state = @state, updated_at = @now
WHERE id = @id;

-- name: GetRecordingJikkyoSource :one
-- 実況の過去ログを取得するための、録画した時間帯とサービス (設計書 7.4)。
SELECT r.recorded_from, r.recorded_until, s.network_id, s.sid
FROM recordings r
JOIN services s ON s.id = r.service_id
WHERE r.id = @id;

-- name: SetRecordingAudiosIfUnknown :exec
-- 録画の音声の構成を、TS の EIT[p/f] から読んだもので埋める。EPG からコピーしたものがあれば、それを残す。
UPDATE recordings SET audios = @audios, updated_at = @now WHERE id = @id AND audios = '[]'::jsonb;

-- name: SetRecordingStreamStructure :exec
-- 録画した TS のストリームの構成を書く (#2790)。
UPDATE recordings SET stream_structure = @stream_structure, updated_at = @now WHERE id = @id;

-- name: SetJoinedRecordingFile :execrows
-- セグメントを 1 つにつないだあとで、最初のセグメントの大きさと、表す時間の終わりを、つないだものにする。
-- 録画が消されて行がなければ 0 を返す。
UPDATE recording_files SET size = @size, ended_at = @ended_at WHERE id = @id;

-- name: InsertRecordingJoinShift :exec
-- セグメントをつないだときの、元のセグメントとつないだファイルのバイトの位置の差を残す (#2398)。つなぐジョブをやり直したら、書き直す。
INSERT INTO recording_join_shifts (file_id, joined_file_id, shift, created_at)
VALUES (@file_id, @joined_file_id, @shift, now())
ON CONFLICT (file_id) DO UPDATE SET joined_file_id = EXCLUDED.joined_file_id, shift = EXCLUDED.shift, created_at = EXCLUDED.created_at;

-- name: GetRecordingJoinShift :one
-- 元のセグメント file_id をつないだファイルと、バイトの位置の差を返す (#2398)。
SELECT f.id, f.pool_id, f.path, f.size, f.started_at, f.ended_at, s.shift
FROM recording_join_shifts s
JOIN recording_files f ON f.id = s.joined_file_id
WHERE s.file_id = @file_id;

-- name: CountRecordingSegments :one
-- 録画のセグメントの記録の数と、そのうち最初のもの first_id の大きさ。つないだ結果が確定したかを確認するのに使う。
SELECT count(*) AS segments, coalesce(max(size) FILTER (WHERE id = @first_id), 0)::bigint AS first_size
FROM recording_files WHERE recording_id = @recording_id AND kind = 'segment' AND size > 0;

-- name: DeleteRecordingFiles :exec
-- 録画ファイルの記録を消す。セグメントを 1 つにつないだあとで、つないだ元のセグメントとインデックスの記録を消すのに使う。
DELETE FROM recording_files WHERE recording_id = @recording_id AND id = ANY(@ids::uuid[]);

-- name: SetRecordingFilePIDStats :exec
-- セグメントの PID ごとの品質の集計を書く (#473)。
UPDATE recording_files SET pid_stats = @pid_stats WHERE id = @id;

-- name: ListFinishedRecordingSegments :many
-- 録画中でない録画のセグメントの記録を、録画を始めた日時の新しい順に返す。ファイルの見つからない録画を探すのに使う。
SELECT r.id AS recording_id, f.id, f.pool_id, f.path
FROM recordings r JOIN recording_files f ON f.recording_id = r.id AND f.kind = 'segment'
WHERE r.state <> 'recording'
ORDER BY r.recorded_from DESC, r.id, f.started_at, f.id;

-- name: ListFinishedRecordingPools :many
-- 録画中でない録画のセグメントを記録したプールの ID を、ID の順に返す。中を確認できないプールを探すのに使う。
SELECT DISTINCT f.pool_id
FROM recordings r JOIN recording_files f ON f.recording_id = r.id AND f.kind = 'segment'
WHERE r.state <> 'recording'
ORDER BY f.pool_id;

-- name: ListAnalyzableRecordingSegments :many
-- 録画中でない録画の、書いたもののあるセグメントを、録画を始めた日時の新しい順、セグメントの始まりの順に返す。
-- 生成ファイルのない録画を探して、解析し直すのに使う (#897)。imported は、EPGStation からインポートした録画かどうか (#2680)。
SELECT r.id AS recording_id, f.id,
  EXISTS (SELECT 1 FROM import_sources i WHERE i.source = 'epgstation' AND i.kind = 'recorded' AND i.target_id = r.id)::boolean AS imported
FROM recordings r JOIN recording_files f ON f.recording_id = r.id AND f.kind = 'segment' AND f.size > 0
WHERE r.state <> 'recording'
ORDER BY r.recorded_from DESC, r.id, f.started_at, f.id;
-- name: ListRecordingFileLocations :many
-- すべての録画ファイルの ID と置き場所を返す。録画中のものも含む。DB にないファイルを探すのに使う。
SELECT id, pool_id, path FROM recording_files;
-- name: ListRecordingsForRename :many
-- ファイル名を付け直す録画と、ファイル名のテンプレートに当てはめる番組とサービスと、録画設定を求めるための予約。
-- 録画中の録画は除く。予約が消えていれば、予約の項目は NULL になる。
SELECT r.id, r.name, r.start_at, r.end_at, r.event_id, s.name AS service_name, s.channel_type, s.channel,
  res.id AS reservation_id, res.kind AS reservation_kind, res.settings AS reservation_settings
FROM recordings r
JOIN services s ON s.id = r.service_id
LEFT JOIN reservations res ON res.id = r.reservation_id
WHERE r.state <> 'recording' AND (sqlc.narg(ids)::uuid[] IS NULL OR r.id = ANY(sqlc.narg(ids)::uuid[]))
ORDER BY r.recorded_from DESC, r.id;

-- name: SetRecordingFilePath :exec
UPDATE recording_files SET path = @path WHERE id = @id;

-- name: LockRecordingFilePath :one
-- ファイルの記録をロックして、パスを読む。コミットの結果が分からないときに、確定したかどうかを確認する (#2968)。
-- 名前を移したトランザクションがまだ終わっていなければ、終わるのを待つ。
SELECT path FROM recording_files WHERE id = @id FOR UPDATE;

-- name: SetRecordingBroadcastStarted :exec
-- 予約した番組が放送中になった日時を、最初の一度だけ記録する。
UPDATE recordings SET broadcast_started_at = @at, updated_at = @at WHERE id = @id AND broadcast_started_at IS NULL;

-- name: SetRecordingBroadcastEnded :exec
-- 予約した番組が放送中でなくなった日時を、最初の一度だけ記録する。
UPDATE recordings SET broadcast_ended_at = @at, updated_at = @at WHERE id = @id AND broadcast_ended_at IS NULL;

-- name: ClearRecordingBroadcastEnded :exec
-- 割り込みから予約した番組に戻ったので、記録した放送の終了を取り消す (#636)。
UPDATE recordings SET broadcast_ended_at = NULL, updated_at = @now WHERE id = @id;

-- name: MarkRecordingWaitedForBroadcast :execrows
-- 番組が遅れて始まるので、それまでに書いたセグメントを消して待つことを記録する (#1046)。消すセグメントのドロップなどは数え直す。
-- 予約した番組がすでに放送中になっていれば、セグメントに番組が入っているので、何もせず 0 を返す。
UPDATE recordings SET waited_for_broadcast = true, drops = 0, judged_drops = 0, errors = 0, scrambled = 0, updated_at = @now
WHERE id = @id AND broadcast_started_at IS NULL;

-- name: DeleteRecordingSegments :many
-- 録画のセグメントの記録を消し、消したファイルを返す (#1046)。ファイルは、呼ぶ側が消す。
DELETE FROM recording_files WHERE recording_id = @recording_id AND kind = 'segment' RETURNING id, pool_id, path;

-- name: SetRecordingRecordedFrom :exec
-- 待った後に書き始めた日時を、実際に録画を始めた日時にする (#1046)。すでにセグメントがあれば (引き継いだ mikan が待ち直したときなど)、
-- 最初のセグメントから録り始めているので、変えない。
UPDATE recordings r SET recorded_from = @at, updated_at = @now
WHERE r.id = @id AND NOT EXISTS (SELECT 1 FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment');

-- name: MoveRecordingRecordedFromBack :exec
-- 録画の開始が遅れて、予定の開始からの分をタイムシフトのバッファからコピーしたとき、コピーした分の始まりを、録り始めた日時にする (#826)。
UPDATE recordings SET recorded_from = LEAST(recorded_from, @at::timestamptz), updated_at = @now WHERE id = @id;

-- name: MarkRecordingNotBroadcast :exec
-- 予約した番組が放送されなかったことと、その時間に放送されていた番組を記録する。
UPDATE recordings SET not_broadcast = true, aired_event_id = sqlc.narg(aired_event_id), updated_at = @now WHERE id = @id;

-- name: GetAiredProgramName :one
-- 予約した番組が放送されなかったときに、その時間に放送されていた番組の名前。番組表か、アーカイブから引く。
-- eventId は日をまたいで使い回されるので、録画の予定の時間 (window_start〜window_end) に重なる番組に絞る。
SELECT name FROM (
  SELECT p.name, p.start_at FROM programs p
  WHERE p.service_id = @service_id AND p.event_id = @event_id AND p.start_at < @window_end::timestamptz AND p.end_at > @window_start::timestamptz
  UNION ALL
  SELECT a.name, a.start_at FROM program_archives a
  WHERE a.service_id = @service_id AND a.event_id = @event_id AND a.start_at < @window_end::timestamptz AND a.end_at > @window_start::timestamptz
) candidates
ORDER BY abs(extract(epoch FROM start_at - @window_start::timestamptz))
LIMIT 1;

-- name: TryLockRecordingJoin :one
-- 録画のセグメントをつなぐ間、ほかの nekonote が同じ録画をつながないよう、セッションの advisory lock を取る。取れなければ false を返す。
SELECT pg_try_advisory_lock(hashtext('kotatsu.segjoin'), hashtext(@recording_id::text)) AS locked;

-- name: TryLockRecordingJoinXact :one
-- TryLockRecordingJoin と同じ録画ごとのロックを、トランザクションの終わりまで取る。取れなければ false を返す。
-- ファイル名の付け直しのように、トランザクションの中でファイルを動かすときに使う (#1721)。
SELECT pg_try_advisory_xact_lock(hashtext('kotatsu.segjoin'), hashtext(@recording_id::text)) AS locked;

-- name: UnlockRecordingJoin :one
SELECT pg_advisory_unlock(hashtext('kotatsu.segjoin'), hashtext(@recording_id::text)) AS unlocked;

-- name: GetStoragePoolThreshold :one
-- プールの容量の閾値。設定していなければ 0 を返す。
SELECT coalesce((SELECT min_free_bytes FROM storage_pools WHERE id = @id), 0)::bigint AS min_free_bytes;

-- name: FailStuckRecordings :many
-- 番組の終わりが before より前に過ぎても「録画中」のままで、録画している担当 (終わっていないもの) もない録画を、失敗にする。
-- 録画していた mikan がいなくなったか、予約を消して担当の行が消えたもので、ほかに録画を終える人がいない (#516)。
-- 録画した時間の終わりは、書いたセグメントの終わりにする。失敗にした録画は、同じ文で失敗の累計に足す (#960)。
-- 失敗にした理由も返し、失敗の通知に使う (#2312)。
-- 予約を消したか無効にした録画は、ユーザーが中止したものなので、失敗ではなく中止にする (設計書 5.5)。失敗の累計には足さない。
WITH failed AS (
  UPDATE recordings r SET
    state = CASE WHEN EXISTS (SELECT 1 FROM reservations res WHERE res.id = r.reservation_id AND res.enabled) THEN 'failed' ELSE 'stopped' END,
    failure_detail = CASE WHEN EXISTS (SELECT 1 FROM reservations res WHERE res.id = r.reservation_id AND res.enabled) THEN r.failure_detail END,
    -- 録画できずに担当を手放した mikan が理由を残していれば、それを使う (#524)。エラーの本文 (#1467) も、残したものをそのまま使う。
    failure_reason = CASE WHEN EXISTS (SELECT 1 FROM reservations res WHERE res.id = r.reservation_id AND res.enabled)
      THEN coalesce(r.failure_reason, 'stream_interrupted') END,
    recorded_until = coalesce(
      (SELECT max(coalesce(f.ended_at, f.started_at)) FROM recording_files f WHERE f.recording_id = r.id AND f.kind = 'segment'),
      r.recorded_from
    ),
    updated_at = @now
  FROM services s
  WHERE s.id = r.service_id
    AND r.state = 'recording'
    -- 番組が翌日へ動いた録画は、延長の上限で終わる (#3317)。
    AND least(r.end_at, r.extension_limit_at) < @before::timestamptz
    AND NOT EXISTS (
      SELECT 1 FROM recording_assignments a WHERE a.reservation_id = r.reservation_id AND a.state <> 'finished'
    )
    -- タイムシフトのバッファから昇格している録画は、nekonote のジョブが終える (#1057)。
    AND NOT EXISTS (SELECT 1 FROM timeshift_promotions p WHERE p.recording_id = r.id)
  RETURNING r.id, r.reservation_id, r.name, r.start_at, r.end_at, s.name AS service_name, r.state, r.failure_reason
), counted AS (
  UPDATE recording_failure_counts c SET count = c.count + f.n, last_failed_at = @now
  FROM (SELECT failure_reason, count(*) AS n FROM failed WHERE state = 'failed' GROUP BY failure_reason) AS f
  WHERE c.reason = f.failure_reason
)
SELECT id, reservation_id, name, start_at, end_at, service_name, state, failure_reason FROM failed;

-- name: InsertMissedRecording :execrows
-- 録り始めなかった予約の録画を、失敗として記録する。mikan が取らなかった担当 (#517、recorder_unavailable) と、
-- チューナーを奪えない EDCB で録りに行かなかった競合した予約 (#1536、tuner_unavailable) に使う。
-- 録画した時間はないので、始まりと終わりを予定の開始にする。
-- 同じ予約の録画がすでにあれば何もせず、0 を返す。記録したときは、同じ文で失敗の累計に足す (#960)。
-- 返す行数は累計の行を更新した数で、記録した録画の数と同じになる (理由の行はマイグレーションが作っておく)。
WITH inserted AS (
  INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, extended, name_normalized, description_normalized,
    start_at, end_at, state, failure_reason, recorded_from, recorded_until, created_at, updated_at)
  VALUES (@id, @reservation_id, @service_id, @event_id, @name, @description, @extended, @name_normalized, @description_normalized,
    @start_at, @end_at, 'failed', @failure_reason,
    @recorded_from, @recorded_from, @now, @now)
  ON CONFLICT (reservation_id) DO NOTHING
  RETURNING failure_reason
)
UPDATE recording_failure_counts c SET count = c.count + 1, last_failed_at = @now::timestamptz
FROM inserted
WHERE c.reason = inserted.failure_reason;

-- name: SetRecordingFailureHint :exec
-- 録画中の録画に、録画できなかった理由とエラーの本文 (#1467) を残す。担当を手放した後、ほかの mikan も録れなければ、この理由で失敗にする (#524)。
UPDATE recordings SET failure_reason = @failure_reason, failure_detail = sqlc.narg(failure_detail), updated_at = @now WHERE id = @id AND state = 'recording';

-- name: UpsertRecordingLiveStats :exec
-- 録画中の録画の、書いているセグメントの様子を書く (#829)。
INSERT INTO recording_live_stats (recording_id, bytes, drops, errors, scrambled, bitrate, updated_at)
VALUES (@recording_id, @bytes, @drops, @errors, @scrambled, @bitrate, @now)
ON CONFLICT (recording_id) DO UPDATE SET
  bytes = excluded.bytes, drops = excluded.drops, errors = excluded.errors, scrambled = excluded.scrambled,
  bitrate = excluded.bitrate, updated_at = excluded.updated_at;

-- name: ResetRecordingLiveStats :exec
-- セグメントを閉じたときに、書いているセグメントの様子を 0 に戻す。閉じたセグメントの数は、録画とファイルに足す。
UPDATE recording_live_stats SET bytes = 0, drops = 0, errors = 0, scrambled = 0, bitrate = 0, updated_at = @now
WHERE recording_id = @recording_id;

-- name: GetRecordingLiveStats :one
-- 録画中の録画の、書いているセグメントの様子を読む。録画を終えていれば、行があっても返さない。
-- since より前に書いたもの (落ちた mikan の録画) も、古い様子を今の値として出さないよう、返さない。
SELECT l.* FROM recording_live_stats l JOIN recordings r ON r.id = l.recording_id
WHERE l.recording_id = @recording_id AND r.state = 'recording' AND l.updated_at > @since;

-- name: InsertPromotedRecording :one
-- タイムシフトのバッファから昇格する、放送の終わった番組の録画を、録画中として記録する (#1057、設計書 5.7)。予約とは結び付けない。
-- nekonote のジョブが、バッファから出力し終えたら完了にする。番組情報は、昇格したときの番組表からコピーする。
INSERT INTO recordings (id, reservation_id, service_id, event_id, name, description, name_normalized, description_normalized,
  start_at, end_at, state, failure_reason, protected, drops, errors, scrambled, audios, video_resolution, genres, extended, rule_id, rule_name, recorded_from, recorded_until, created_at, updated_at)
VALUES (@id, NULL, @service_id, @event_id, @name, @description, @name_normalized, @description_normalized,
  @start_at, @end_at, 'recording', NULL,
  false, 0, 0, 0, @audios, sqlc.narg(video_resolution), @genres, @extended, NULL, NULL, @recorded_from, NULL, @now, @now)
RETURNING *;

-- name: ListRecordingsWithoutNormalized :many
-- 正規化した番組名と概要のカラムがまだない録画を、ID の順に max_count 件返す (#1044)。kotatsu migrate が埋める。
SELECT id, name, description FROM recordings
WHERE name_normalized IS NULL OR description_normalized IS NULL
ORDER BY id
LIMIT @max_count;

-- name: ListRecordingHistoryWithoutSeries :many
-- シリーズ名のカラムがまだない録画履歴を、ID の順に max_count 件返す (#1499)。kotatsu migrate が埋める。
SELECT id, name FROM recording_history
WHERE series IS NULL
ORDER BY id
LIMIT @max_count;

-- name: SetRecordingHistorySeries :batchexec
-- 録画履歴のシリーズ名を書く (#1499)。
UPDATE recording_history SET series = @series WHERE id = @id;

-- name: SetRecordingNormalized :batchexec
-- 録画の正規化した番組名と概要を書く (#1044)。
UPDATE recordings SET name_normalized = @name_normalized, description_normalized = @description_normalized WHERE id = @id;

-- name: GetRecordingSID :one
-- 録画したサービスの、放送のサービス ID。TS の中から、録画したサービスのストリームを選ぶのに使う (#479)。
SELECT s.sid FROM recordings r JOIN services s ON s.id = r.service_id WHERE r.id = @id;

-- name: UpsertRecordingCMDetection :exec
-- 録画の CM の区間を見分けた記録を書く (設計書 6.1、#479)。見分け直したときは、バージョンと日時を置き換える。
INSERT INTO recording_cm_detections (recording_id, detector, detector_version, detected_at, note, video_missing_ms)
VALUES (@recording_id, @detector, @detector_version, @now, @note, @video_missing_ms)
ON CONFLICT (recording_id, detector) DO UPDATE SET detector_version = EXCLUDED.detector_version, detected_at = EXCLUDED.detected_at,
  note = EXCLUDED.note, video_missing_ms = EXCLUDED.video_missing_ms;

-- name: DeleteRecordingCMSections :exec
-- 見分け直す前に、同じ見分け方の CM の区間を消す。
DELETE FROM recording_cm_sections WHERE recording_id = @recording_id AND detector = @detector;

-- name: InsertRecordingCMSection :exec
INSERT INTO recording_cm_sections (recording_id, detector, start_offset_ms, end_offset_ms)
VALUES (@recording_id, @detector, @start_offset_ms, @end_offset_ms);

-- name: ListRecordingCMSections :many
-- 録画の CM の区間を、見分け方 detector のものだけ、始まりの順に返す。
SELECT start_offset_ms, end_offset_ms FROM recording_cm_sections
WHERE recording_id = @recording_id AND detector = @detector
ORDER BY start_offset_ms;

-- name: GetLatestRecordingCMDetection :one
-- 録画の CM の区間を最後に見分け終えた見分け方と、そのバージョンと、日時を返す (#1505)。見分け方を替えても、最後に見分けた結果を使う。見分けていなければ行を返さない。
SELECT detector, detector_version, detected_at, note, video_missing_ms FROM recording_cm_detections WHERE recording_id = @recording_id ORDER BY detected_at DESC, detector LIMIT 1;

-- name: ListLatestRecordingCMDetectionNotes :many
-- 録画ごとに、最後に見分け終えた見分けの、決められなかった理由と映像の欠けの長さを返す (#1508)。録画の一覧のマークに使う。見分けていない録画は返さない。
SELECT DISTINCT ON (recording_id) recording_id, note, video_missing_ms
FROM recording_cm_detections WHERE recording_id = ANY(@recording_ids::uuid[])
ORDER BY recording_id, detected_at DESC, detector;

-- name: ListOutdatedRecordingCMDetections :many
-- 最後に見分け終えた見分けが、見分け方 @detector のバージョン @detector_version より古い録画を、放送の古い順に返す (#1814)。
-- @include_other_detectors なら、ほかの見分け方で最後に見分けた録画も返す。has_material は、@detector の形式のバージョン
-- @material_format_version の材料が残っていて、録画を読み直さずに判定し直せそうかどうか。
SELECT r.id AS recording_id, r.name, r.start_at, d.detector, d.detector_version,
  EXISTS (
    SELECT 1 FROM recording_cm_materials m
    WHERE m.recording_id = d.recording_id AND m.detector = @detector AND m.format_version = @material_format_version
  ) AS has_material
FROM recording_cm_detections d
JOIN recordings r ON r.id = d.recording_id
WHERE NOT EXISTS (
    -- 同じ録画で、後に見分けた見分けがあれば、最後のものではない (GetLatestRecordingCMDetection と同じ並び)。
    SELECT 1 FROM recording_cm_detections n
    WHERE n.recording_id = d.recording_id
      AND (n.detected_at > d.detected_at OR (n.detected_at = d.detected_at AND n.detector < d.detector))
  )
  AND (
    (d.detector = @detector AND d.detector_version < @detector_version)
    OR (@include_other_detectors::boolean AND d.detector <> @detector)
  )
ORDER BY r.start_at, r.id;

-- name: UpsertRecordingCMMaterial :exec
-- 録画の CM の区間を見分けた材料を書く (#1507)。同じ録画と見分け方の材料は置き換える。
INSERT INTO recording_cm_materials (recording_id, detector, format_version, data, created_at)
VALUES (@recording_id, @detector, @format_version, @data, @now)
ON CONFLICT (recording_id, detector) DO UPDATE SET format_version = EXCLUDED.format_version, data = EXCLUDED.data, created_at = EXCLUDED.created_at;

-- name: DeleteRecordingCMMaterial :exec
-- 録画の CM の区間を見分けた材料を消す (#1507)。材料を残せなかった回に、前の材料を使い続けないようにする。
DELETE FROM recording_cm_materials WHERE recording_id = @recording_id AND detector = @detector;

-- name: GetRecordingCMMaterial :one
-- 録画の CM の区間を見分けた材料を返す (#1507)。なければ行を返さない。
SELECT format_version, data FROM recording_cm_materials WHERE recording_id = @recording_id AND detector = @detector;

-- name: ListLiveThumbnailRecordings :many
-- 録画中の代表画像を作り直す録画 (#1236)。録画中で、録り始めてから started_before より前のものを返す。
SELECT id FROM recordings WHERE state = 'recording' AND recorded_from <= @started_before ORDER BY recorded_from, id;

-- name: GetRecordingFileOwner :one
-- プールの中のパスを使っている録画ファイルの、録画と種類を取得する。録画を変換した MP4 を書く前に、ほかのファイルを上書きしないか確認する (#1253)。
SELECT recording_id, kind FROM recording_files WHERE pool_id = @pool_id AND path = @path;

-- name: UpsertTranscodedRecordingFile :execrows
-- 録画を変換した MP4 を、その他のファイルとして記録する (#1253)。変換し直したら、大きさとフレームレート (#1509) を書き直す。
-- ほかの録画のファイルか、セグメントがそのパスを使っていれば、何もせず 0 行を返す。
INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, transcode_frame_rate, created_at)
VALUES (@id, @recording_id, 'other', @pool_id, @path, @size, @started_at, @ended_at, @transcode_frame_rate, @now)
ON CONFLICT (pool_id, path) DO UPDATE SET size = EXCLUDED.size, started_at = EXCLUDED.started_at, ended_at = EXCLUDED.ended_at,
  transcode_frame_rate = EXCLUDED.transcode_frame_rate
WHERE recording_files.recording_id = EXCLUDED.recording_id AND recording_files.kind = 'other';

-- name: UpsertTvtplayChapterFile :execrows
-- TvtPlay のチャプターのファイル (#1737) を、その他のファイルとして記録する。書き直したら、大きさを書き直す。
-- ほかの録画のファイルか、セグメントがそのパスを使っていれば、何もせず 0 行を返す。
INSERT INTO recording_files (id, recording_id, kind, pool_id, path, size, started_at, ended_at, created_at)
VALUES (@id, @recording_id, 'other', @pool_id, @path, @size, @started_at, @ended_at, @now)
ON CONFLICT (pool_id, path) DO UPDATE SET size = EXCLUDED.size, started_at = EXCLUDED.started_at, ended_at = EXCLUDED.ended_at
WHERE recording_files.recording_id = EXCLUDED.recording_id AND recording_files.kind = 'other';

-- name: SetRecordingFileVideo :exec
-- セグメントの映像の形式を書く (#1310)。
UPDATE recording_files SET video = @video WHERE id = @id;

-- name: SetRecordingVideoResolutionFromFile :exec
-- 録画の映像の解像度を、映像から読んだ値にする (#1310)。EPG からコピーした値より、映像から読んだ値を優先する。
-- 録画の最初の、映像の形式を読めたセグメントの値を使うので、それより前に読めたセグメントがあれば変えない。
UPDATE recordings r SET video_resolution = @video_resolution
WHERE r.id = @recording_id AND NOT EXISTS (
  SELECT 1 FROM recording_files f
  WHERE f.recording_id = r.id AND f.video IS NOT NULL AND f.started_at < @started_at
);

-- name: ListRecordingSegmentPIDStats :many
-- 録画のセグメントの PID ごとの品質の集計 (#473)。スクランブルされたまま録れたかを判定するのに使う (#1517)。
-- 集計を記録する前に閉じたセグメントの pid_stats は NULL。
SELECT pid_stats FROM recording_files
WHERE recording_id = @recording_id AND kind = 'segment'
ORDER BY started_at, id;

-- name: SetRecordingScramble :exec
-- スクランブルされたまま録れたかを判定した結果を記録する (設計書 5.5、#1517)。判定しなかったら、割合を NULL にする。
UPDATE recordings SET scrambled_ratio = sqlc.narg(ratio), scramble_warning = @warning, updated_at = @now
WHERE id = @id;

-- name: AdvanceScrambleAlert :one
-- 録画を終えたときの判定を、続けてスクランブルされたままだった録画の数に足す (設計書 6.2、#1517)。
-- scrambled なら 1 足し、そうでなければ 0 に戻す。行をロックするので、管理者に通知するかは、同じトランザクションの中で決める。
INSERT INTO scramble_alerts (id, consecutive, notified_at, updated_at)
VALUES (true, CASE WHEN @scrambled::boolean THEN 1 ELSE 0 END, NULL, @now)
ON CONFLICT (id) DO UPDATE SET
  consecutive = CASE WHEN @scrambled::boolean THEN scramble_alerts.consecutive + 1 ELSE 0 END,
  updated_at = EXCLUDED.updated_at
RETURNING consecutive, notified_at;

-- name: MarkScrambleAlertNotified :exec
-- スクランブルされたまま録れた録画を、管理者に通知した日時を記録する。
UPDATE scramble_alerts SET notified_at = @now, updated_at = @now WHERE id;

-- name: ListTuningOutcomes :many
-- 続けて選局できないチャンネルの判定 (#1519) の材料に、since より後に始めた録画のうち、受信できたもの (完了、ドロップあり、途切れあり) と、
-- 選局を拒否されて失敗したもの (tuning_refused) を、始めた順で返す。中止した録画と、ほかの理由の失敗 (チューナーの空きがないなど) は数えない。
-- 消した録画も、録画履歴 (設計書 4.4) に残っていれば、受信できたものに数える。消した録画を抜くと、その前後の失敗が続いて見えるため。
SELECT outcomes.channel_type::text AS channel_type, outcomes.channel::text AS channel,
  outcomes.recorded_from::timestamptz AS recorded_from, outcomes.received::boolean AS received
FROM (
  SELECT s.channel_type, s.channel, r.recorded_from, r.state <> 'failed' AS received
  FROM recordings r
  JOIN services s ON s.id = r.service_id
  WHERE r.recorded_from >= @since
    AND (r.state IN ('completed', 'completed_with_errors', 'partial') OR (r.state = 'failed' AND r.failure_reason = 'tuning_refused'))
  UNION ALL
  SELECT s.channel_type, s.channel, h.start_at, true
  FROM recording_history h
  JOIN services s ON s.id = h.service_id
  WHERE h.recording_id IS NULL AND NOT h.imported AND h.start_at >= @since
) AS outcomes
ORDER BY outcomes.recorded_from;

-- name: ListRecordingHistoryTitleKeys :many
-- 録画履歴の番組名とキーを、ID が after より後のものから ID の順に max_count 件返す (#1977)。kotatsu migrate がキーを作り直すのに使う。
SELECT id, name, title_key FROM recording_history
WHERE id > @after::uuid
ORDER BY id
LIMIT @max_count;

-- name: SetRecordingHistoryTitleKey :batchexec
-- 録画履歴のキーを書く (#1977)。
UPDATE recording_history SET title_key = @title_key WHERE id = @id;
