# mast/sdk

Go client SDK for [mast](https://github.com/luminyra/mast):

- `Client`: gRPC client for `FlagService`, `EventService`, and `ExperimentService`, from `Dial`, or from `Connect` with the options of [trans/rpc](https://github.com/luminyra/trans), such as a discoverer, a TLS configuration or the interceptors of tracing. It uses TLS, with the system's certificate authorities by default; `Insecure` turns that off inside a private network. Its `Key` is one of the app's: a read-only one, `mr_`, does for `Syncer` and `Reporter` and cannot publish. The key must be of the environment they are set to. It goes with every call, in place of an authorization that its context carries.
- `Syncer`: keeps a local `*vane.Flags` synchronized via long-poll, with local cache file fallback. It reports the version it runs with each poll, 25 seconds apart by default; mast stops listing an instance that has not reported for two minutes.
- `Reporter`: non-blocking batched event reporter (`Track`, `Alias`, and `Observe` for `vane.Options.Observe`). An event gets its ID when it is tracked and stays in memory until mast has it, so one sent twice counts once. At most `MaxBuffer` events and 32 MiB wait; what finds no room is dropped, logged and counted by `Dropped`, as is an event that mast refuses for good, without those sent with it. Text that is not UTF-8 is sent with U+FFFD in its place. `Observe` reports a user's variant of a flag once every `ExposureInterval`, an hour by default: an experiment counts users from the first exposure after it starts, so those just reported join it up to that much later.
- `Webhook`: its `Handler` is the `http.Handler` of the app's webhook URL. It verifies the Standard Webhooks signature, decodes the event and gives it to the function of its type; an error has mast send the event again. `AppID` names the app that the receiver serves; events of any other are logged and dropped. An empty `AppID` takes the events of every app and says nothing about it: over a webhook or a consumer that several apps share, always set it. With a wrong one every event is logged, acknowledged and dropped, and does not come again: compare it with the app's ID at ward.

```go
hook, err := mast.Webhook{
	Secrets: []string{os.Getenv("MAST_WEBHOOK_SECRET")},
	FlagKilled: func(ctx context.Context, m event.Message[event.FlagKilledData]) error {
		return alert(ctx, m.ID, m.Data.FlagKey)
	},
}.Handler()
mux.Handle("POST /webhooks/mast", hook)
```
