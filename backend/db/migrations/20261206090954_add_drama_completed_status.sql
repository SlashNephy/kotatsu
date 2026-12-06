-- +goose Up
-- modify "drama_watchlist_entries" table
ALTER TABLE "drama_watchlist_entries" DROP CONSTRAINT "drama_watchlist_entries_status_check", ADD CONSTRAINT "drama_watchlist_entries_status_check" CHECK (status = ANY (ARRAY['watching'::text, 'wanna_watch'::text, 'completed'::text]));

-- +goose Down
-- reverse: modify "drama_watchlist_entries" table
-- 見た作品は、前の状態が分からないので、見ている作品に戻す。
UPDATE "drama_watchlist_entries" SET "status" = 'watching' WHERE "status" = 'completed';
ALTER TABLE "drama_watchlist_entries" DROP CONSTRAINT "drama_watchlist_entries_status_check", ADD CONSTRAINT "drama_watchlist_entries_status_check" CHECK (status = ANY (ARRAY['watching'::text, 'wanna_watch'::text]));
