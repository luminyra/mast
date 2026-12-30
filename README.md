<img align="right" src="https://images.luminyra.dev/luminyra/github/mast/logo-v5.webp" alt="A ship’s mast flying red and teal signal flags." width="96" height="96">

# mast

mast is the feature flag, A/B experimentation, and event hub service of the Luminyra platform. It pairs with [vane](https://github.com/luminyra/vane) so your apps share one control plane for gradual rollouts, instant kill switches, client snapshots, governed product/exposure events, and frequentist A/B experiment statistics — all in one Go binary backed by PostgreSQL.

- **Multi-app flag control plane.** Drafts, diffs (`vane.Diff`), immutable versioned releases, one-click rollback, emergency kill switches (`killed = true`), and live rule explanation (`vane.Evaluate`), isolated per [ward](https://github.com/luminyra/ward) `app_id` and environment (`dev`, `staging`, `prod`).
- **Kill switches that stay on.** A killed flag is only turned on again by restoring it (`POST …/flags/{flag_key}:kill` with `"killed": false`, or Restore in the console). Rolling back, saving a draft and publishing leave it killed whatever their document says, also when the flag was removed in between, and the rest of the document goes out as it is. A rollback at the same moment as a kill leaves the flag killed. Restored, a flag serves by the rules it has in the latest release: after a rollback to v1, those of v1. Rolling back to a release in which a flag was killed kills it again. Releases name their killed flags as `killed_flags` in the audit log and `killedFlags` in the `flag.release.published` event.
- **Low-latency sync for Go services (`mast/sdk`).** Backends long-poll mast for new releases, keep a local disk cache for offline startup, evaluate flags in-memory at ~70 ns with zero network I/O, and report their applied version back.
- **Direct edge endpoints for Web & Flutter clients.** `GET /v1/edge/apps/{app_id}/envs/{env}/snapshot` serves user-specific snapshots with `ETag`/`304 Not Modified`; `POST /v1/edge/apps/{app_id}/events` accepts batched JSON, `gzip`, and browser `navigator.sendBeacon` payloads. A user is who their access token says, and gets and reports [what is theirs](#who-may-do-what).
- **Event schema governance & redaction.** Register schemas validated with [veto](https://github.com/luminyra/veto) (strict or loose), link pre-login `anonymous_id` to ward `subject_id` via `AliasIdentity`, hide credentials and personal data in properties before they are stored ([what is hidden](#what-is-hidden-in-events)), and inspect rejected payloads in `ingest_errors`.
- **Automatic platform events.** Subscribe to NATS JetStream ([dove](https://github.com/luminyra/dove)) streams of `ward`, `till`, `lark` and `murmur` so registrations, payments, subscriptions, messages and posts feed experiment metrics without duplicate tracking code. Each is stored as `<service>.<type>`, such as `till.payment.succeeded`, with amounts as its value and without names, addresses or message text. These events do not count towards their app's `limits.ingest_per_window`.
- **Pure-Go A/B experiment statistics.** First-exposure deduplication, configurable attribution windows, two-proportion Z-test (conversion rates), Welch's t-test (continuous values like revenue/latency/cost), 95% confidence intervals, and Sample Ratio Mismatch (SRM) chi-square alerts (`p < 0.001`).
- **Cold archive & outbound hub.** Hourly and daily rollups in PostgreSQL, the hours brought up to date every minute and the days every 15, late events included; raw events older than `archive.hot_max_age` moved to gzipped JSONL under `events/<app>/dt=<YYYY-MM-DD>/` via [silo](https://github.com/luminyra/silo), those of experiments still under way excepted, as are the days that the rollups have yet to reach, and none while the rollups are more than two days behind; release, kill, experiment, and cleaned event notifications via NATS and [hail](https://github.com/luminyra/hail) Standard Webhooks; tamper-evident audit trail via [wake](https://github.com/luminyra/wake), schema changes included.
- **Deleted users.** When ward deletes a user, mast takes them out of events, archive and links and keeps what late events bring out, while metric series and experiments [keep their numbers](#when-a-user-is-deleted).
- **Bounded lists.** A backend is listed until `retention.instances` (2 minutes) after its last report, and a rejected event is kept for `retention.rejected_events` (7 days). Releases, events and rejected events are read a page at a time: `page_token` takes the `next_page_token` of the page before.

<p align="center"><img src="https://images.luminyra.dev/luminyra/github/mast/cover.webp" alt="Two signal flags fly from the brass yardarm of a wooden mast." width="640"></p>

**Client SDKs** · [TypeScript](sdk/typescript) · [Swift](sdk/swift) · [Kotlin](sdk/kotlin)

Use these clients for flag snapshots and event reporting. The [Go SDK](sdk/go) evaluates rules on the backend.

## What is hidden in events

mast hides credentials and personal data in the `properties` of an event with [veil](https://github.com/luminyra/veil) before it checks the event against its schema, stores it or sends it on. This holds for events of the SDK, the edge endpoints and the platform streams, and for the payloads of rejected events.

| Found in | Stored as |
| --- | --- |
| A property whose name says it is secret, whatever its type: it ends in `otp`, `signature`, `credentials` and the like, has the word `token`, `ssn`, `pin`, `iban`, `jwt` or `passport` anywhere (`access_token_raw`, `ssn_hash`, `cardPin`, `passport_no`), or contains `password`, `passwd`, `pwd`, `passphrase`, `passcode`, `secret`, `api_key`, `authorization`, `cookie`, `private_key`, `otp_code`, `credit_card`, `card_number`, `cvv`, `cvc`, `security_code` or `social_security` | `[REDACTED]` |
| Text that is not a number, in a property whose name has `tokens`, or `token` in a count (`max_tokens`, `token_count`, `cost_per_token`), since `access_tokens` may hold the tokens themselves. Numbers in it are kept, and `token_type` is not treated as secret | `[REDACTED]` |
| Keys with the prefixes of common providers (`sk-`, `ghp_`, `AKIA` and more) and mast's `mk_`, `mr_` and `bk_`, JSON Web Tokens, `Bearer` and `Basic` credentials, PEM private keys, passwords in URLs, and `password=…` or `access_token=…` in text | `[REDACTED:api_key]` and so on, the text around it kept |
| Email addresses | `a***@example.com` |
| Phone numbers: international ones with `+`, and those of mainland China | `+86*******8000` |
| Bank card numbers | `**** **** **** 1111` |
| Resident identity numbers of mainland China | `1****************X` |
| IP addresses | `[REDACTED:ip]` |

Kept as they come:

- the fields beside the properties: `event_id`, `subject_id`, `anonymous_id`, `org_id`, `name`, `env`, `source`, `value` and the times. **Do not put an email address or a phone number in `subject_id`.**
- the `flag` and `variant` of an exposure, so experiments and metric series count as before;
- `session_id` and `sessionId`, since analyses count and follow visits by them. **Never put the ID that signs a user in there, such as the value of a session cookie:** whoever can read the events could take over the session. Use an ID made for analytics, or a hash of the other. `session_token`, `session_secret` and `session_cookie` are hidden;
- pins that are no PIN: `pinned`, `is_pinned`, `pins`, `map_pin`, and `pin_` followed by a detail such as `pin_id`, `pin_color`, `pin_count` or `pin_time`. A bare `pin`, `chat_pin` or `pin_date` is taken for a PIN and hidden, so call it `pinned`, `pinned_chat` or `pinned_at`;
- numbers and booleans, unless the name of the property says it is secret. A phone or card number sent as a JSON number is not noticed, so send those as strings, or better not at all;
- UUIDs, and digits in a property that is an identifier or a version by its name (`order_id`, `messageId`, `app_version`), in which only credentials, email addresses and resident identity numbers are hidden.

For your own analysis this means that events can no longer be grouped by a full email address, phone number or IP address: use `subject_id`, or a property of your own such as the country. Different people can have the same masked value, so do not count by one. Some values are hidden by mistake, for instance one in ten order numbers that begin like a bank card, unless the property ends in `_id`. In a schema, give a property that may be hidden the type `string` and no list of values; otherwise its events are rejected.

Events that are already stored or archived stay as they are, until [their user is deleted](#when-a-user-is-deleted).

## Modules

| Module | Purpose |
| --- | --- |
| `github.com/luminyra/mast` | The service (`cmd/mast`) |
| `github.com/luminyra/mast/api` | Protobuf definitions and generated Go/gRPC/trans bindings |
| [`github.com/luminyra/mast/event`](event) | The events mast sends, for services that decode them without the SDK or gRPC |
| `github.com/luminyra/mast/sdk/go` | Go SDK: `Client`, `Syncer` (for `*vane.Flags`), `Reporter` (`Observe` + `Track`), `Webhook` and `NewConsumer` for mast's own events |
| [Deck](https://github.com/luminyra/deck) | Manage flags, drafts, releases, experiments and events after signing in through ward |

## Quick start

```sh
./deploy/dev.sh      # writes deploy/mast.local.toml with an operator's key, mo_, a key for [secrets] and the database's password
make dev             # starts PostgreSQL, NATS and mast (:8080 HTTP/edge, :9090 gRPC, :9100 internal), on 127.0.0.1 alone

# The app and its key, as the console does it. The answer to the second has the key, this once.
curl http://localhost:8080/v1/admin/apps -H "Authorization: Bearer $OPERATOR_KEY" -d '{"appId":"demo"}'
curl http://localhost:8080/v1/admin/apps/demo/keys -H "Authorization: Bearer $OPERATOR_KEY" \
  -d '{"name":"checkout","kind":"APP_KEY_KIND_READ","env":"prod"}'
```

mast reads the file that `-config` or `MAST_CONFIG` names, `deploy/mast.toml` when neither is there, and then the `MAST_` variables, which override it; `mast -h` lists them. `${VAR}` in the file is replaced with the variable `VAR`, and `$${` stands for a literal `${`. Operators and platform streams can only be set in the file. `mast check` validates it. An argument that is not a flag or a subcommand, such as `mast chekc -config prod.toml`, is an error with exit code 2.

Each replica needs a `node_id` of its own, 0 to 1023 (`MAST_NODE_ID`), since the IDs it makes depend on it. A second replica with the same one does not start and says who has it; after a crash the `node_id` is free again within 30 seconds, for which mast waits as it starts. Where an orchestrator starts a new replica before it stops the old one, have it stop the old one first or give them different IDs.

mast takes whatever arrives on a platform stream for an event of that service, for any app that it serves and without a limit. Events that came before an app was added were passed over; have mast read the stream again for them, by deleting its consumer there: none counts twice. Use NATS accounts or permissions so that only ward, till, lark and murmur can publish on `ward.events.>`, `till.events.>`, `lark.events.>` and `murmur.events.>`, or on the subjects that their `subject_prefix` names.

## Apps

Which apps of ward mast serves, with their keys and webhooks, is in the database. Set them up in the console, on the pages Apps and Settings, or through [`AdminService`](api/proto/mast/admin/v1/admin.proto) under `/v1/admin/apps` with an operator's key. A change holds at the replica that takes it at once, and at the others within about a second, without a restart.

- **An app is added by its ID at ward**, which mast asks whether it has the app. Its name and icon are ward's. Without `auth.issuer` and `ward.origin` there is no ward to ask, and any ID is taken.
- **Turning an app off** closes it to its keys and its users with `MAST_APP_DISABLED`, at the edge with 403. Its events are not taken, those of the platform included, and are not made up for later; its webhook gets none, and what waits for it is dropped. What is stored stays, and people with a role in mast and operators can still read and change it. Users whom ward deletes are deleted all the same.
- **It turns no feature off.** Backends go on with the flags that they have, and browsers and apps with their last snapshot. To turn a feature off, [kill the flag](#what-happens-when-you-roll-back) first and turn the app off after that.
- **A kill still reaches backends of an app that is off**, within seconds, when they sync with the Go SDK of this version or later: mast tells them which flags are killed, and nothing else of what was published. Those with an older SDK, browsers and apps hear of it once the app is on again. So does everybody of a flag that is restored.
- **An app can be limited to events.** mast then takes what the platform tells of it, and refuses keys, a webhook and any change of its flags, experiments and schemas with `MAST_EVENTS_ONLY`; what there is can be read. It is meant for the ward apps that people sign in to consoles with.
- **Only an app that nothing is stored of can be deleted here.** When ward deletes an app, with `app.deleted` on its stream, mast asks ward whether the app is gone, and then deletes the app with its keys and webhook, and everything that is stored of it: flags with all releases, experiments with their results, schemas, events, series and links. What of it is in the archive goes with the next run of the archive, `archive.every`. Without `auth.issuer` and `ward.origin` there is no ward to ask: nothing is deleted then, and an error is logged. **Backends of the app go on with the flags that they have**, as nobody tells them otherwise.
- **Changes take `mast.settings`**, a role apart from those that publish: see [who may do what](#who-may-do-what). Each is in the app's audit log, by the names of what changed and without a value.

| Change | At the replica that takes it | At the others |
| --- | --- | --- |
| An app turned off, a key revoked: new calls | at once | within about a second |
| A key revoked, for a backend that waits for a release | within 2 seconds | within 3 |

**What the Go SDK does when it is refused**, by a revoked key: it goes on with the flags in memory, tries again every 2 seconds and logs `mast flag sync failed`. Restarted, it reads its `CachePath`. Only without that file do flags have the defaults of the code. While the app is off it does the same, but logs so once and goes on polling. Client applications keep their last snapshot too.

**While the database is away**, apps and keys are those from before. Snapshots and evaluations are answered with the release that the replica served last; an environment that it has not served since it started is an error, never one without flags. Backends that sync get an error and go on with what they have. A database that hangs holds up a request for 2 seconds at most, and then only one every few seconds.

A release may be [unreadable](#when-a-release-cannot-be-read) as well.

| Tell-tale | What it says |
| --- | --- |
| `mast_flags_stale_duration_seconds` | For how long the latest release of an environment has not been served, of the one for which it has been longest; 0 when all are. Alert when it stays above a minute |
| `mast_flags_unreadable` | How many environments have a latest release that cannot be read. Alert when it is above 0 |
| `the latest release cannot be read` | The ERROR in the log, with the app, the environment and both versions, at once and then each minute |

The console says so above the pages of the environment. `/readyz` stays 200 for a release that cannot be read: every replica would fail alike, and with them all other flags and events. Without the database it is 503, as ever.

### Webhooks

mast posts an app's events to its webhook, signed as [Standard Webhooks](https://www.standardwebhooks.com). It makes the signing secret, and shows it once. The address is kept as a secret as well, since many receivers have a token in theirs: afterwards everybody, whoever set it up included, sees its host and its last four characters. Another address gets another signing secret, so that nobody has the one of the receiver before. A rotation keeps the secret before in use for 24 hours, or up to 7 days.

The address must be `https`. mast refuses internal networks, also when a name leads there, unless the configuration lists them, which the console cannot change; those listed may do without TLS:

```toml
[webhooks]
allow_networks = ["10.1.2.3/32"]
```

### The key for secrets

Addresses and signing secrets of webhooks and the apps' keys at ward are sealed in the database with the key of `[secrets]`, a webhook's as one, so that whoever can only write to the database cannot have it sent elsewhere. `mast keygen` makes one:

```toml
[secrets]
key_file = "/etc/mast/secrets.key"
```

Keep a copy apart from the backups of the database. Without the key, webhooks and keys at ward have to be entered again, and all else works on: apps' own keys are kept as digests alone.

To replace it, name the new one `key_id = "2"`, list the old one under `previous = { "1" = "…" }`, and restart every replica; mast seals everything again as it starts. **Restart one more time when all replicas have the new key**, and take the old one out once the log says `every stored secret is sealed with the current key`: a replica that still had the old key may have saved something meanwhile.

A webhook whose settings cannot be read or opened goes on as it was before, or its events wait when mast has just started. The console says so, the log has an ERROR, and all other apps are as they should be.

### Moving apps out of the configuration file

Until v0.3.0 the apps were in the configuration file, as `[[apps]]` and `ward.secret_keys`. mast does not start with them any more. Move them once, with mast stopped:

```sh
mast keygen > secrets.key                        # for [secrets] of the new file
mast import old.toml -config mast.toml           # says what it would move
mast import old.toml -yes -config mast.toml
```

`old.toml` is the file as it was, and `mast.toml` the same without `[[apps]]` and `ward.secret_keys` and with `[secrets]`. All goes in or nothing. `-events-only APP,APP` limits these apps [to events](#apps), as for those of consoles. A key at ward that starts with `sk_` is left out, and the import says so: enter one that only reads in the console. The keys go on working; since mast has only their digests, the file from before is the last place that has them.

## Keys

Make and revoke keys in the console, on an app's settings page. A key is shown once, when it is made; after that, its name, what it may do and its last four characters. Releases and the audit log name the key that made a change, `key:shop/ci`, so that an app has no two of one name. An app may have 50.

| Key | What its holder can do |
| --- | --- |
| Read-only, `mr_`, of one environment | Sync and evaluate published flags, report events and instances, and link an anonymous ID to a user, in that app and environment. Any other call fails with `MAST_READ_ONLY_KEY`, another environment with `MAST_KEY_ENVIRONMENT`, and another app with `MAST_FORBIDDEN`. |
| Publishing, `mk_` | The same, and all that a publisher does: publish, kill, roll back, and change drafts, schemas and experiments, in every environment of the app. It makes no keys and sets up nothing else. |
| Operator, `mo_` | Everything, in every app. It is in the configuration file, under `[operators]`, and changes with a restart; `mast key -operator` makes one. |

Give apps a read-only key: the Go SDK needs no more. To replace one, make the new one, give it to the app, and then revoke the old one.

What an app reports is not kept apart by environment in three ways, so a read-only key of one can affect the others:

- A link between an anonymous ID and a user holds in every environment of the app.
- An `event_id` counts once in the app, among those of its backends. After staging reports `order-1`, the `order-1` of prod is dropped as sent twice. The Go SDK makes random IDs; if you choose your own, put the environment in them.
- `limits.ingest_per_window` is for all of the app's backends. When staging has used it up, prod is refused too until the next window. What browsers and apps report counts [elsewhere](#limits-of-events).

## Who may do what

Besides the holders of [keys](#keys), people call mast with an access token of ward's, or behind a gateway that signs who they are. What they may do depends on the ward app the token is of, and **a role in mast takes the token itself**: all services behind the gateway share the secret that it signs with, so what it signs says who the users of an app are and makes nobody an operator. A gateway in front of the console's calls has to send `Authorization` along, as quay does unless `forward_credential` of its ward provider is off; without it they fail with `MAST_NO_ROLE` or `MAST_FORBIDDEN`.

- **Roles in mast** are `viewer`, `editor` and `publisher`. A user gets one by a role in the ward app that `auth.console_app` names: `mast.viewer`, `mast.editor` or `mast.publisher`, or [others that you list](#the-consoles-app). They count in every app mast serves.
- **`mast.settings`** lets its holder set up [apps](#apps), their keys and webhooks, and see everything besides. It publishes nothing by itself, and a publisher sets up nothing without it; whoever has to do both needs both. Give it with care: its holder can make an `mk_` key, and publish with that.
- **Roles of any other app are that app's own.** A `viewer` or `publisher` of your shop is nobody in particular to mast, in the shop's flags too, though rules may of course ask for the role. So give the console an app of its own in ward, not one of those that mast serves.
- **Everybody else** with a token of an app is a user of that app, and does what is theirs alone.

| Call | User of the app | `mr_` key | Role in mast, at least |
| --- | --- | --- | --- |
| Edge: `GET …/snapshot`, `POST …/events` | themselves, or nobody known | | |
| `Snapshot` | their own flags | yes | `viewer` |
| `IngestEvents` | their own events | yes | `editor` |
| `AliasIdentity` | an anonymous ID to themselves | yes | `editor` |
| `PollRelease` (`…/sync`), `Evaluate` | no | yes, of what is published | `viewer` |
| `ReportInstance` | no | yes | `editor` |
| `GetDraft`, `DiffDraft`, `GetRelease`, `ListReleases`, `ListInstances`, `ListAudit`, `ListSchemas`, `ListRecentEvents`, `ListIngestErrors`, `QueryMetricSeries`, `GetExperiment`, `ListExperiments`, `GetExperimentResults`; the console's `/v1/me`, `…/settings` and `…/metrics:funnel` | no | no | `viewer` |
| `PutDraft`, `DiscardDraft`, `RegisterSchema`, `DeleteSchema`, `CreateExperiment` | no | no | `editor` |
| `PublishRelease`, `RollbackRelease`, `KillFlag`, `StartExperiment`, `PauseExperiment`, `ConcludeExperiment` | no | no | `publisher` |
| `AdminService`: `ListApps`, `GetApp`, `ListAppKeys` | no | no | `viewer` |
| `AdminService`: everything else; `ListAudit` of an app that was deleted | no | no | `mast.settings` |

An app's `mk_` key may do all of it for its app but for `AdminService`, which is closed to the keys of apps. An operator's may do all of it for every app. `GET /v1/login`, which says where the console signs in, is open to everybody. The same holds over gRPC and HTTP. It is declared in [`access.go`](internal/port/rpc/access.go) and with the endpoints of the console and the edge, and a call that is not declared is refused to everybody, operators included.

What is a user's own:

- **Who they are comes from the token.** A request may leave out the subject, the organization and the app, or name those of the token. `Snapshot` and `AliasIdentity` fail with `MAST_OTHER_USER` when it names another, and an event that does is rejected while the rest of its batch is taken. For `Snapshot`, only `platform` and `client_version` may be told besides: roles are the token's, and attributes are for backends.
- **At the edge, an event without a token is nobody's.** It takes an `anonymous_id`, and is rejected with a `subject_id` or `org_id`.
- **A token that does not hold is answered 401 at the edge**, for flags and events alike, and 503 while ward's keys cannot be had. Such a request is never taken for nobody's: get a new token, or wait, and send it again. One with a token of another app is nobody's.
- **No user has an ID that starts with `anon:`.** A token of one is answered 401, for its user would be taken for a visitor.
- **An anonymous ID is the user's who links it first.** Another user who claims it gets `MAST_CONFLICT`; the app's backend may move it.

### The console's app

Set `MAST_SERVER` in [Deck](https://github.com/luminyra/deck#deploy) to mast's HTTP service root and `auth.console_app` in mast to Deck's ward app. For a dedicated ward app, set `MAST_APP` in Deck to the same app ID. These settings say which of its roles count.

| Setting | Default | Makes somebody a |
| --- | --- | --- |
| `auth.viewer_roles` | `["mast.viewer", "viewer"]` | `viewer` |
| `auth.editor_roles` | `["mast.editor", "editor"]` | `editor` |
| `auth.publisher_roles` | `["mast.publisher", "publisher", "admin", "operator"]` | `publisher` |
| `auth.settings_roles` | `["mast.settings"]` | `viewer` who may [set up apps](#apps) |

Of several, the strongest counts. `/v1/me` answers `viewer`, `editor` or `publisher`, whatever the name in ward.

**In an app that several services share, give people only the names that start with `mast.`**, never `publisher`: every service that takes the plain name would let them publish there too. Once nobody needs the plain names, have mast stop taking them:

```toml
[http]
# Include Deck's origin if the browser calls mast directly.
cors_origins = ["https://console.example.com"]

[auth]
issuer = "https://auth.example.com"
console_app = "0193a4c2-7d1e-7c3a-9b1f-2a3b4c5d6e7f"   # the app's ID in ward, in lower case
viewer_roles = ["mast.viewer"]
editor_roles = ["mast.editor"]
publisher_roles = ["mast.publisher"]
```

Or set `MAST_AUTH_VIEWER_ROLES`, `MAST_AUTH_EDITOR_ROLES` and `MAST_AUTH_PUBLISHER_ROLES`, each a list with commas. An empty list in the file gives nobody the role.

`mast check` warns when `auth.console_app` is unset, has space around it, or is unknown to ward, which it asks at `auth.issuer`. It follows no redirect there, and says where one leads. It also warns when some of the lists take only names of mast's own while another still takes a plain one. With the defaults it says nothing, since it cannot tell whether the app is shared. That mast serves the console's app too, it logs when it starts, and the console says.

### Anonymous visitors

An anonymous ID proves nothing, so mast never takes one for a user's ID. Whoever has no token is the subject `anon:<anonymous ID>`:

- **In flags.** To name a visitor in `subjects`, write `anon:` before their anonymous ID. Percentages and splits divide visitors by the same. When your backend evaluates a flag for a visitor, with the SDK or `Evaluate`, give it `anon:<anonymous ID>` as the subject, for the answer to be that of the edge, and report exposures of that subject.
- **In experiments and series.** A visitor who sends a user's ID as an anonymous one counts as a person of their own, and does not move that user to another variant.
- **In the list of events.** `subjectId=u-1` finds a user's events, and `subjectId=anon:a-1` those that carry an anonymous ID.

Linking an anonymous ID to a user, with `AliasIdentity`, makes what arrived under it until then count as theirs. What arrives later without their token does not, or whoever knows the ID could report in their name. So send the events that wait before you link the ID, and later ones with the token. A backend says which of the two it means. An event it reports with the anonymous ID alone counts for the user once the ID is linked. One it reports of `anon:<anonymous ID>` stays the visitor's when it arrives after the link: they may have signed out and seen another variant than the user.

Whoever knows an anonymous ID sees the flags that it gets, and can report events under it. Keep what must not be seen in `server_only` flags, and take decisions that matter, and the events that count for money, from your backend.

### Limits of events

| What counts | Limit in a `limits.window` |
| --- | --- |
| Events by a key, or somebody with a role in mast | `limits.ingest_per_window`, 10,000, for the app |
| Events of a user with their access token | `limits.client_per_window`, 1,000, for the user |
| Events of nobody known | `limits.client_per_window`, for the address; an IPv6 `/64` is one |
| Events of all users together | `limits.users_per_window`, 10,000, for the app |
| Events of all visitors together | `limits.visitors_per_window`, 10,000, for the app |

Beyond it the answer is 429, and nothing of the batch is taken. The totals are apart: users leave the backend's alone, and visitors both others. Each limit but the backend's is 500 at least, the most events in one request; 0 sets none.

**The visitors' total can still be used up**, by somebody who sends from many addresses, ten at the defaults. No visitor's event is then taken until the next window, while users and the backend go on. Raise the total for an app with many visitors, and hold off floods in front of mast.

**Behind a proxy or a gateway, list it in `http.trusted_proxies`.** mast otherwise sees its address alone, and all visitors share one limit. It logs a warning, once, when a request has `X-Forwarded-For` and came from an address that is not listed, also when others are.

**A single event has limits too.** `subject_id`, `anonymous_id`, `org_id` and `source` have at most 128 characters, and `value` is from -1e15 to 1e15. An event beyond them is rejected with the reason, and the rest of its batch is taken. A stored one from before counts without its value in series, and not in experiments that it would be an outcome of.

If PostgreSQL still cannot count an hour or a day of an event, mast passes over it, goes on with all others and logs `events.RollUp` as failed, with the app, the environment and the name.

## Platform events and those of apps

An event says who reported it by its `source` and its ID, which mast keeps apart:

| Reported by | `event_id` as stored | `source` | Names |
| --- | --- | --- | --- |
| ward, till, lark or murmur | `<service>:<ID>` | `platform:<service>` | `<service>.<type>` |
| The app's backend | as sent | as sent | any |
| A browser or an app, with a user's token or without | `client:<sender>:<ID>` | `client`, or `client:<source>` | not `ward.…`, `till.…`, `lark.…` or `murmur.…` |

A browser that takes the ID of an order first therefore does not keep the backend's `order-1` out: both are stored. Nor does one user or visitor keep out another's: `<sender>` is a digest of 16 characters of the token's user, or without a token of the anonymous ID. Send the ID as it is; mast puts the rest before it, in the list of events, the archive and what it publishes. An event sent again after a lost answer counts once if the same sender sends it: with a token of the same user, or again without one and with the same anonymous ID.

An event of ward, till, lark or murmur has the ID `<service>:<its ID there>` and the source `platform:<service>`. Apps cannot report either, nor a backend an ID that starts with `client:`: over gRPC, HTTP and the edge endpoints alike, an event whose `event_id` starts with `ward:`, `till:`, `lark:` or `murmur:`, or whose `source` starts with `platform:`, is rejected with the reason, and the rest of its batch is taken. Case, space around the value and invisible characters make no difference. So no app can stand in the way of a payment by taking its ID first.

Names are free to a backend: an app without till's stream may report `till.payment.succeeded` itself, with a key. Metric series and experiments count events by name, whoever sent them, so do not report under such a name what the platform reports too. The console marks platform events, and those that an app reported under a platform's name.

## Funnels and referral attribution

A funnel counts events in one app, environment and source. The same query works for any sequence of one to twelve event names. Send it over HTTP as a viewer or with the app's publishing key.

```sh
curl -X POST "$MAST/v1/apps/demo/metrics:funnel" \
  -H "Authorization: Bearer $APP_KEY" -H 'Content-Type: application/json' \
  -d '{"env":"prod","source":"beacon","campaign":"summer","channel":"posters",
       "steps":["redirect","landing","ward.user.created"],"attribution":"last",
       "startTime":"2026-06-01T00:00:00Z","endTime":"2026-07-01T00:00:00Z"}'
```

The response has one entry per step, in order, including zeros. For example, `{"name":"landing","count":94,"unique":70,"reached":61}` means 94 landings by 70 distinct identities. Of those identities, 61 had a matching redirect earlier in the range. Each step must occur strictly later than the preceding one. Repeating a name requires another occurrence. Redirects can include crawlers. Until identities are linked, the same visitor on two devices may count twice.

- Times are RFC 3339, including the start and excluding the end. The range may span up to 93 days. Optional `campaign`, `channel`, `placement` and `link` match exact string properties. Set `referral` to `"true"` for referrals or `"false"` for ordinary visits, including events with no referral label. Omit a filter to include all its values.
- Only the platform stream of ward contributes `ward.user.created`. Connect it for the same app and environment. A registration goes to the last matching identity's `redirect` in the preceding 720 hours, or the first with `"attribution":"first"`. Mast selects that redirect across the whole source before applying filters, even if it preceded the report. Changing the report start cannot give another link credit. Other events carry their own dimensions.
- Counts use the current links between visitors and users. They can change when a link arrives late or a user is deleted. A missing link gives no registration credit. The query reads hot events in a single snapshot. If archive processing has crossed the start, including the extra 720 hours for a registration step, the query fails with `MAST_FAILED_PRECONDITION`. Keep enough hot history for the desired range.

### Sending events from Beacon

Make a separate per-app `APP_KEY_KIND_PUBLISH` key for the service. Keep this key on the server, since it can also publish flags. Only a publishing key may submit the source `beacon`, IDs beginning with `beacon:` or visitor IDs beginning with `beacon_`. The edge, signed-in users and read-only keys cannot claim that namespace.

1. Send events through `POST /v1/apps/{app_id}/events:ingest` with source `beacon`, a stable `beacon:` event ID, a server-generated `beacon_` anonymous ID unique across environments, and the dimensions in `propertiesJson`. Send only opaque IDs for the dimensions. Keep credentials, URLs, invitation tokens and inviter identities out of them.
2. After verification, link the visitor with `POST /v1/apps/{app_id}/identities:alias` and `{"anonymousId":"beacon_…","subjectId":"…"}`. Repeating the same link succeeds. Moving it to a different account fails with `MAST_CONFLICT`.
3. Use the verified subject for business events. Check the counts of accepted, deduplicated and rejected events even when ingestion answers 200. Retries use the same event IDs.

## When a user is deleted

When [ward](https://github.com/luminyra/ward) says that a user was deleted, with `user.deleted` on its stream, mast takes that user out of what it stores of the app. The numbers of metric series and experiments stay as they were, also while it is at it.

At once, in one transaction, the links between the user and their anonymous IDs go, and nothing more of theirs is taken. The stored events follow in the background, the `erase` job, 1,000 at a time, so that no table is locked for long. It goes on where it stopped after a restart, and several replicas can run it. An app whose events cannot be changed does not hold up the others: mast logs `events.EraseStored` as failed, with the app, and tries again after 10 seconds. Alert on that line, for the users stay stored until it is gone.

An event of the user keeps its name, environment, value and times. The user's ID becomes one random value, the same in all of their events, so that whatever counts people counts as before. That value is made for the deletion, not from the ID, and what ties the two is dropped at the end.

The events that say when a user came and went, `ward.user.created` and `ward.user.deleted`, get a random value of their own each: ward's IDs have the time in them at which the user was made. They stay with the user's other events only when an experiment that is running or paused has them as a metric in that environment, since it started, for its result would change.

| Where | What happens |
| --- | --- |
| `identity_aliases` | The user's rows are deleted at once. |
| `events` of the user, also those under an anonymous ID until it was linked to them, or that was [only ever theirs](#anonymous-ids) | `subject_id` and `event_id` become random values; `anonymous_id`, `org_id` and the app's own `source` are emptied. Of the properties, only an exposure's `flag` and `variant` are kept, and of platform events a [short list](internal/domain/events/erasure.go) that says nothing of who it was, such as `currency` and `status`. |
| `events` of others that mention the user's ID | The ID becomes `[DELETED USER]` in the properties. One shorter than 8 characters is only found as the whole value of a property that is an ID by its name. |
| `ingest_errors` | Rejected events that name the user, or came under their anonymous ID while it was theirs, are deleted. One that cannot be told to be theirs goes after `retention.rejected_events`, 7 days. |
| `metric_rollups`, `experiment_results` | Kept: counts and sums, with no ID in them. |
| The outbox of NATS and the queue of webhooks | What waits of the user's `event.ingested` is deleted, also under their anonymous ID while it was theirs; another's on the same device stays. In others' events that mention the user, the ID becomes `[DELETED USER]`. What was delivered is with its receivers, who listen to ward themselves. |
| NATS, `events.stream` | Kept until `events.max_age`, 7 days. ward's, till's and lark's streams are theirs. |
| The [archive](#cold-archive), in a directory or in S3 | Each object that has the user is written anew under its key, at most once per `archive.erase_every`, a day, for all users deleted since. [What cannot be read](#cold-archive) keeps the deletion open. |
| `flag_drafts`, `flag_releases` | Kept as they are: see below. |
| The audit log, and who published a release or saved a draft | Kept for good, with the ID of whoever did it: it says who changed what. The deletion is in it without the user's ID. |
| `limits.*` counts, in Redis or PostgreSQL | Gone within minutes. |
| Logs and traces | mast writes no user's ID there for a deletion. |
| Caches of the SDK | The SDK's have flags alone. What a browser or an app keeps is the client's to clear when the user signs out. |
| Backups, and old versions in a bucket that keeps them | Kept until they expire: set how long. Restoring a backup brings back who was deleted since: see [missed deletions](#deletions-that-mast-missed). |
| `erased_identities` | One row for each deleted user, for good, and for each of their anonymous IDs, for 30 days: a digest with a key of the database's own. It is what keeps late events out. Whoever has the database can test whether an ID was deleted. A user's row has no time, and an anonymous ID's the full hour after the deletion. All rows are written anew together, within an hour or so, for PostgreSQL to keep no trace of what else was written with them. |

What arrives late, or again, does not bring the user back. An event of a deleted user is not stored, whether an app, an access token that still holds or a platform stream brings it, and counts as rejected, with the reason but without a record. So a refund that comes after the deletion is not in the series. An event under one of their anonymous IDs is dropped when it occurred before the end of the hour of the deletion; a later one is a new visitor's. Linking an anonymous ID to a deleted user fails with `MAST_CONFLICT`. The same ID in another app is another user.

### Anonymous IDs

An anonymous ID that was linked to the user stands for them until the link, and for nobody after it. One that was never linked goes too, with all of its events, when stored events have it together with this user and with no other. When another user's event or link has it, the device is shared: events of nobody under that ID stay as they are, and only those that name the user are changed. mast finds this out from what is in PostgreSQL when it starts on the user's events, not from the archive; what it finds goes from the archive as well.

### What can still be found out

The times of events, their names and values, and which variant a user got are kept, for series and experiments depend on them. So this is not anonymous to whoever has the database and knows more:

- Who knows the user's ID and about when they were active can guess from the times which events were theirs, the more easily the fewer users were deleted. When they were made is in ward's ID, and first events follow soon after. A record of another system with exact times, such as of a payment, does the same.
- An experiment's variant follows from a user's ID, so several of them narrow the choice.
- An app with a single deleted user has all of `erased:` from them.
- PostgreSQL notes with each row which transaction wrote it last (`xmin`). A user's sign-up is erased in the same transactions as their other events, or in ones close by, so that ties them together although their random values differ.
- PostgreSQL keeps old versions of rows on disk until it has vacuumed, samples of values until it next analyzes a table, and everything in its WAL and backups until they expire.

**Rules and audiences that name the user are not changed.** A release is what was published, with its checksum, and mast never publishes on its own. mast logs a warning with the flag, the rule and the environment, and `mast user status` lists the rules of the latest release and the draft that name a deleted user. Take the ID out and publish. Older releases keep it, as the record of what was served.

### Deletions that mast missed

NATS keeps ward's events for a limited time. mast misses deletions when it was away for longer, when a backup was restored, and those from before this version, which stored `user.deleted` as an event and deleted nothing. A command finds the users of an app whom ward no longer has:

```sh
mast user delete APP [ID...] [-yes] [-config FILE]
mast user status APP [-config FILE]
```

`mast user delete shop` lists them, with how much is stored of each, and changes nothing. With `-yes` it asks ward again and deletes them, and returns when nothing in PostgreSQL has them; the archive follows with its job. The mast that serves can go on meanwhile. Without IDs it goes through every user that mast has something of. With IDs it looks at those alone, by the same rules; one who was deleted before is gone through again, which does no harm.

It asks ward with a secret key of the app, at `ward.origin`, or at `auth.issuer` when that is not set. Enter the key on the app's settings page in the console; mast takes only one that reads, `rk_`, since any other could give a user of the app every role.

It deletes only whom ward clearly says it does not have, by ward's own kind of ID, and nobody when the key is not the app's or when ward knows none of the app's users, which looks like the wrong ward. Without IDs it also stops when somebody whom ward does not have was made after everyone whom it has, which looks like a ward on old data: it lists them with when they were made, for you to compare and to name. It ends with 0 when all is done or listed, 1 when some could not be settled or it stopped, and 2 for a mistake in the command or the configuration. Machines are left alone: what mast has of them says nothing of a person.

`mast user status shop` tells which deletions are under way, and which rules name deleted users.

### Cold archive

Deleting users from the archive reads all of an app's objects, so it is done for many users in one go, `archive.erase_every` apart. With S3, the key needs to list the bucket and get objects besides putting them. With `archive.enabled = false`, an archive from before is not looked at, and the users stay under way in `mast user status`: turn it on to have them deleted.

An object that cannot be read or written does not hold up the others. mast logs its key, counts it in the metric `mast_archive_objects_unreadable_total`, and says in `mast user status` that the users are still in the archive; it tries again after `archive.erase_every`. Alert on the metric, and repair the object or delete it. Files whose names do not end in `.jsonl.gz` are left alone.

## When NATS is away

mast starts and serves without NATS, and `/readyz` does not depend on it: flags are answered and events taken from PostgreSQL. Its own events wait in the outbox, and those of the platform in their streams. When NATS comes, also for the first time, mast makes its stream and subscriptions and goes on, with nothing lost that the streams still have.

Since the readiness check no longer tells, alert on the metric `messaging_client_connected{messaging_system="nats"}`, 0 while there is no connection. mast logs "not connected to NATS yet", "disconnected from NATS" and "reconnected to NATS". An account that NATS refuses looks the same: mast goes on trying. A platform event that cannot be stored is tried until it is, at most 5 minutes apart, and never given up.

Two lines in the log tell of events that are not stored. `platform event type not known to this version`, at INFO and once for each `type` and start, is a type that a service added after this mast was built: nothing is wrong, and a later mast takes it. `platform event skipped`, at WARN, is an event that mast cannot read, and is lost: alert on that one.

## What happens when you roll back?

Suppose the shop publishes an off rule for `pay`, turns it on, then uses the emergency kill switch. A rollback to the original rules leaves the switch in place. Until an operator restores the flag, clients use their own fallback because the snapshot omits the key. After restoration the snapshot includes the key with the value `false`.

<a href="https://images.luminyra.dev/luminyra/github/mast/demo.webp"><img src="https://images.luminyra.dev/luminyra/github/mast/demo.webp" alt="In shop production, v3 kills pay. Rolling back to the v1 rules in v4 leaves pay out of the snapshot. Explicitly restoring it in v5 returns pay with value false." width="960"></a>

The [rollback test](internal/application/flags/kill_test.go) checks the release, server evaluation and client snapshot.

## When a release cannot be read

A release that a later mast published may have what this one does not know, after going back or while replicas are of two versions. It is then `unreadable` in the list of releases and in the console, and flags are answered with the last release that can be read, with these rules:

- **What is killed stays killed.** A flag that the unreadable release has as killed, as far as its JSON tells, is killed.
- **A flag can still be killed**, in the console or with `KillFlag`. There is nothing to publish anew, so the kill is noted beside the release. It holds within seconds: browsers no longer get the flag, and backends with the Go SDK of this version or later kill it in the release that they have. **Backends with an older SDK do not hear of it**, and the flag stays on there until the next release. The console says so, and marks them under Instances. A flag that only the unreadable release has is listed on that release's page, and is killed there, for backends that have that release.
- **Nothing can be published, drafted or restored**: `MAST_FAILED_PRECONDITION`, with the versions and how to go on.
- **Rolling back gets past it.** The console offers it above every page of the environment, says who published what is lost, and asks. By the API it takes `"overUnreadableVersion"` beside `"targetVersion"`. What the unreadable release changed is not in the new one. It stays in the list of releases.
- **Or it is repaired**, by running a mast that can read it. mast tries again every 2 seconds.

Either way, no kill is lost:

| After | A flag that was killed meanwhile |
| --- | --- |
| Rolling back | is killed in the new release, and so is one that the unreadable release had as killed |
| Repairing | is killed on top of the release that can be read again, also for backends that have that already, and in the next release, whatever that says |
| Neither has the flag | stays noted, and is killed when a release brings it back |

After a repair, backends with an older SDK that already have the release still have the flag on. The console says so for as long as a kill is in no release, and "Write into a new release" makes one that has it; by the API, that is killing the flag again.

Only restoring the flag takes a kill back, once the latest release can be read. The kill is in the audit log with `unreadable_version`, and `flag.killed` tells of it with version 0.

**A draft that cannot be read** keeps flags from being edited, and nothing else: they can be killed, restored and rolled back. Discard it on the draft's page, or run a mast that can read it. A draft that was made from an unreadable release cannot be compared with what is live; the console warns that publishing it brings back what that release changed.

When no release of an environment can be read, flags are errors there, never without a value, and kills still reach backends.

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

mast tells the app of published releases, killed flags, concluded experiments and, with `events.enabled`, of each event it took. `mast.Events` has a function for each, and the same ones serve a webhook, `mast.Webhook`, and NATS, `mast.NewConsumer`: see the [SDK](sdk/go/README.md#events).

## Development

```sh
make generate   # regenerate api/gen/go from api/proto/mast
make check      # fmt-check, tidy, vet, fix, caskvet, race tests across root/event/sdk, integration
make integration  # every test, against a disposable PostgreSQL, NATS and SeaweedFS in Docker
make build      # build bin/mast
```
