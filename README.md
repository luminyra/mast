# mast

mast is the feature flag, A/B experimentation, and event hub service of the Luminyra platform. It pairs with [vane](https://github.com/luminyra/vane) so your apps share one control plane for gradual rollouts, instant kill switches, client snapshots, governed product/exposure events, and frequentist A/B experiment statistics — all in one Go binary backed by PostgreSQL.

- **Multi-app flag control plane.** Drafts, diffs (`vane.Diff`), immutable versioned releases, one-click rollback, emergency kill switches (`killed = true`), and live rule explanation (`vane.Evaluate`), isolated per [ward](https://github.com/luminyra/ward) `app_id` and environment (`dev`, `staging`, `prod`).
- **Kill switches that stay on.** A killed flag is only turned on again by restoring it (`POST …/flags/{flag_key}:kill` with `"killed": false`, or Restore in the console). Rolling back, saving a draft and publishing leave it killed whatever their document says, also when the flag was removed in between, and the rest of the document goes out as it is. A rollback at the same moment as a kill leaves the flag killed. Restored, a flag serves by the rules it has in the latest release: after a rollback to v1, those of v1. Rolling back to a release in which a flag was killed kills it again. Releases name their killed flags as `killed_flags` in the audit log and `killedFlags` in the `flag.release.published` event.
- **Low-latency sync for Go services (`mast/sdk`).** Backends long-poll mast for new releases, keep a local disk cache for offline startup, evaluate flags in-memory at ~70 ns with zero network I/O, and report their applied version back.
- **Direct edge endpoints for Web & Flutter (`sail`).** `GET /v1/edge/apps/{app_id}/envs/{env}/snapshot` serves user-specific snapshots with `ETag`/`304 Not Modified`; `POST /v1/edge/apps/{app_id}/events` accepts batched JSON, `gzip`, and browser `navigator.sendBeacon` payloads.
- **Event schema governance & redaction.** Register schemas validated with [veto](https://github.com/luminyra/veto) (strict or loose), link pre-login `anonymous_id` to ward `subject_id` via `AliasIdentity`, automatically redact secrets/PII, and inspect rejected payloads in `ingest_errors`.
- **Automatic platform events.** Subscribe to NATS JetStream ([dove](https://github.com/luminyra/dove)) streams of `ward`, `till` and `lark` so registrations, payments, subscriptions and messages feed experiment metrics without duplicate tracking code. Each is stored as `<service>.<type>`, such as `till.payment.succeeded`, with amounts as its value and without names, addresses or message text.
- **Pure-Go A/B experiment statistics.** First-exposure deduplication, configurable attribution windows, two-proportion Z-test (conversion rates), Welch's t-test (continuous values like revenue/latency/cost), 95% confidence intervals, and Sample Ratio Mismatch (SRM) chi-square alerts (`p < 0.001`).
- **Cold archive & outbound hub.** Hourly and daily rollups in PostgreSQL, the hours brought up to date every minute and the days every 15, late events included; raw events older than `archive.hot_max_age` moved to gzipped JSONL under `events/<app>/dt=<YYYY-MM-DD>/` via [silo](https://github.com/luminyra/silo), those of experiments still under way excepted, as are the days that the rollups have yet to reach, and none while the rollups are more than two days behind; release, kill, experiment, and cleaned event notifications via NATS and [hail](https://github.com/luminyra/hail) Standard Webhooks; tamper-evident audit trail via [wake](https://github.com/luminyra/wake), schema changes included.
- **Bounded lists.** A backend is listed until `retention.instances` (2 minutes) after its last report, and a rejected event is kept for `retention.rejected_events` (7 days). Releases, events and rejected events are read a page at a time: `page_token` takes the `next_page_token` of the page before.

## Modules

| Module | Purpose |
| --- | --- |
| `github.com/luminyra/mast` | The service (`cmd/mast`) |
| `github.com/luminyra/mast/api` | Protobuf definitions and generated Go/gRPC/trans bindings |
| [`github.com/luminyra/mast/event`](event) | The events mast sends, for services that decode them without the SDK or gRPC |
| `github.com/luminyra/mast/sdk` | Go SDK: `Client`, `Syncer` (for `*vane.Flags`), `Reporter` (`Observe` + `Track`), `Webhook` |
| [`web/`](web/README.md) | Static web console: flags, drafts, releases, experiments and events, signed in through ward |

## Quick start

```sh
./deploy/dev.sh                    # generates deploy/mast.local.toml with fresh mo_ and mk_ keys
go run ./cmd/mast check -config deploy/mast.toml
make dev                           # starts PostgreSQL, NATS and mast (:8080 HTTP/edge, :9090 gRPC, :9100 internal)
```

Each replica needs a `node_id` of its own, 0 to 1023 (`MAST_NODE_ID`), since the IDs it makes depend on it. A second replica with the same one does not start and says who has it; after a crash the `node_id` is free again within 30 seconds, for which mast waits as it starts. Where an orchestrator starts a new replica before it stops the old one, have it stop the old one first or give them different IDs.

## Go SDK example

```go
client, _ := mast.Dial(mast.ClientConfig{
	Address: "mast.internal:9090",
	Key:     os.Getenv("MAST_KEY"),
	// TLS unless Insecure is set, inside a private network only.
})
defer client.Close()

reporter := mast.NewReporter(client, mast.ReporterConfig{AppID: "demo", Env: "prod"})
flags, _ := vane.New(vane.Document{}, vane.Options{Observe: reporter.Observe})
syncer := mast.NewSyncer(client, flags, mast.SyncConfig{
	AppID:     "demo",
	Env:       "prod",
	Service:   "checkout",
	CachePath: "/var/cache/mast/flags.json",
})
// Run syncer.Run and reporter.Run as srv.Workers.
```

## Development

```sh
make generate   # regenerate api/gen/go from api/proto/mast
make check      # fmt-check, tidy, vet, fix, caskvet, race tests across root/event/sdk, integration
make integration  # every test, against a disposable PostgreSQL, NATS and SeaweedFS in Docker
make build      # build bin/mast
make web        # build web/dist
make web-check  # lint, type check, test and build the console
```
