# mast/sdk

Go client SDK for [mast](https://github.com/luminyra/mast):

- `Client`: gRPC client for `FlagService`, `EventService`, and `ExperimentService`, from `Dial`, or from `Connect` with the options of [trans/rpc](https://github.com/luminyra/trans), such as a discoverer, a TLS configuration or the interceptors of tracing. It uses TLS, with the system's certificate authorities by default; `Insecure` turns that off inside a private network. Its `Key` is one of the app's: a read-only one, `mr_`, does for `Syncer` and `Reporter` and cannot publish. The key must be of the environment they are set to. It goes with every call, in place of an authorization that its context carries.
- `Syncer`: keeps a local `*vane.Flags` synchronized via long-poll, with local cache file fallback. It reports the version it runs with each poll, 25 seconds apart by default; mast stops listing an instance that has not reported for two minutes. While the app is [turned off](https://github.com/luminyra/mast#apps) at mast, the flags stay as they are, but for those that are killed there, which are killed here within seconds, and in the cache. So are flags that are killed while mast [cannot read its latest release](https://github.com/luminyra/mast#when-a-release-cannot-be-read).
- `Reporter`: non-blocking batched event reporter (`Track`, `Alias`, and `Observe` for `vane.Options.Observe`). An event gets its ID when it is tracked and stays in memory until mast has it, so one sent twice counts once. At most `MaxBuffer` events and 32 MiB wait; what finds no room is dropped, logged and counted by `Dropped`, as is an event that mast refuses for good, without those sent with it. Text that is not UTF-8 is sent with U+FFFD in its place. `Observe` reports a user's variant of a flag once every `ExposureInterval`, an hour by default: an experiment counts users from the first exposure after it starts, so those just reported join it up to that much later.
- `Events`: a function for each type of event that mast sends. An error has it sent again; the same event may come twice, with the same ID. `AppID` names the app that the receiver serves; events of any other are logged and dropped. An empty `AppID` takes the events of every app and says nothing about it: over a webhook or a consumer that several apps share, always set it. With a wrong one every event is logged, acknowledged and dropped, and does not come again: compare it with the app's ID at ward.
- `Webhook`: its `Handler` is the `http.Handler` of the app's webhook URL. It verifies the Standard Webhooks signature and gives the event to its `Events`.
- `NewConsumer`: gives the events that mast publishes to NATS JetStream, with `events.enabled`, to the same `Events`. `Subjects` is the filter of an app's events.

## Events

Write the functions once, and receive by webhook, over NATS or both:

```go
events := mast.Events{
	FlagKilled: func(ctx context.Context, m event.Message[event.FlagKilledData]) error {
		return alert(ctx, m.ID, m.Data.FlagKey)
	},
}
```

By webhook:

```go
hook, err := mast.Webhook{Secrets: []string{os.Getenv("MAST_WEBHOOK_SECRET")}, Events: events}.Handler()
mux.Handle("POST /webhooks/mast", hook)
```

Over NATS, with [dove/nats](https://github.com/luminyra/dove), once mast has `events.enabled`:

```go
consumer, err := dovenats.NewConsumer(
	dovenats.Config{JS: js, Stream: "MAST_EVENTS"}, // mast's events.stream
	dovenats.Subscription{Topic: mast.Subjects("", "shop"), Group: "shop"},
	events.Dove(),
	dove.ConsumerConfig{},
)
// Run it with srv, beside the app's other workers.
```

That consumer waits for the stream when mast has not made it yet, goes on after NATS was away, and has an event that failed come again until it succeeds. `mast.NewConsumer(src, events, cfg)` is for a `dove.Source` of your own, and gives an event up after five attempts unless `cfg.MaxAttempts` says otherwise. A message that is not an event of mast's can never be handled: both drop it with a log entry, or give it to `ConsumerConfig.DeadLetter`.

mast has a stream of its own for what it publishes, which keeps an event for `events.max_age`, 7 days. Take `event.ingested` in only as you need it: when a user is deleted, what you stored of theirs is yours to delete.

## Operator API (`sdk/admin`)

Use `Admin` for application settings, keys and webhooks. `Flags`, `Events` and `Experiments` share the operator credential for their respective operational calls. Supply an `mo_` operator key or a Ward access token for the console app. The server checks viewer, editor and publisher privileges and applies separate settings permissions. Keep `mk_` and environment-scoped `mr_` keys on the original `mast.Client`.

Import the [admin subpackage](admin) in a trusted Go backend from a revision
that includes it. Keep credentials off the frontend. Dial once, share the
connection across requests and call `Close` at shutdown. Use `Connect` with
`rpc.ClientOptions` for service discovery (`disc:///mast`), custom TLS or
interceptors. TLS is on by default.

```go
import (
    "context"
    adminv1 "github.com/luminyra/mast/api/gen/go/mast/admin/v1"
    "github.com/luminyra/mast/sdk/go/admin"
)

func listApps(ctx context.Context, c *admin.Client, token string) (*adminv1.ListAppsResponse, error) {
    return c.Admin.ListApps(admin.AsOperator(ctx, token), &adminv1.ListAppsRequest{})
}
```

Create `c` with `admin.Dial(admin.ClientConfig{Address: "mast.example.org:9090"})`
and check the error. Pass a context with a deadline and the raw token without
`Bearer `. Calls replace outgoing authorization and remove delegated identities.
A missing or malformed credential returns `admin.ErrOperatorToken` locally.
The server authenticates the operator and enforces permissions.
