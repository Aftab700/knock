-- Fresh Knock schema. Add new numbered migrations for future changes.
CREATE TABLE events (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    protocol TEXT NOT NULL,
    kind TEXT NOT NULL,
    host TEXT NOT NULL,
    zone TEXT NOT NULL,
    port INTEGER NOT NULL,
    remote_addr TEXT NOT NULL,
    data JSONB NOT NULL,
    response_raw TEXT
);
CREATE INDEX events_zone_id_idx ON events (zone, id DESC);
CREATE TABLE users (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username TEXT NOT NULL UNIQUE CONSTRAINT users_username_format CHECK (username COLLATE "C" ~ '^[a-z0-9.-]{1,64}$'),
    full_name TEXT NOT NULL DEFAULT '' CONSTRAINT users_full_name_length CHECK (char_length(full_name) <= 200),
    password_hash BYTEA NOT NULL,
    is_administrator BOOLEAN NOT NULL DEFAULT false,
    can_create_zones BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    time_zone TEXT NOT NULL DEFAULT '',
    photo_data BYTEA,
    photo_content_type TEXT NOT NULL DEFAULT '',
    photo_version BIGINT NOT NULL DEFAULT 0
);
CREATE TABLE zones (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    apex TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE zone_members (
    zone_id BIGINT NOT NULL REFERENCES zones(id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role TEXT NOT NULL CHECK (role IN ('reader', 'rule_manager', 'zone_manager')),
    PRIMARY KEY (zone_id, user_id)
);
CREATE TABLE sessions (
    token_hash BYTEA PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX sessions_expires_idx ON sessions (expires_at);
CREATE TABLE rules (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    zone_id BIGINT NOT NULL REFERENCES zones(id) ON DELETE CASCADE,
    protocol TEXT NOT NULL CHECK (protocol IN ('http', 'dns', 'smtp')),
    name TEXT NOT NULL,
    expression TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT true,
    response JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX rules_zone_idx ON rules (zone_id, id DESC);
CREATE UNIQUE INDEX rules_zone_name_unique_idx ON rules (zone_id, lower(btrim(name)));
CREATE TABLE rule_matches (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    zone_id BIGINT NOT NULL REFERENCES zones(id) ON DELETE CASCADE,
    rule_id BIGINT NOT NULL REFERENCES rules(id) ON DELETE CASCADE,
    event_id BIGINT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (rule_id, event_id)
);
CREATE INDEX rule_matches_zone_idx ON rule_matches (zone_id, id DESC);
CREATE INDEX rule_matches_event_idx ON rule_matches (event_id, id);
CREATE TABLE global_templates (
    id TEXT PRIMARY KEY,
    data JSONB NOT NULL,
    deleted BOOLEAN NOT NULL DEFAULT false
);
