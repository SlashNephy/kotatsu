-- +goose Up
-- modify "drama_record_connections" table
ALTER TABLE "drama_record_connections" ADD COLUMN "token_refresh_claimed_until" timestamptz NULL;

-- +goose Down
-- reverse: modify "drama_record_connections" table
ALTER TABLE "drama_record_connections" DROP COLUMN "token_refresh_claimed_until";
