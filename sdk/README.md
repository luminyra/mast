# mast/sdk

Go client SDK for [mast](https://github.com/luminyra/mast):

- `Client`: gRPC client for `FlagService`, `EventService`, and `ExperimentService`.
- `Syncer`: keeps a local `*vane.Flags` synchronized via long-poll, with local cache file fallback and instance version reporting.
- `Reporter`: non-blocking batched event reporter (`Track`, `Alias`, and `Observe` for `vane.Options.Observe`).
- `VerifyWebhook`: Standard Webhooks verification and decoding for mast events.
