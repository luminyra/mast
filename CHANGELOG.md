# Changelog

All notable changes to mast are documented in this file.

## Unreleased

### Added

- Initial mast service: multi-app feature flag & experiment control plane (`vane`), event ingestion with schema validation (`veto`) and PII redaction, experiment attribution and statistical analysis (two-proportion z-test, Welch's t-test, SRM chi-square check), PostgreSQL persistence (`cask`), audit trail (`wake`), NATS/Webhook outbound (`dove`/`hail`), S3/R2/MinIO archival (`silo`), edge HTTP endpoints (`/v1/snapshot`, `/v1/events`), Luminyra platform NATS event consumers, Go SDK (`mast/sdk`), and web console (`mast/web`).
