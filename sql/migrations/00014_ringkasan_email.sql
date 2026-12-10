-- +goose Up
-- Ringkasan email (Fase 3 Tahap 3): harian untuk tim internal, mingguan (Senin) untuk Admin Klien.
-- Tanpa baris = aktif dengan jam kirim bawaan. last_period = tanggal lokal periode terakhir yang sudah diproses
-- (harian: tanggal itu; mingguan: Senin minggu itu), jadi tiap periode hanya dikirim sekali.
CREATE TABLE email_digests (
    user_id      uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    enabled      boolean NOT NULL DEFAULT true,
    send_hour    smallint NOT NULL DEFAULT 8 CHECK (send_hour BETWEEN 0 AND 23),
    last_period  date,
    last_sent_at timestamptz,
    updated_at   timestamptz NOT NULL DEFAULT now()
);

COMMENT ON COLUMN email_digests.send_hour IS 'Jam kirim menurut zona waktu user (users.timezone)';
COMMENT ON COLUMN email_digests.last_sent_at IS 'Waktu email terakhir benar-benar diantrekan (periode kosong tidak mengirim email)';

-- +goose Down
DROP TABLE email_digests;
