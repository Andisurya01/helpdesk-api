-- +goose Up
-- Kalender kerja bawaan: Senin–Jumat 08.00–17.00 WIB. Bisa diubah Super Admin di Pengaturan → SLA dan jam kerja.
-- Aplikasi memakai kalender paling awal sebagai kalender utama.

INSERT INTO business_calendars (name, timezone)
SELECT 'Jam kerja utama', 'Asia/Jakarta'
WHERE NOT EXISTS (SELECT 1 FROM business_calendars);

INSERT INTO business_hours (calendar_id, weekday, opens_at, closes_at)
SELECT c.id, d, '08:00', '17:00'
FROM business_calendars c, generate_series(1, 5) AS d
WHERE c.name = 'Jam kerja utama'
  AND NOT EXISTS (SELECT 1 FROM business_hours h WHERE h.calendar_id = c.id);

-- +goose Down
DELETE FROM business_calendars c
WHERE c.name = 'Jam kerja utama'
  AND NOT EXISTS (SELECT 1 FROM sla_policies p WHERE p.calendar_id = c.id);
