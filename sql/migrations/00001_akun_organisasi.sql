-- +goose Up
-- Akun, organisasi (PT), produk, dan akses. Lihat docs/SKEMA-DATABASE.md bagian 1–2.

CREATE EXTENSION IF NOT EXISTS citext;
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE TABLE organizations (
    id                    uuid PRIMARY KEY DEFAULT uuidv7(),
    code                  text NOT NULL UNIQUE CHECK (code ~ '^[A-Z0-9]{2,6}$'),
    name                  text NOT NULL,
    logo_path             text,
    address               text,
    email                 citext,
    phone                 text,
    allowed_email_domains text[] NOT NULL DEFAULT '{}',
    max_users             int CHECK (max_users > 0),
    ticket_seq            int NOT NULL DEFAULT 0,
    status                text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'locked', 'inactive')),
    notes                 text,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE products (
    id                    uuid PRIMARY KEY DEFAULT uuidv7(),
    name                  text NOT NULL,
    slug                  text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    kind                  text NOT NULL CHECK (kind IN ('custom', 'own')),
    owner_organization_id uuid REFERENCES organizations (id),
    description           text,
    archived_at           timestamptz,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT products_custom_owner CHECK ((kind = 'custom') = (owner_organization_id IS NOT NULL))
);

CREATE TABLE users (
    id               uuid PRIMARY KEY DEFAULT uuidv7(),
    email            citext NOT NULL UNIQUE,
    name             text NOT NULL,
    avatar_url       text,
    google_sub       text UNIQUE,
    user_type        text NOT NULL CHECK (user_type IN ('internal', 'client')),
    internal_role    text CHECK (internal_role IN ('super_admin', 'developer')),
    organization_id  uuid REFERENCES organizations (id),
    client_role      text CHECK (client_role IN ('admin', 'member', 'viewer')),
    status           text NOT NULL DEFAULT 'invited' CHECK (status IN ('invited', 'active', 'inactive')),
    locale           text NOT NULL DEFAULT 'id' CHECK (locale IN ('id', 'en')),
    timezone         text NOT NULL DEFAULT 'Asia/Jakarta',
    telegram_chat_id text,
    last_login_at    timestamptz,
    created_by       uuid REFERENCES users (id),
    deactivated_at   timestamptz,
    deactivated_by   uuid REFERENCES users (id),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT users_type_fields CHECK (
        (user_type = 'internal' AND internal_role IS NOT NULL AND organization_id IS NULL AND client_role IS NULL)
        OR
        (user_type = 'client' AND internal_role IS NULL AND organization_id IS NOT NULL AND client_role IS NOT NULL)
    ),
    CONSTRAINT users_telegram_internal_only CHECK (telegram_chat_id IS NULL OR user_type = 'internal')
);
CREATE INDEX users_org_status_idx ON users (organization_id, status);
CREATE INDEX users_org_active_admins_idx ON users (organization_id) WHERE client_role = 'admin' AND status = 'active';

CREATE TABLE client_products (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    organization_id   uuid NOT NULL REFERENCES organizations (id),
    product_id        uuid NOT NULL REFERENCES products (id),
    production_url    text,
    staging_url       text,
    installed_version text,
    go_live_date      date,
    status            text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'inactive')),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    UNIQUE (organization_id, product_id)
);
CREATE INDEX client_products_product_idx ON client_products (product_id);

CREATE TABLE user_product_access (
    user_id           uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    client_product_id uuid NOT NULL REFERENCES client_products (id) ON DELETE CASCADE,
    granted_by        uuid REFERENCES users (id),
    created_at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, client_product_id)
);
CREATE INDEX user_product_access_cp_idx ON user_product_access (client_product_id);

CREATE TABLE internal_access (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id           uuid NOT NULL REFERENCES users (id),
    organization_id   uuid REFERENCES organizations (id),
    client_product_id uuid REFERENCES client_products (id),
    granted_by        uuid REFERENCES users (id),
    created_at        timestamptz NOT NULL DEFAULT now(),
    revoked_at        timestamptz,
    CONSTRAINT internal_access_one_target CHECK (num_nonnulls(organization_id, client_product_id) = 1)
);
CREATE INDEX internal_access_active_idx ON internal_access (user_id) WHERE revoked_at IS NULL;

CREATE TABLE invitations (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash  bytea NOT NULL UNIQUE,
    expires_at  timestamptz NOT NULL,
    accepted_at timestamptz,
    revoked_at  timestamptz,
    sent_by     uuid REFERENCES users (id),
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX invitations_user_idx ON invitations (user_id);

CREATE TABLE login_tokens (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash bytea NOT NULL UNIQUE,
    expires_at timestamptz NOT NULL,
    used_at    timestamptz,
    request_ip inet,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX login_tokens_user_idx ON login_tokens (user_id, created_at DESC);

CREATE TABLE sessions (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash      bytea NOT NULL UNIQUE,
    view_as_user_id uuid REFERENCES users (id),
    ip              inet,
    user_agent      text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    expires_at      timestamptz NOT NULL,
    last_seen_at    timestamptz NOT NULL DEFAULT now(),
    revoked_at      timestamptz
);
CREATE INDEX sessions_user_active_idx ON sessions (user_id) WHERE revoked_at IS NULL;

CREATE TABLE push_subscriptions (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    endpoint     text NOT NULL UNIQUE,
    p256dh       text NOT NULL,
    auth         text NOT NULL,
    user_agent   text,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz
);
CREATE INDEX push_subscriptions_user_idx ON push_subscriptions (user_id);

CREATE TABLE notification_preferences (
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    event_type text NOT NULL,
    channel    text NOT NULL CHECK (channel IN ('email', 'in_app', 'push', 'telegram')),
    enabled    boolean NOT NULL,
    PRIMARY KEY (user_id, event_type, channel)
);

-- +goose Down
DROP TABLE notification_preferences;
DROP TABLE push_subscriptions;
DROP TABLE sessions;
DROP TABLE login_tokens;
DROP TABLE invitations;
DROP TABLE internal_access;
DROP TABLE user_product_access;
DROP TABLE client_products;
DROP TABLE users;
DROP TABLE products;
DROP TABLE organizations;
