-- +goose Up
-- create "library_anime_matches" table
CREATE TABLE "library_anime_matches" ("service_id" bigint NOT NULL, "start_at" timestamptz NOT NULL, "matched_at" timestamptz NOT NULL, PRIMARY KEY ("service_id", "start_at"));
-- create "library_anime_episodes" table
CREATE TABLE "library_anime_episodes" ("service_id" bigint NOT NULL, "start_at" timestamptz NOT NULL, "position" smallint NOT NULL, "source" text NOT NULL, "syobocal_tid" integer NULL, "syobocal_pid" integer NULL, "count_start" double precision NULL, "count_end" double precision NULL, "subtitle" text NULL, "is_first" boolean NOT NULL, "is_last" boolean NOT NULL, "is_rerun" boolean NOT NULL DEFAULT false, PRIMARY KEY ("service_id", "start_at", "position"), CONSTRAINT "library_anime_episodes_service_id_start_at_fkey" FOREIGN KEY ("service_id", "start_at") REFERENCES "library_anime_matches" ("service_id", "start_at") ON UPDATE NO ACTION ON DELETE CASCADE, CONSTRAINT "library_anime_episodes_source_check" CHECK (source = ANY (ARRAY['syobocal'::text, 'title'::text])));

-- +goose Down
-- reverse: create "library_anime_episodes" table
DROP TABLE "library_anime_episodes";
-- reverse: create "library_anime_matches" table
DROP TABLE "library_anime_matches";
