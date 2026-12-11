-- +goose Up
-- Perbaikan 00009: nama parameter contract_id tertutup kolom tickets.contract_id, sehingga filternya tidak
-- membatasi ke kontrak yang diminta (hasil bisa kosong atau milik kontrak lain). Parameter kini dirujuk sebagai $1.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION contract_quota_used(contract_id uuid) RETURNS numeric LANGUAGE sql STABLE AS $$
    SELECT COALESCE(CASE c.quota_unit WHEN 'hour' THEN sum(t.estimate_hours) ELSE count(t.id) END, 0)
    FROM contracts c
    LEFT JOIN tickets t ON t.contract_id = c.id AND t.counts_against_quota
         AND t.approval_decision = 'approved'
         AND (t.approved_at AT TIME ZONE 'Asia/Jakarta')::date >= contract_quota_start(c)
    WHERE c.id = $1
    GROUP BY c.id, c.quota_unit
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION contract_quota_used(contract_id uuid) RETURNS numeric LANGUAGE sql STABLE AS $$
    SELECT COALESCE(CASE c.quota_unit WHEN 'hour' THEN sum(t.estimate_hours) ELSE count(t.id) END, 0)
    FROM contracts c
    LEFT JOIN tickets t ON t.contract_id = c.id AND t.counts_against_quota
         AND t.approval_decision = 'approved'
         AND (t.approved_at AT TIME ZONE 'Asia/Jakarta')::date >= contract_quota_start(c)
    WHERE c.id = contract_id
    GROUP BY c.id, c.quota_unit
$$;
-- +goose StatementEnd
