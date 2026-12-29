-- name: ResolveAwaitedPrograms :execrows
-- 番組表に戻るのを待つ番組 (設計書 11.4) のうち、待たなくてよくなったものを消す。番組が programs に入ったか、その番組の開始に
-- ほかの番組が放送しているもの (差し替えられて、EPG から消えた) が当たる。
-- チューナーサーバーは番組表を集めている途中で一部の番組だけを返すことがあるので、番組がないだけでは、EPG から消えたとはみなさない。
-- 終了時刻が未定の番組は、いつまで放送するか分からないので、同じ時刻に始まるときだけ、差し替えとみなす。
DELETE FROM awaited_programs a
WHERE EXISTS (
  SELECT 1 FROM programs p
  WHERE p.service_id = a.service_id
    AND (p.event_id = a.event_id OR (p.start_at <= a.start_at AND (p.end_at > a.start_at OR p.start_at = a.start_at)))
);

-- name: DeleteExpiredAwaitedPrograms :execrows
-- 番組表に戻るのを待つ番組のうち、放送が終わったものを消す。終了時刻が未定の番組は、アーカイブへ移す時期 (undecided_before より前に始まったもの) まで、
-- 放送が終わっていないとする (#2321)。
DELETE FROM awaited_programs
WHERE CASE WHEN end_undecided THEN start_at <= @undecided_before ELSE end_at <= @now END;
