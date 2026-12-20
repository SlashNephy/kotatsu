-- +goose Up
-- modify "recordings" table
ALTER TABLE "recordings" ADD COLUMN "reserved_name" text NULL;
-- modify "reservations" table
ALTER TABLE "reservations" ADD COLUMN "reserved_name" text NULL;

-- +goose Down
-- reverse: modify "reservations" table
ALTER TABLE "reservations" DROP COLUMN "reserved_name";
-- reverse: modify "recordings" table
ALTER TABLE "recordings" DROP COLUMN "reserved_name";
