-- Query pertama sebagai contoh pola sqlc. Modul lain menyusul per fitur.

-- name: GetOrganization :one
SELECT * FROM organizations WHERE id = $1;

-- name: ListOrganizations :many
SELECT * FROM organizations ORDER BY name;

-- name: NextTicketNumber :one
-- Nomor tiket per PT. Baris organisasi terkunci sampai transaksi selesai,
-- jadi dua tiket yang dibuat bersamaan tidak pernah mendapat nomor sama.
UPDATE organizations
SET ticket_seq = ticket_seq + 1, updated_at = now()
WHERE id = $1
RETURNING code, ticket_seq;
