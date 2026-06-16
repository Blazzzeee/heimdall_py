-- Heimdall control-plane schema (SQLite).
--
-- This file is the single source of truth for both sqlc code generation and
-- runtime table creation (it is embedded and executed on startup). Keep it to
-- plain, portable DDL — runtime-only settings (PRAGMA foreign_keys, WAL) are
-- applied separately in Go.

CREATE TABLE IF NOT EXISTS nodes (
    id          TEXT    PRIMARY KEY,
    name        TEXT    NOT NULL UNIQUE,
    uuid        TEXT    NOT NULL UNIQUE,
    host        TEXT    NOT NULL,
    status      TEXT    NOT NULL DEFAULT 'UNKNOWN',
    fail_count  INTEGER NOT NULL DEFAULT 0,
    last_seen   TEXT,
    created_at  TEXT    NOT NULL
);

CREATE TABLE IF NOT EXISTS service_instances (
    id              TEXT NOT NULL PRIMARY KEY,
    node_id         TEXT NOT NULL REFERENCES nodes (id) ON DELETE CASCADE,
    name            TEXT NOT NULL,
    service_uuid    TEXT NOT NULL,
    repo_url        TEXT,
    flake           TEXT,
    commands        TEXT,           -- JSON object, e.g. {"deploy":"run-api"}
    healthcheck_url TEXT,
    triggered_by    TEXT,
    status          TEXT NOT NULL DEFAULT 'idle',
    created_at      TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS operations (
    id             TEXT NOT NULL PRIMARY KEY,
    service_id     TEXT REFERENCES service_instances (id) ON DELETE CASCADE,
    type           TEXT NOT NULL,
    status         TEXT NOT NULL DEFAULT 'pending',
    service_name   TEXT,
    version        TEXT,
    target_version TEXT,
    message        TEXT,
    error          TEXT,
    metadata       TEXT,            -- JSON blob of operation metadata
    triggered_by   TEXT,
    started_at     TEXT,
    finished_at    TEXT,
    created_at     TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_services_node      ON service_instances (node_id);
CREATE INDEX IF NOT EXISTS idx_services_name      ON service_instances (name);
CREATE INDEX IF NOT EXISTS idx_operations_service ON operations (service_name);
CREATE INDEX IF NOT EXISTS idx_operations_created ON operations (created_at);
