-- Feature flag drafts (at most one unpublished draft per app + env).
CREATE SEQUENCE flag_draft_revisions;
CREATE TABLE flag_drafts (
    app_id        TEXT NOT NULL,
    env           TEXT NOT NULL,
    document_json JSONB NOT NULL,
    base_version  BIGINT NOT NULL DEFAULT 0,
    revision      BIGINT NOT NULL,
    updated_by    TEXT NOT NULL DEFAULT '',
    updated_at    TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (app_id, env)
);

-- Immutable versioned feature flag releases.
CREATE TABLE flag_releases (
    app_id        TEXT NOT NULL,
    env           TEXT NOT NULL,
    version       BIGINT NOT NULL,
    document_json JSONB NOT NULL,
    sha256        TEXT NOT NULL,
    comment       TEXT NOT NULL DEFAULT '',
    published_by  TEXT NOT NULL DEFAULT '',
    published_at  TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (app_id, env, version)
);
CREATE INDEX flag_releases_latest_idx ON flag_releases (app_id, env, version DESC);

-- Connected backend replicas reporting their applied flag release version.
CREATE TABLE flag_instances (
    app_id           TEXT NOT NULL,
    env              TEXT NOT NULL,
    instance_id      TEXT NOT NULL,
    service          TEXT NOT NULL DEFAULT '',
    applied_version  BIGINT NOT NULL DEFAULT 0,
    rejected_version BIGINT NOT NULL DEFAULT 0,
    reject_reason    TEXT NOT NULL DEFAULT '',
    sdk_version      TEXT NOT NULL DEFAULT '',
    last_seen_at     TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (app_id, env, instance_id)
);

-- Event schema registry for governance and veto validation.
CREATE TABLE event_schemas (
    app_id      TEXT NOT NULL,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    strict      BOOLEAN NOT NULL DEFAULT false,
    fields_json JSONB NOT NULL DEFAULT '[]',
    updated_at  TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (app_id, name)
);

-- Raw structured product, exposure, and platform events.
CREATE TABLE events (
    app_id          TEXT NOT NULL,
    event_id        TEXT NOT NULL,
    env             TEXT NOT NULL DEFAULT 'prod',
    name            TEXT NOT NULL,
    subject_id      TEXT NOT NULL DEFAULT '',
    anonymous_id    TEXT NOT NULL DEFAULT '',
    org_id          TEXT NOT NULL DEFAULT '',
    source          TEXT NOT NULL DEFAULT '',
    value           DOUBLE PRECISION NULL,
    properties_json JSONB NOT NULL DEFAULT '{}',
    occurred_at     TIMESTAMPTZ NOT NULL,
    received_at     TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (app_id, event_id)
);
CREATE INDEX events_app_env_name_time_idx ON events (app_id, env, name, occurred_at DESC);
CREATE INDEX events_exposure_flag_idx ON events (app_id, env, (properties_json->>'flag'), occurred_at)
    WHERE name = '$mast.exposure';
CREATE INDEX events_occurred_at_idx ON events (occurred_at);
-- The rollup looks for what arrived last; rows are written in this order.
CREATE INDEX events_received_at_idx ON events USING brin (received_at) WITH (pages_per_range = 32, autosummarize = on);

-- Schema/envelope validation failures retained for governance visibility.
CREATE TABLE ingest_errors (
    id           TEXT PRIMARY KEY,
    app_id       TEXT NOT NULL,
    event_id     TEXT NOT NULL DEFAULT '',
    event_name   TEXT NOT NULL DEFAULT '',
    reason       TEXT NOT NULL,
    payload_json JSONB NOT NULL DEFAULT '{}',
    occurred_at  TIMESTAMPTZ NOT NULL
);
CREATE INDEX ingest_errors_app_time_idx ON ingest_errors (app_id, occurred_at, id);
CREATE INDEX ingest_errors_time_idx ON ingest_errors (occurred_at);

-- Pre-login anonymous_id -> authenticated ward subject_id links.
CREATE TABLE identity_aliases (
    app_id       TEXT NOT NULL,
    anonymous_id TEXT NOT NULL,
    subject_id   TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (app_id, anonymous_id)
);

-- Pre-aggregated hourly and daily rollups for lightweight metric series.
CREATE TABLE metric_rollups (
    app_id          TEXT NOT NULL,
    env             TEXT NOT NULL,
    event_name      TEXT NOT NULL,
    granularity     TEXT NOT NULL,
    bucket          TIMESTAMPTZ NOT NULL,
    event_count     BIGINT NOT NULL DEFAULT 0,
    unique_subjects BIGINT NOT NULL DEFAULT 0,
    value_sum       DOUBLE PRECISION NOT NULL DEFAULT 0,
    PRIMARY KEY (app_id, env, event_name, granularity, bucket)
);

-- How far the rollups and the archive got.
CREATE TABLE job_progress (
    job     TEXT PRIMARY KEY,
    done_to TIMESTAMPTZ NOT NULL
);

-- A/B experiment definitions bound to vane split flags.
CREATE TABLE experiments (
    id                TEXT NOT NULL,
    app_id            TEXT NOT NULL,
    env               TEXT NOT NULL,
    name              TEXT NOT NULL,
    hypothesis        TEXT NOT NULL DEFAULT '',
    flag_key          TEXT NOT NULL,
    control_variant   TEXT NOT NULL,
    weights_json      JSONB NOT NULL,
    primary_json      JSONB NOT NULL,
    guardrails_json   JSONB NOT NULL DEFAULT '[]',
    state             TEXT NOT NULL,
    winning_variant   TEXT NOT NULL DEFAULT '',
    conclusion        TEXT NOT NULL DEFAULT '',
    started_at        TIMESTAMPTZ NULL,
    ended_at          TIMESTAMPTZ NULL,
    created_at        TIMESTAMPTZ NOT NULL,
    updated_at        TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (app_id, env, id)
);

-- Cached/finalized experiment statistical snapshots.
CREATE TABLE experiment_results (
    app_id        TEXT NOT NULL,
    env           TEXT NOT NULL,
    experiment_id TEXT NOT NULL,
    results_json  JSONB NOT NULL,
    computed_at   TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (app_id, env, experiment_id)
);

-- The replicas that run, each with a node_id of its own, on which the IDs
-- it makes depend. A row that ran out is of a replica that crashed.
CREATE TABLE nodes (
    id         BIGINT PRIMARY KEY,
    owner      TEXT NOT NULL,
    host       TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
