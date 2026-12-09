-- +goose Up
-- Satu sumber aturan "siapa boleh melihat Produk Klien mana" (PRD: Matriks wewenang, Akses Developer).
-- Semua query tiket menyaring dengan fungsi ini, jadi isolasi antar PT tidak bergantung pada tiap handler.
--
--   Super Admin  : semua Produk Klien
--   Developer    : PT atau Produk Klien yang ditugaskan (internal_access yang belum dicabut)
--   Admin Klien  : semua Produk Klien milik PT-nya
--   Anggota/Pemantau : hanya Produk Klien yang diberikan (user_product_access)
-- User nonaktif dan klien dari PT yang tidak aktif tidak melihat apa pun.

-- +goose StatementBegin
CREATE FUNCTION visible_client_products(p_user uuid) RETURNS SETOF uuid
LANGUAGE sql STABLE AS $$
    SELECT cp.id
    FROM users u
    JOIN client_products cp ON true
    JOIN organizations o ON o.id = cp.organization_id
    WHERE u.id = p_user
      AND u.status = 'active'
      AND (
            (u.user_type = 'internal' AND u.internal_role = 'super_admin')
         OR (u.user_type = 'internal' AND u.internal_role = 'developer' AND EXISTS (
                SELECT 1 FROM internal_access ia
                WHERE ia.user_id = u.id
                  AND ia.revoked_at IS NULL
                  AND (ia.client_product_id = cp.id OR ia.organization_id = cp.organization_id)))
         OR (u.user_type = 'client'
             AND cp.organization_id = u.organization_id
             AND o.status = 'active'
             AND (u.client_role = 'admin' OR EXISTS (
                    SELECT 1 FROM user_product_access upa
                    WHERE upa.user_id = u.id AND upa.client_product_id = cp.id)))
      )
$$;
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION visible_client_products(uuid);
