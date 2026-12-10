-- +goose Up
-- Fase 2 tahap 7: kolom rahasia dihapus otomatis saat tiket Selesai/Dibatalkan (PRD: Keamanan),
-- dan label diurutkan per nama untuk filter.

-- +goose StatementBegin
CREATE FUNCTION purge_ticket_secrets() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    UPDATE ticket_secrets SET ciphertext = NULL, nonce = NULL, purged_at = now()
    WHERE ticket_id = NEW.id AND purged_at IS NULL;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER tickets_purge_secrets
    AFTER UPDATE OF status ON tickets
    FOR EACH ROW
    WHEN (NEW.status IN ('resolved', 'cancelled') AND OLD.status IS DISTINCT FROM NEW.status)
    EXECUTE FUNCTION purge_ticket_secrets();

CREATE INDEX reply_templates_product_idx ON reply_templates (product_id);

-- +goose Down
DROP INDEX reply_templates_product_idx;
DROP TRIGGER tickets_purge_secrets ON tickets;
DROP FUNCTION purge_ticket_secrets();
