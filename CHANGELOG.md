# Changelog

All notable changes to mast are documented in this file.

## Unreleased

### Added

- Initial mast service: multi-app feature flag & experiment control plane (`vane`), event ingestion with schema validation (`veto`) and PII redaction, experiment attribution and statistical analysis (two-proportion z-test, Welch's t-test, SRM chi-square check), PostgreSQL persistence (`cask`), audit trail (`wake`), NATS/Webhook outbound (`dove`/`hail`), S3/R2/MinIO archival (`silo`), edge HTTP endpoints (`/v1/snapshot`, `/v1/events`), Luminyra platform NATS event consumers, Go SDK (`mast/sdk`), and web console (`mast/web`).

### Fixed

- An environment without a release or a draft reads as empty on PostgreSQL instead of failing with 404, so the first release can be published. Set `MAST_TEST_DATABASE_URL` to run the persistence tests against a disposable database.
- The webhook queue, event outbox and rate limit tables are created at startup. Without them every ingest counted as unlimited and publishing for an app with a webhook failed.
