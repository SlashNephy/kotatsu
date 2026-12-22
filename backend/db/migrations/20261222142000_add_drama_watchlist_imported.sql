-- +goose Up
-- modify "drama_watchlist_entries" table
ALTER TABLE "drama_watchlist_entries" ADD COLUMN "imported" boolean NOT NULL DEFAULT false;

-- +goose Down
-- reverse: modify "drama_watchlist_entries" table
ALTER TABLE "drama_watchlist_entries" DROP COLUMN "imported";
