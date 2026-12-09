-- +goose Up
-- Kalender kerja, SLA, kontrak, field tambahan produk, kunci widget. Lihat docs/SKEMA-DATABASE.md bagian 2–3.

CREATE TABLE business_calendars (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    name       text NOT NULL UNIQUE,
    timezone   text NOT NULL DEFAULT 'Asia/Jakarta',
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE business_hours (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    calendar_id uuid NOT NULL REFERENCES business_calendars (id) ON DELETE CASCADE,
    weekday     smallint NOT NULL CHECK (weekday BETWEEN 1 AND 7), -- 1 = Senin (ISO)
    opens_at    time NOT NULL,
    closes_at   time NOT NULL,
    CHECK (closes_at > opens_at)
);
CREATE INDEX business_hours_calendar_idx ON business_hours (calendar_id, weekday);

-- calendar_id NULL = berlaku untuk semua kalender (libur nasional).
CREATE TABLE holidays (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    calendar_id uuid REFERENCES business_calendars (id) ON DELETE CASCADE,
    date        date NOT NULL,
    name        text NOT NULL,
    UNIQUE NULLS NOT DISTINCT (calendar_id, date)
);

CREATE TABLE sla_policies (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    name        text NOT NULL UNIQUE,
    calendar_id uuid NOT NULL REFERENCES business_calendars (id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sla_targets (
    sla_policy_id          uuid NOT NULL REFERENCES sla_policies (id) ON DELETE CASCADE,
    priority               text NOT NULL CHECK (priority IN ('low', 'medium', 'high', 'urgent')),
    first_response_minutes int NOT NULL CHECK (first_response_minutes > 0),
    resolution_minutes     int NOT NULL CHECK (resolution_minutes > 0),
    around_the_clock       boolean NOT NULL DEFAULT false,
    PRIMARY KEY (sla_policy_id, priority)
);

CREATE TABLE contracts (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    client_product_id uuid NOT NULL REFERENCES client_products (id),
    kind              text NOT NULL CHECK (kind IN ('warranty', 'maintenance')),
    starts_on         date NOT NULL,
    ends_on           date NOT NULL,
    sla_policy_id     uuid REFERENCES sla_policies (id),
    revision_mode     text NOT NULL DEFAULT 'free' CHECK (revision_mode IN ('free', 'quota', 'paid')),
    quota_unit        text CHECK (quota_unit IN ('ticket', 'hour')),
    quota_amount      numeric(8, 2) CHECK (quota_amount > 0),
    quota_period      text CHECK (quota_period IN ('monthly', 'contract')),
    rate_amount       bigint CHECK (rate_amount >= 0),
    rate_unit         text CHECK (rate_unit IN ('hour', 'ticket')),
    notes             text,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CHECK (ends_on >= starts_on),
    CONSTRAINT contracts_quota_fields CHECK (
        revision_mode <> 'quota' OR (quota_unit IS NOT NULL AND quota_amount IS NOT NULL AND quota_period IS NOT NULL)
    ),
    CONSTRAINT contracts_paid_fields CHECK (
        revision_mode <> 'paid' OR (rate_amount IS NOT NULL AND rate_unit IS NOT NULL)
    ),
    CONSTRAINT contracts_no_overlap EXCLUDE USING gist (
        client_product_id WITH =,
        daterange(starts_on, ends_on, '[]') WITH &&
    )
);

CREATE TABLE product_custom_fields (
    id               uuid PRIMARY KEY DEFAULT uuidv7(),
    product_id       uuid NOT NULL REFERENCES products (id) ON DELETE CASCADE,
    key              text NOT NULL CHECK (key ~ '^[a-z][a-z0-9_]*$'),
    label_id         text NOT NULL,
    label_en         text NOT NULL,
    field_type       text NOT NULL CHECK (field_type IN ('text', 'number', 'date', 'select')),
    options          jsonb,
    required         boolean NOT NULL DEFAULT false,
    applies_to_types text[] NOT NULL DEFAULT '{bug,revision,feature,question}',
    sort_order       int NOT NULL DEFAULT 0,
    active           boolean NOT NULL DEFAULT true,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    UNIQUE (product_id, key),
    CHECK (field_type <> 'select' OR jsonb_typeof(options) = 'array')
);

CREATE TABLE widget_keys (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    client_product_id uuid NOT NULL REFERENCES client_products (id),
    key_prefix        text NOT NULL,
    key_hash          bytea NOT NULL UNIQUE,
    allowed_origins   text[] NOT NULL DEFAULT '{}',
    created_at        timestamptz NOT NULL DEFAULT now(),
    revoked_at        timestamptz
);
CREATE INDEX widget_keys_cp_idx ON widget_keys (client_product_id);

-- +goose Down
DROP TABLE widget_keys;
DROP TABLE product_custom_fields;
DROP TABLE contracts;
DROP TABLE sla_targets;
DROP TABLE sla_policies;
DROP TABLE holidays;
DROP TABLE business_hours;
DROP TABLE business_calendars;
