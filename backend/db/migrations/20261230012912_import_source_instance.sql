-- +goose Up
-- modify "import_sources" table
ALTER TABLE "import_sources" DROP CONSTRAINT "import_sources_pkey", ADD COLUMN "instance" text NOT NULL DEFAULT '', ADD PRIMARY KEY ("source", "instance", "kind", "source_id");

-- +goose Down
-- reverse: modify "import_sources" table
ALTER TABLE "import_sources" DROP CONSTRAINT "import_sources_pkey", DROP COLUMN "instance", ADD PRIMARY KEY ("source", "kind", "source_id");
