-- +goose Up
-- SLA berjalan di tiket (PRD: SLA). Target disalin dari paket SLA saat tiket dibuat atau prioritasnya berubah,
-- supaya perubahan paket tidak mengubah tenggat tiket lama. paused_seconds = total jeda dalam satuan waktu kerja
-- (jadi tenggat = tambah_waktu_kerja(started_at, target + paused_seconds)).

ALTER TABLE ticket_sla
    ADD COLUMN started_at              timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN calendar_id             uuid REFERENCES business_calendars (id),
    ADD COLUMN first_response_minutes  int NOT NULL DEFAULT 0,
    ADD COLUMN resolution_minutes      int NOT NULL DEFAULT 0,
    ADD COLUMN around_the_clock        boolean NOT NULL DEFAULT false,
    ADD COLUMN first_response_warn_at  timestamptz,
    ADD COLUMN resolution_warn_at      timestamptz,
    ADD COLUMN first_response_warned   boolean NOT NULL DEFAULT false,
    ADD COLUMN resolution_warned       boolean NOT NULL DEFAULT false;

COMMENT ON COLUMN ticket_sla.paused_seconds IS 'Total jeda dalam detik waktu kerja (bukan jam dinding)';
COMMENT ON COLUMN ticket_sla.warned_at IS 'Tidak dipakai; lihat first_response_warned / resolution_warned';

CREATE INDEX ticket_sla_warn_idx ON ticket_sla (resolution_warn_at) WHERE paused_at IS NULL AND NOT resolution_warned;

-- +goose Down
DROP INDEX ticket_sla_warn_idx;
ALTER TABLE ticket_sla
    DROP COLUMN started_at, DROP COLUMN calendar_id, DROP COLUMN first_response_minutes, DROP COLUMN resolution_minutes,
    DROP COLUMN around_the_clock, DROP COLUMN first_response_warn_at, DROP COLUMN resolution_warn_at,
    DROP COLUMN first_response_warned, DROP COLUMN resolution_warned;
