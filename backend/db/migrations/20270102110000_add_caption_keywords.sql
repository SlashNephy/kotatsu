-- +goose Up
-- modify "recording_arib_captions" table
ALTER TABLE "recording_arib_captions" ADD COLUMN "scenes_matched_at" timestamptz NULL;
-- 足す前からある字幕は、字幕キーワードを登録する前に書いたものなので、照合したことにする。
UPDATE "recording_arib_captions" SET "scenes_matched_at" = "extracted_at";
-- create index "recording_arib_captions_scenes_unmatched_idx" to table: "recording_arib_captions"
CREATE INDEX "recording_arib_captions_scenes_unmatched_idx" ON "recording_arib_captions" ("recording_id") WHERE (scenes_matched_at IS DISTINCT FROM extracted_at);
-- modify "recording_auto_captions" table
ALTER TABLE "recording_auto_captions" ADD COLUMN "scenes_matched_at" timestamptz NULL;
-- 足す前からある字幕は、字幕キーワードを登録する前に書いたものなので、照合したことにする。
UPDATE "recording_auto_captions" SET "scenes_matched_at" = "generated_at";
-- create index "recording_auto_captions_scenes_unmatched_idx" to table: "recording_auto_captions"
CREATE INDEX "recording_auto_captions_scenes_unmatched_idx" ON "recording_auto_captions" ("recording_id") WHERE (scenes_matched_at IS DISTINCT FROM generated_at);
-- modify "timeshift_arib_captions" table
ALTER TABLE "timeshift_arib_captions" ADD COLUMN "scenes_matched_at" timestamptz NULL;
-- 足す前からある字幕は、字幕キーワードを登録する前に書いたものなので、照合したことにする。
UPDATE "timeshift_arib_captions" SET "scenes_matched_at" = "extracted_at";
-- create index "timeshift_arib_captions_scenes_unmatched_idx" to table: "timeshift_arib_captions"
CREATE INDEX "timeshift_arib_captions_scenes_unmatched_idx" ON "timeshift_arib_captions" ("chunk_id") WHERE (scenes_matched_at IS DISTINCT FROM extracted_at);
-- create "caption_keywords" table
CREATE TABLE "caption_keywords" ("id" uuid NOT NULL, "user_id" uuid NOT NULL, "text" text NOT NULL, "regexp" boolean NOT NULL, "case_sensitive" boolean NOT NULL, "service_ids" bigint[] NOT NULL, "created_at" timestamptz NOT NULL, "updated_at" timestamptz NOT NULL, PRIMARY KEY ("id"), CONSTRAINT "caption_keywords_user_id_fkey" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE CASCADE);
-- create index "caption_keywords_user_id_created_at_idx" to table: "caption_keywords"
CREATE INDEX "caption_keywords_user_id_created_at_idx" ON "caption_keywords" ("user_id", "created_at", "id");
-- create "caption_scenes" table
CREATE TABLE "caption_scenes" ("id" uuid NOT NULL, "keyword_id" uuid NOT NULL, "recording_id" uuid NULL, "chunk_id" uuid NULL, "source" text NOT NULL, "service_id" bigint NOT NULL, "from_at" timestamptz NOT NULL, "to_at" timestamptz NOT NULL, "text" text NOT NULL, "text_before" text NOT NULL, "text_after" text NOT NULL, "created_at" timestamptz NOT NULL, PRIMARY KEY ("id"), CONSTRAINT "caption_scenes_chunk_id_fkey" FOREIGN KEY ("chunk_id") REFERENCES "timeshift_chunks" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, CONSTRAINT "caption_scenes_keyword_id_fkey" FOREIGN KEY ("keyword_id") REFERENCES "caption_keywords" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, CONSTRAINT "caption_scenes_recording_id_fkey" FOREIGN KEY ("recording_id") REFERENCES "recordings" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, CONSTRAINT "caption_scenes_service_id_fkey" FOREIGN KEY ("service_id") REFERENCES "services" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, CONSTRAINT "caption_scenes_check" CHECK (num_nonnulls(recording_id, chunk_id) = 1), CONSTRAINT "caption_scenes_source_check" CHECK (source = ANY (ARRAY['arib'::text, 'auto'::text])));
-- create index "caption_scenes_chunk_id_idx" to table: "caption_scenes"
CREATE INDEX "caption_scenes_chunk_id_idx" ON "caption_scenes" ("chunk_id") WHERE (chunk_id IS NOT NULL);
-- create index "caption_scenes_keyword_id_from_at_idx" to table: "caption_scenes"
CREATE INDEX "caption_scenes_keyword_id_from_at_idx" ON "caption_scenes" ("keyword_id", "from_at" DESC, "id" DESC);
-- create index "caption_scenes_recording_id_idx" to table: "caption_scenes"
CREATE INDEX "caption_scenes_recording_id_idx" ON "caption_scenes" ("recording_id") WHERE (recording_id IS NOT NULL);

-- +goose Down
-- reverse: create index "caption_scenes_recording_id_idx" to table: "caption_scenes"
DROP INDEX "caption_scenes_recording_id_idx";
-- reverse: create index "caption_scenes_keyword_id_from_at_idx" to table: "caption_scenes"
DROP INDEX "caption_scenes_keyword_id_from_at_idx";
-- reverse: create index "caption_scenes_chunk_id_idx" to table: "caption_scenes"
DROP INDEX "caption_scenes_chunk_id_idx";
-- reverse: create "caption_scenes" table
DROP TABLE "caption_scenes";
-- reverse: create index "caption_keywords_user_id_created_at_idx" to table: "caption_keywords"
DROP INDEX "caption_keywords_user_id_created_at_idx";
-- reverse: create "caption_keywords" table
DROP TABLE "caption_keywords";
-- reverse: create index "timeshift_arib_captions_scenes_unmatched_idx" to table: "timeshift_arib_captions"
DROP INDEX "timeshift_arib_captions_scenes_unmatched_idx";
-- reverse: modify "timeshift_arib_captions" table
ALTER TABLE "timeshift_arib_captions" DROP COLUMN "scenes_matched_at";
-- reverse: create index "recording_auto_captions_scenes_unmatched_idx" to table: "recording_auto_captions"
DROP INDEX "recording_auto_captions_scenes_unmatched_idx";
-- reverse: modify "recording_auto_captions" table
ALTER TABLE "recording_auto_captions" DROP COLUMN "scenes_matched_at";
-- reverse: create index "recording_arib_captions_scenes_unmatched_idx" to table: "recording_arib_captions"
DROP INDEX "recording_arib_captions_scenes_unmatched_idx";
-- reverse: modify "recording_arib_captions" table
ALTER TABLE "recording_arib_captions" DROP COLUMN "scenes_matched_at";
