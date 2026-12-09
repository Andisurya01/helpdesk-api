-- +goose Up
-- Issue induk dan rilis. Lihat docs/SKEMA-DATABASE.md bagian 4–5.

CREATE TABLE issues (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    product_id  uuid NOT NULL REFERENCES products (id),
    title       text NOT NULL,
    description text,
    status      text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'resolved')),
    created_by  uuid NOT NULL REFERENCES users (id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    resolved_at timestamptz,
    resolved_by uuid REFERENCES users (id),
    CHECK ((status = 'resolved') = (resolved_at IS NOT NULL))
);
CREATE INDEX issues_product_status_idx ON issues (product_id, status);

CREATE TABLE releases (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    product_id uuid NOT NULL REFERENCES products (id),
    version    text NOT NULL,
    notes_id   text,
    notes_en   text,
    status     text NOT NULL DEFAULT 'planned' CHECK (status IN ('planned', 'staging', 'released')),
    created_by uuid NOT NULL REFERENCES users (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (product_id, version)
);

CREATE TABLE release_deployments (
    release_id        uuid NOT NULL REFERENCES releases (id) ON DELETE CASCADE,
    client_product_id uuid NOT NULL REFERENCES client_products (id),
    deployed_at       timestamptz NOT NULL DEFAULT now(),
    deployed_by       uuid NOT NULL REFERENCES users (id),
    PRIMARY KEY (release_id, client_product_id)
);
CREATE INDEX release_deployments_cp_idx ON release_deployments (client_product_id, deployed_at DESC);

-- +goose Down
DROP TABLE release_deployments;
DROP TABLE releases;
DROP TABLE issues;
