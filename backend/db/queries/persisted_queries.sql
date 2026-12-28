-- name: RegisterPersistedQueries :one
-- 対応表をすべて登録し、登録した時刻を返す。登録済みの行は、登録した時刻だけを進める。
-- 並行に登録しても、先に始まった登録が後から書いて時刻を戻さないよう、新しいほうを残す。
-- 行のロックを同じ順番に取ってデッドロックを避けるため、ids は昇順に渡す。
WITH registered AS (
  INSERT INTO persisted_queries (id, body, registered_at)
  SELECT unnest(@ids::text[]), unnest(@bodies::text[]), now()
  ON CONFLICT (id) DO UPDATE
  SET registered_at = GREATEST(persisted_queries.registered_at, EXCLUDED.registered_at)
)
SELECT now()::timestamptz AS registered_at;

-- name: GetPersistedQuery :one
SELECT body, registered_at FROM persisted_queries WHERE id = @id;
