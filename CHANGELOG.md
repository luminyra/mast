# Changelog

All notable changes to mast are documented in this file.

## Unreleased

### Added

- Initial mast service: multi-app feature flag & experiment control plane (`vane`), event ingestion with schema validation (`veto`) and PII redaction, experiment attribution and statistical analysis (two-proportion z-test, Welch's t-test, SRM chi-square check), PostgreSQL persistence (`cask`), audit trail (`wake`), NATS/Webhook outbound (`dove`/`hail`), S3/R2/MinIO archival (`silo`), edge HTTP endpoints (`/v1/snapshot`, `/v1/events`), Luminyra platform NATS event consumers, Go SDK (`mast/sdk`), and web console (`mast/web`).
- Console endpoints: `GET /v1/login` names the ward that signs operators in, `GET /v1/me` the caller, their role and apps, and `GET /v1/apps/{app_id}/settings` how the service is set up, without secrets.
- `auth.console_app`: the ward app of the web console. Its `viewer`, `editor` and `publisher` roles hold in every app mast serves.

### Changed

- The web console is rebuilt to match ward's, quay's and weir's. It signs in at ward instead of taking a pasted key, and covers what the API offers: editing flags as a form or JSON, reviewing and discarding the draft, comparing and rolling back releases, trying flags out, creating, running and concluding experiments with guardrails and interval charts, event trends and schemas, rejected events, instances, the audit log and the service's settings. English and Chinese, light and dark, desktop and phone.

### Fixed

- An environment without a release or a draft reads as empty on PostgreSQL instead of failing with 404, so the first release can be published. Set `MAST_TEST_DATABASE_URL` to run the persistence tests against a disposable database.
- The webhook queue, event outbox and rate limit tables are created at startup. Without them each process limited ingestion on its own rather than sharing `limits.ingest_per_window`, and publishing for an app with a webhook failed.
- `http.cors_origins` covers the management API as well as the edge endpoints, so a console on its own origin can call it, and trusts those origins to make changes. Wildcard origins can only read.
- A day's metric bucket counts the whole day. The rollup overwrote it every minute with the events of the last `rollup.lookback` alone, and cut the oldest hour short the same way. Buckets are cut in UTC whatever the database's time zone.
- The console kept its draft text at an empty document, so publishing from it could remove every flag; it also showed average metrics as percentages.
