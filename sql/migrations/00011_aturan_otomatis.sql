-- +goose Up
-- Aturan otomatis (PRD: Aturan otomatis): pengingat Butuh Info dikirim sekali per masa tunggu.
ALTER TABLE tickets ADD COLUMN reminded_at timestamptz;

-- Batas buka ulang dan tutup otomatis memakai waiting_since/resolved_at; indeks untuk pemeriksaan berkala.
CREATE INDEX tickets_auto_rules_idx ON tickets (status, waiting_since) WHERE status IN ('need_info', 'ready_for_uat');

-- +goose Down
DROP INDEX tickets_auto_rules_idx;
ALTER TABLE tickets DROP COLUMN reminded_at;
