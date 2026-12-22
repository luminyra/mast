# mast/sdk

Go client SDK for [mast](https://github.com/luminyra/mast):

- `Client`: gRPC client for `FlagService`, `EventService`, and `ExperimentService`. It uses TLS, with the system's certificate authorities or `ClientConfig.TLS`; `Insecure` turns that off inside a private network.
- `Syncer`: keeps a local `*vane.Flags` synchronized via long-poll, with local cache file fallback. It reports the version it runs with each poll, 25 seconds apart by default; mast stops listing an instance that has not reported for two minutes.
- `Reporter`: non-blocking batched event reporter (`Track`, `Alias`, and `Observe` for `vane.Options.Observe`). An event gets its ID when it is tracked and stays in memory until mast has it, so one sent twice counts once. At most `MaxBuffer` events and 32 MiB wait; what finds no room is dropped, logged and counted by `Dropped`. `Observe` reports a user's variant of a flag once every `ExposureInterval`, an hour by default: an experiment counts users from the first exposure after it starts, so those just reported join it up to that much later.
- `VerifyAndDispatch`: Standard Webhooks verification and decoding for mast events.
