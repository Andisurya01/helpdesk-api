-- +goose Up
-- Pengumuman, knowledge base, notifikasi, antrean kerja, audit, pengaturan. Lihat docs/SKEMA-DATABASE.md bagian 6–7.

CREATE TABLE announcements (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    kind              text NOT NULL CHECK (kind IN ('incident', 'maintenance', 'info')),
    product_id        uuid REFERENCES products (id),
    client_product_id uuid REFERENCES client_products (id),
    title_id          text NOT NULL,
    title_en          text NOT NULL,
    body_id           text NOT NULL DEFAULT '',
    body_en           text NOT NULL DEFAULT '',
    starts_at         timestamptz NOT NULL DEFAULT now(),
    ends_at           timestamptz,
    closed_at         timestamptz,
    created_by        uuid NOT NULL REFERENCES users (id),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT announcements_one_scope CHECK (num_nonnulls(product_id, client_product_id) = 1),
    CHECK (ends_at IS NULL OR ends_at > starts_at)
);
CREATE INDEX announcements_product_idx ON announcements (product_id, starts_at) WHERE closed_at IS NULL;
CREATE INDEX announcements_cp_idx ON announcements (client_product_id, starts_at) WHERE closed_at IS NULL;

CREATE TABLE kb_articles (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    product_id        uuid REFERENCES products (id),
    visibility        text NOT NULL DEFAULT 'public' CHECK (visibility IN ('public', 'internal')),
    locale            text NOT NULL DEFAULT 'id' CHECK (locale IN ('id', 'en')),
    translation_of_id uuid REFERENCES kb_articles (id),
    title             text NOT NULL,
    slug              text NOT NULL,
    body              text NOT NULL,
    status            text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published')),
    source_ticket_id  uuid REFERENCES tickets (id),
    created_by        uuid NOT NULL REFERENCES users (id),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    search            tsvector GENERATED ALWAYS AS (to_tsvector('simple', title || ' ' || body)) STORED,
    UNIQUE (locale, slug)
);
CREATE INDEX kb_articles_search_idx ON kb_articles USING gin (search);

CREATE TABLE notifications (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    organization_id uuid REFERENCES organizations (id),
    ticket_id       uuid REFERENCES tickets (id) ON DELETE CASCADE,
    event_type      text NOT NULL,
    payload         jsonb NOT NULL DEFAULT '{}',
    read_at         timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX notifications_user_idx ON notifications (user_id, created_at DESC);
CREATE INDEX notifications_user_unread_idx ON notifications (user_id) WHERE read_at IS NULL;

CREATE TABLE jobs (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    kind         text NOT NULL,
    payload      jsonb NOT NULL DEFAULT '{}',
    dedupe_key   text,
    run_at       timestamptz NOT NULL DEFAULT now(),
    attempts     int NOT NULL DEFAULT 0,
    max_attempts int NOT NULL DEFAULT 5 CHECK (max_attempts > 0),
    locked_at    timestamptz,
    locked_by    text,
    done_at      timestamptz,
    failed_at    timestamptz,
    last_error   text,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX jobs_ready_idx ON jobs (run_at) WHERE done_at IS NULL AND failed_at IS NULL;
CREATE UNIQUE INDEX jobs_dedupe_pending_idx ON jobs (dedupe_key) WHERE dedupe_key IS NOT NULL AND done_at IS NULL AND failed_at IS NULL;

CREATE TABLE audit_logs (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    actor_id        uuid REFERENCES users (id),
    view_as_user_id uuid REFERENCES users (id),
    organization_id uuid REFERENCES organizations (id),
    action          text NOT NULL,
    target_type     text,
    target_id       uuid,
    details         jsonb NOT NULL DEFAULT '{}',
    ip              inet,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX audit_logs_org_idx ON audit_logs (organization_id, created_at DESC);
CREATE INDEX audit_logs_actor_idx ON audit_logs (actor_id, created_at DESC);

-- Audit log hanya boleh ditambah.
-- +goose StatementBegin
CREATE FUNCTION audit_logs_append_only() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit_logs hanya boleh ditambah (%)', TG_OP;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER audit_logs_no_update_delete
    BEFORE UPDATE OR DELETE ON audit_logs
    FOR EACH ROW EXECUTE FUNCTION audit_logs_append_only();

CREATE TABLE app_settings (
    key        text PRIMARY KEY,
    value      jsonb NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Nilai bawaan dari PRD (bagian "Aturan otomatis" dan "Keamanan").
INSERT INTO app_settings (key, value) VALUES
    ('auto.need_info_reminder_days',    '2'),
    ('auto.need_info_close_days',       '7'),
    ('auto.uat_close_days',             '5'),
    ('auto.reopen_window_days',         '14'),
    ('auto.out_of_hours_reply',         'true'),
    ('notify.email_batch_minutes',      '5'),
    ('upload.max_file_mb',              '20'),
    ('auth.magic_link_minutes',         '15'),
    ('auth.invitation_days',            '7');

-- +goose Down
DROP TABLE app_settings;
DROP TRIGGER audit_logs_no_update_delete ON audit_logs;
DROP FUNCTION audit_logs_append_only();
DROP TABLE audit_logs;
DROP TABLE jobs;
DROP TABLE notifications;
DROP TABLE kb_articles;
DROP TABLE announcements;
