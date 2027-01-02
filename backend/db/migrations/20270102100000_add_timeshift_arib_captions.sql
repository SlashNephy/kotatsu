-- +goose Up
-- create "timeshift_arib_captions" table
CREATE TABLE "timeshift_arib_captions" ("chunk_id" uuid NOT NULL, "extracted_at" timestamptz NOT NULL, "cues" jsonb NOT NULL, PRIMARY KEY ("chunk_id"), CONSTRAINT "timeshift_arib_captions_chunk_id_fkey" FOREIGN KEY ("chunk_id") REFERENCES "timeshift_chunks" ("id") ON UPDATE NO ACTION ON DELETE CASCADE);

-- +goose Down
-- reverse: create "timeshift_arib_captions" table
DROP TABLE "timeshift_arib_captions";
