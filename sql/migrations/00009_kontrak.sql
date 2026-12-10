-- +goose Up
-- Kontrak per Produk Klien (PRD: Kontrak). Fungsi bantu dipakai API dan pekerja latar.

-- Tanggal hari ini menurut zona waktu kalender kerja utama (bawaan WIB).
-- +goose StatementBegin
CREATE FUNCTION app_today() RETURNS date LANGUAGE sql STABLE AS $$
    SELECT (now() AT TIME ZONE COALESCE(
        (SELECT timezone FROM business_calendars ORDER BY created_at, id LIMIT 1), 'Asia/Jakarta'))::date
$$;
-- +goose StatementEnd

-- Kontrak aktif sebuah Produk Klien pada tanggal tertentu.
-- +goose StatementBegin
CREATE FUNCTION active_contract(cp uuid, on_date date DEFAULT NULL) RETURNS uuid LANGUAGE sql STABLE AS $$
    SELECT id FROM contracts
    WHERE client_product_id = cp AND COALESCE(on_date, app_today()) BETWEEN starts_on AND ends_on
    LIMIT 1
$$;
-- +goose StatementEnd

-- Awal periode kuota berjalan: awal bulan ini (bulanan) atau awal kontrak.
-- +goose StatementBegin
CREATE FUNCTION contract_quota_start(c contracts) RETURNS date LANGUAGE sql STABLE AS $$
    SELECT CASE WHEN c.quota_period = 'monthly'
                THEN greatest(c.starts_on, date_trunc('month', app_today())::date)
                ELSE c.starts_on END
$$;
-- +goose StatementEnd

-- Pemakaian kuota periode berjalan (docs/SKEMA-DATABASE.md: tidak disimpan, dihitung).
-- Satuan tiket: jumlah tiket yang memotong kuota dan disetujui di periode ini; satuan jam: jumlah jam estimasinya.
-- +goose StatementBegin
CREATE FUNCTION contract_quota_used(contract_id uuid) RETURNS numeric LANGUAGE sql STABLE AS $$
    SELECT COALESCE(CASE c.quota_unit WHEN 'hour' THEN sum(t.estimate_hours) ELSE count(t.id) END, 0)
    FROM contracts c
    LEFT JOIN tickets t ON t.contract_id = c.id AND t.counts_against_quota
         AND t.approval_decision = 'approved'
         AND (t.approved_at AT TIME ZONE 'Asia/Jakarta')::date >= contract_quota_start(c)
    WHERE c.id = contract_id
    GROUP BY c.id, c.quota_unit
$$;
-- +goose StatementEnd

-- Pengingat kontrak berakhir yang sudah dikirim (supaya tidak dobel).
CREATE TABLE contract_reminders (
    contract_id uuid NOT NULL REFERENCES contracts (id) ON DELETE CASCADE,
    days_before int NOT NULL,
    sent_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (contract_id, days_before)
);

CREATE INDEX contracts_client_product_idx ON contracts (client_product_id, starts_on DESC);
CREATE INDEX tickets_contract_idx ON tickets (contract_id) WHERE contract_id IS NOT NULL;

INSERT INTO app_settings (key, value) VALUES ('contract.reminder_days', '[30, 7]') ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM app_settings WHERE key = 'contract.reminder_days';
DROP INDEX tickets_contract_idx;
DROP INDEX contracts_client_product_idx;
DROP TABLE contract_reminders;
DROP FUNCTION contract_quota_used(uuid);
DROP FUNCTION contract_quota_start(contracts);
DROP FUNCTION active_contract(uuid, date);
DROP FUNCTION app_today();
