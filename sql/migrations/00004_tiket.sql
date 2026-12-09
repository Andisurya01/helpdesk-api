-- +goose Up
-- Tiket dan semua tabel pendukungnya. Lihat docs/SKEMA-DATABASE.md bagian 3–4.

CREATE TABLE tickets (
    id                      uuid PRIMARY KEY DEFAULT uuidv7(),
    organization_id         uuid NOT NULL REFERENCES organizations (id),
    client_product_id       uuid NOT NULL REFERENCES client_products (id),
    number                  int NOT NULL CHECK (number > 0),
    ticket_no               text NOT NULL UNIQUE,
    type                    text NOT NULL CHECK (type IN ('bug', 'revision', 'feature', 'question')),
    priority                text NOT NULL DEFAULT 'medium' CHECK (priority IN ('low', 'medium', 'high', 'urgent')),
    status                  text NOT NULL DEFAULT 'new' CHECK (status IN (
                                'new', 'triage', 'need_info', 'estimating', 'awaiting_approval',
                                'in_progress', 'in_review', 'ready_for_uat', 'resolved', 'cancelled')),
    title                   text NOT NULL CHECK (length(title) BETWEEN 3 AND 200),
    description             text NOT NULL DEFAULT '',
    environment             text CHECK (environment IN ('production', 'staging')),
    page_url                text,
    steps                   text,
    expected                text,
    actual                  text,
    client_info             jsonb,
    custom_fields           jsonb NOT NULL DEFAULT '{}',
    source                  text NOT NULL DEFAULT 'portal' CHECK (source IN ('portal', 'widget', 'internal')),
    reporter_id             uuid REFERENCES users (id),
    reporter_label          text,
    assignee_id             uuid REFERENCES users (id),
    issue_id                uuid REFERENCES issues (id),
    merged_into_id          uuid REFERENCES tickets (id),
    release_id              uuid REFERENCES releases (id),
    contract_id             uuid REFERENCES contracts (id),
    estimate_hours          numeric(6, 2) CHECK (estimate_hours > 0),
    estimate_amount         bigint CHECK (estimate_amount >= 0),
    estimate_note           text,
    estimated_by            uuid REFERENCES users (id),
    estimated_at            timestamptz,
    counts_against_quota    boolean NOT NULL DEFAULT false,
    over_quota              boolean NOT NULL DEFAULT false,
    approval_decision       text CHECK (approval_decision IN ('approved', 'rejected')),
    approved_by             uuid REFERENCES users (id),
    approved_at             timestamptz,
    approval_note           text,
    affected_count          int NOT NULL DEFAULT 1 CHECK (affected_count >= 1),
    out_of_hours            boolean NOT NULL DEFAULT false,
    resolved_at             timestamptz,
    closed_by               uuid REFERENCES users (id),
    close_reason            text CHECK (close_reason IN (
                                'client_confirmed', 'client_closed', 'developer_resolved', 'auto_uat',
                                'auto_need_info', 'rejected', 'duplicate', 'invalid')),
    reopen_count            int NOT NULL DEFAULT 0,
    deployed_at             timestamptz,
    waiting_since           timestamptz,
    last_public_activity_at timestamptz NOT NULL DEFAULT now(),
    created_at              timestamptz NOT NULL DEFAULT now(),
    updated_at              timestamptz NOT NULL DEFAULT now(),
    search                  tsvector GENERATED ALWAYS AS (
                                to_tsvector('simple', ticket_no || ' ' || title || ' ' || description)
                            ) STORED,
    UNIQUE (organization_id, number),
    CONSTRAINT tickets_reporter_present CHECK (reporter_id IS NOT NULL OR reporter_label IS NOT NULL),
    CONSTRAINT tickets_not_merged_into_self CHECK (merged_into_id IS NULL OR merged_into_id <> id),
    CONSTRAINT tickets_approval_fields CHECK ((approval_decision IS NULL) = (approved_at IS NULL)),
    CONSTRAINT tickets_closed_has_reason CHECK (status NOT IN ('resolved', 'cancelled') OR close_reason IS NOT NULL)
);
CREATE INDEX tickets_portal_idx ON tickets (organization_id, status, last_public_activity_at DESC);
CREATE INDEX tickets_client_product_idx ON tickets (client_product_id, status);
CREATE INDEX tickets_assignee_idx ON tickets (assignee_id, status);
CREATE INDEX tickets_issue_idx ON tickets (issue_id) WHERE issue_id IS NOT NULL;
CREATE INDEX tickets_release_idx ON tickets (release_id) WHERE release_id IS NOT NULL;
CREATE INDEX tickets_waiting_idx ON tickets (waiting_since) WHERE waiting_since IS NOT NULL;
CREATE INDEX tickets_search_idx ON tickets USING gin (search);
CREATE INDEX tickets_title_trgm_idx ON tickets USING gin (title gin_trgm_ops);

CREATE TABLE ticket_sla (
    ticket_id               uuid PRIMARY KEY REFERENCES tickets (id) ON DELETE CASCADE,
    sla_policy_id           uuid NOT NULL REFERENCES sla_policies (id),
    first_response_due_at   timestamptz NOT NULL,
    first_responded_at      timestamptz,
    resolution_due_at       timestamptz NOT NULL,
    paused_at               timestamptz,
    paused_seconds          int NOT NULL DEFAULT 0 CHECK (paused_seconds >= 0),
    warned_at               timestamptz,
    first_response_breached boolean NOT NULL DEFAULT false,
    resolution_breached     boolean NOT NULL DEFAULT false
);
CREATE INDEX ticket_sla_due_idx ON ticket_sla (resolution_due_at) WHERE paused_at IS NULL AND NOT resolution_breached;
CREATE INDEX ticket_sla_first_due_idx ON ticket_sla (first_response_due_at) WHERE first_responded_at IS NULL AND NOT first_response_breached;

CREATE TABLE reply_templates (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    title       text NOT NULL,
    body_id     text NOT NULL,
    body_en     text NOT NULL,
    product_id  uuid REFERENCES products (id),
    sets_status text CHECK (sets_status IN ('need_info', 'in_progress', 'ready_for_uat', 'resolved')),
    shared      boolean NOT NULL DEFAULT true,
    created_by  uuid NOT NULL REFERENCES users (id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ticket_messages (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    ticket_id   uuid NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    author_id   uuid REFERENCES users (id),
    visibility  text NOT NULL CHECK (visibility IN ('public', 'internal')),
    kind        text NOT NULL DEFAULT 'message' CHECK (kind IN ('message', 'system', 'auto_reply', 'git')),
    body        text NOT NULL,
    template_id uuid REFERENCES reply_templates (id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    edited_at   timestamptz,
    deleted_at  timestamptz,
    CONSTRAINT ticket_messages_author CHECK (kind <> 'message' OR author_id IS NOT NULL)
);
CREATE INDEX ticket_messages_ticket_idx ON ticket_messages (ticket_id, created_at);

CREATE TABLE message_mentions (
    message_id uuid NOT NULL REFERENCES ticket_messages (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id),
    PRIMARY KEY (message_id, user_id)
);

CREATE TABLE attachments (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    ticket_id   uuid NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    message_id  uuid REFERENCES ticket_messages (id) ON DELETE CASCADE,
    uploaded_by uuid REFERENCES users (id),
    storage_key text NOT NULL UNIQUE,
    file_name   text NOT NULL,
    mime_type   text NOT NULL,
    size_bytes  bigint NOT NULL CHECK (size_bytes > 0),
    width       int,
    height      int,
    annotated   boolean NOT NULL DEFAULT false,
    visibility  text NOT NULL DEFAULT 'public' CHECK (visibility IN ('public', 'internal')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    deleted_at  timestamptz
);
CREATE INDEX attachments_ticket_idx ON attachments (ticket_id);

CREATE TABLE ticket_secrets (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    ticket_id   uuid NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    label       text NOT NULL,
    ciphertext  bytea,
    nonce       bytea,
    key_version int NOT NULL,
    created_by  uuid NOT NULL REFERENCES users (id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    purged_at   timestamptz,
    CONSTRAINT ticket_secrets_purge CHECK (
        (purged_at IS NULL AND ciphertext IS NOT NULL AND nonce IS NOT NULL)
        OR (purged_at IS NOT NULL AND ciphertext IS NULL AND nonce IS NULL)
    )
);
CREATE INDEX ticket_secrets_ticket_idx ON ticket_secrets (ticket_id);

CREATE TABLE ticket_events (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    ticket_id         uuid NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    actor_id          uuid REFERENCES users (id),
    event_type        text NOT NULL,
    old_value         jsonb,
    new_value         jsonb,
    visible_to_client boolean NOT NULL DEFAULT false,
    created_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ticket_events_ticket_idx ON ticket_events (ticket_id, created_at);

CREATE TABLE ticket_watchers (
    ticket_id  uuid NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id),
    source     text NOT NULL DEFAULT 'manual' CHECK (source IN ('manual', 'affected', 'merged', 'mention')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (ticket_id, user_id)
);
CREATE INDEX ticket_watchers_user_idx ON ticket_watchers (user_id);

CREATE TABLE ticket_links (
    ticket_id         uuid NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    related_ticket_id uuid NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    link_type         text NOT NULL CHECK (link_type IN ('related', 'follow_up_of')),
    created_by        uuid REFERENCES users (id),
    created_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (ticket_id, related_ticket_id, link_type),
    CHECK (ticket_id <> related_ticket_id)
);

CREATE TABLE labels (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    name       text NOT NULL UNIQUE,
    color      text,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE ticket_labels (
    ticket_id uuid NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    label_id  uuid NOT NULL REFERENCES labels (id) ON DELETE CASCADE,
    PRIMARY KEY (ticket_id, label_id)
);
CREATE INDEX ticket_labels_label_idx ON ticket_labels (label_id);

CREATE TABLE ticket_ratings (
    ticket_id  uuid PRIMARY KEY REFERENCES tickets (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id),
    value      text NOT NULL CHECK (value IN ('up', 'down')),
    comment    text,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE time_logs (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    ticket_id  uuid NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id),
    work_date  date NOT NULL,
    minutes    int NOT NULL CHECK (minutes > 0 AND minutes <= 24 * 60),
    note       text,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX time_logs_ticket_idx ON time_logs (ticket_id);
CREATE INDEX time_logs_user_date_idx ON time_logs (user_id, work_date);

CREATE TABLE git_references (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    ticket_id  uuid NOT NULL REFERENCES tickets (id) ON DELETE CASCADE,
    provider   text NOT NULL,
    repository text NOT NULL,
    ref_type   text NOT NULL CHECK (ref_type IN ('commit', 'pull_request')),
    ref        text NOT NULL,
    url        text,
    title      text,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (ticket_id, provider, repository, ref)
);

-- +goose Down
DROP TABLE git_references;
DROP TABLE time_logs;
DROP TABLE ticket_ratings;
DROP TABLE ticket_labels;
DROP TABLE labels;
DROP TABLE ticket_links;
DROP TABLE ticket_watchers;
DROP TABLE ticket_events;
DROP TABLE ticket_secrets;
DROP TABLE attachments;
DROP TABLE message_mentions;
DROP TABLE ticket_messages;
DROP TABLE reply_templates;
DROP TABLE ticket_sla;
DROP TABLE tickets;
