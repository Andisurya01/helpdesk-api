-- +goose Up
-- Kunci widget (Fase 4 Tahap 1). Kunci publik tetap disimpan sebagai hash (dicari lewat hash).
-- Rahasia tanda tangan identitas harus bisa dibaca server untuk memeriksa userHash, jadi dienkripsi
-- (AES-256-GCM via internal/secretbox, AAD = id kunci), bukan di-hash.
ALTER TABLE widget_keys
    ADD COLUMN label              text,
    ADD COLUMN secret_cipher      bytea,
    ADD COLUMN secret_nonce       bytea,
    ADD COLUMN secret_key_version smallint,
    ADD COLUMN created_by         uuid REFERENCES users (id),
    ADD COLUMN last_used_at       timestamptz;

COMMENT ON COLUMN widget_keys.secret_cipher IS 'Rahasia tanda tangan userHash, terenkripsi; NULL = semua laporan dianggap tanpa tanda tangan';
COMMENT ON COLUMN widget_keys.last_used_at IS 'Laporan terakhir yang diterima lewat kunci ini';

-- +goose Down
ALTER TABLE widget_keys
    DROP COLUMN last_used_at,
    DROP COLUMN created_by,
    DROP COLUMN secret_key_version,
    DROP COLUMN secret_nonce,
    DROP COLUMN secret_cipher,
    DROP COLUMN label;
