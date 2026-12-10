-- +goose Up
-- Knowledge base (Fase 4 Tahap 4). Tabel kb_articles sudah ada sejak 00005; di sini ditambah siapa yang terakhir
-- mengubah, kapan terbit, pasangan terjemahan yang aman dihapus, dan satu terjemahan per artikel sumber.
ALTER TABLE kb_articles
    ADD COLUMN updated_by   uuid REFERENCES users (id),
    ADD COLUMN published_at timestamptz;

ALTER TABLE kb_articles DROP CONSTRAINT kb_articles_translation_of_id_fkey;
ALTER TABLE kb_articles ADD CONSTRAINT kb_articles_translation_of_id_fkey
    FOREIGN KEY (translation_of_id) REFERENCES kb_articles (id) ON DELETE SET NULL;

CREATE UNIQUE INDEX kb_articles_translation_idx ON kb_articles (translation_of_id) WHERE translation_of_id IS NOT NULL;
CREATE INDEX kb_articles_product_idx ON kb_articles (product_id, status);
CREATE INDEX kb_articles_source_ticket_idx ON kb_articles (source_ticket_id) WHERE source_ticket_id IS NOT NULL;

COMMENT ON COLUMN kb_articles.translation_of_id IS 'Artikel sumber bila ini terjemahannya (id ↔ en); maksimal satu terjemahan per sumber';
COMMENT ON COLUMN kb_articles.published_at IS 'Terbit terakhir; NULL bila belum pernah terbit';

-- +goose Down
DROP INDEX kb_articles_source_ticket_idx;
DROP INDEX kb_articles_product_idx;
DROP INDEX kb_articles_translation_idx;
ALTER TABLE kb_articles DROP CONSTRAINT kb_articles_translation_of_id_fkey;
ALTER TABLE kb_articles ADD CONSTRAINT kb_articles_translation_of_id_fkey
    FOREIGN KEY (translation_of_id) REFERENCES kb_articles (id);
ALTER TABLE kb_articles
    DROP COLUMN published_at,
    DROP COLUMN updated_by;
