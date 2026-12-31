# Changelog

All notable changes to mast are documented in this file.

## [Unreleased]

## [0.10.0] - 2027-01-01

Released as `v0.10.0`.

### Added

- api: A rollback can name the release it replaces in `expected_base_version`. It is then a conflict when another one has come out since. Without it, it replaces whichever is the latest, as before.
- api: `Evaluate` takes a `document_json` to evaluate instead of a release or the saved draft. Read-only keys cannot use it.

### Dependencies

- Require `api v0.3.0`.

## [api 0.3.0] - 2027-01-01

Released as `api/v0.3.0`.

### Added

- [`api`](https://github.com/luminyra/mast/compare/api/v0.2.1...api/v0.3.0): `RollbackReleaseRequest.expected_base_version` names the release that a rollback replaces, and `EvaluateRequest.document_json` is a document to evaluate instead of a release or the saved draft. Servers before `v0.10.0` do not know them.

## [sdk/typescript 0.1.1] - 2026-12-31

Released as `sdk/typescript/v0.1.1`.

### Added

- clients: The TypeScript client is on npm: `npm install @luminyra/mast`.

## [0.9.0, sdk/go 0.1.1] - 2026-12-31

Released as `v0.9.0` and `sdk/go/v0.1.1`.

### Upgrading

- A migration changes the indexes of `erasure_visitors`. Until every replica runs this version, those of an older one cannot take a deletion of a user, which stays in ward's stream until one can.
- **A gateway in front of the console's calls has to send the access token along.** quay does so by default; see `forward_credential` there.

### Changed

- The roles of `auth.console_app` count with an access token of ward's alone. The identity that a gateway signs still says who the users of an app are, at the edge and in the API, but gives nobody a role in mast: every service behind the gateway has the secret to sign with.
- An event is rejected when its `subject_id`, `anonymous_id`, `org_id` or `source` has more than 128 characters, or its `value` is beyond ±1e15. The rest of its batch is taken.
- Development: `deploy/compose.yaml` publishes its ports on 127.0.0.1 alone, and `deploy/dev.sh` makes a password for its PostgreSQL. A `mast.local.toml` from before keeps the old one; the script says how to change it.

### Fixed

- An hour or a day of events that cannot be counted no longer holds up the metric series of all apps, and with them the archive. It is passed over and logged. Values beyond the new limit that are already stored are left out of sums and experiments.
- A user with a very long anonymous ID can be deleted, and an app whose deletions fail no longer holds up those of other apps, in PostgreSQL and in the archive.
- The results of an experiment can be stored when the mean of the control is next to nothing. The relative lift is then 0.

### Dependencies

- Requires `vane v0.2.4`, which evaluates shared prerequisites of flags once. The same holds for the Go SDK.

## [sdk/kotlin 0.2.0] - 2026-12-31

Released as `sdk/kotlin/v0.2.0`.

### Added

- clients: The Kotlin client is a Kotlin Multiplatform library for the JVM, Android and iOS.

### Changed

- clients: **Breaking** in Kotlin: `httpClient` is a Ktor `HttpClient` instead of an `OkHttpClient`, network failures are `kotlinx.io.IOException` (still `java.io.IOException` on the JVM and Android), and Android needs API 26.

## [0.8.0] - 2026-12-31

Released as `v0.8.0`.

### Dependencies

- Require `dove v0.7.0`, `mast/sdk v0.3.0`, `ward/sdk v0.15.0`.

### Changed

- clients: A request takes at most 30 seconds, in Swift 30 seconds without data, plus the wait of a long poll. TypeScript waited without a limit; set `timeoutMs` for another one.
- clients: The clients are generated from `clients/openapi.json`, which a Go test compares with the handlers. Names and signatures stay.

### Fixed

- clients: Kotlin refuses an enrollment key with a service prefix, such as `berth_enroll_`, as TypeScript and Swift do.

## [sdk 0.3.0] - 2026-12-31

Released as `sdk/v0.3.0`.

### Added

- sdk: `sdk/admin` calls mast's operator API from a trusted backend, with the operator's Ward access token on each call through `AsOperator`. It also reaches flags, events and experiments.

## [0.7.4] - 2026-12-30

Released as `v0.7.4`.

### Fixed

- Propagate ID generation failures while recording ingest errors.

## [0.7.3] - 2026-12-30

Released as `v0.7.3`.

### Fixed

- Require a single bounded ingest batch and limit Ward probe responses.
- Use shared console middleware and Ward user checks.

## [0.7.2, api 0.2.1, sdk 0.2.1] - 2026-12-29

Released as `v0.7.2`, `api/v0.2.1`, `sdk/v0.2.1`.

### Dependencies

- [`mast`](https://github.com/luminyra/mast/compare/v0.7.1...v0.7.2) updates its Go module dependencies, including `obs/otelcask v0.1.6`, `trans v0.8.1`, `trans/rest v0.7.1`, `veto v0.4.1`.
- [`api`](https://github.com/luminyra/mast/compare/api/v0.2.0...api/v0.2.1) updates its Go module dependencies, including `trans/rest v0.7.1`.
- [`sdk`](https://github.com/luminyra/mast/compare/sdk/v0.2.0...sdk/v0.2.1) updates its Go module dependencies, including `resil v0.8.1`, `trans/rpc v0.8.1`.

## [0.7.1] - 2026-12-29

Released as `v0.7.1`.

- Route settings, flags, experiments and event commands through writ.

## [0.7.0] - 2026-12-28

Released as `v0.7.0`.

- Query ordered conversion funnels by campaign, channel, placement, link and referral source. Attribute Ward registrations to an eligible first or last visit in the preceding 30 days.
- Reserve Beacon event and visitor identifiers for trusted application publishers. Identity binding is idempotent and rejects conflicting claims.

## [0.6.0] - 2026-12-28

Released as `v0.6.0`.

### Added

- **When ward deletes an app, mast deletes everything of it**: the app with its keys and webhook at once, then its flags, experiments, schemas, events and series, and its archive with the next run of the archive. It hears of it from ward on the platform stream, asks ward whether the app is gone, and needs a ward that sends `app.deleted`. There is nothing to configure and no database change; apps deleted before are not found by it.

### Changed

- The standalone `web/` directory has been removed. Use the [mast management pages in Deck](https://github.com/luminyra/deck/tree/main/modules/mast).

## [0.5.0] - 2026-12-27

Released as `v0.5.0`.

### Changed

- Web console: the settings of an app are called App settings, and stand in the order that every console has: its status, what the service does for it, its webhook, the keys for its backends, its key at ward, and deleting it. An app is set up rather than added, as it is made at ward. The language, the scheme and the theme color are in the top bar alone.
- Web console: a flag, a release and an experiment open in a dialog over the list, each with an address of its own. The list keeps its filters and its place. What was typed there and not saved is asked about before it is lost.

## [0.4.0] - 2026-12-27

Released as `v0.4.0`.

### Before you deploy

- `0001_init.sql` changes in place. A database made by an earlier version needs this, with mast stopped and the database backed up. It is for the schema of v0.1.0 to v0.3.0, whose checksum is `27da951d…`:

  ```sql
  BEGIN;
  CREATE INDEX identity_aliases_subject_idx ON identity_aliases (app_id, subject_id);
  CREATE TABLE erasure_key (
      secret BYTEA NOT NULL
  );
  CREATE UNIQUE INDEX erasure_key_one_idx ON erasure_key ((true));
  INSERT INTO erasure_key (secret) VALUES (sha256(convert_to(gen_random_uuid()::text || gen_random_uuid()::text, 'UTF8')));
  CREATE TABLE erased_identities (
      app_id TEXT NOT NULL,
      digest TEXT NOT NULL,
      until  TIMESTAMPTZ NULL,
      mixed  BOOLEAN NOT NULL DEFAULT false,
      PRIMARY KEY (app_id, digest)
  );
  CREATE TABLE erasures (
      id          TEXT PRIMARY KEY,
      app_id      TEXT NOT NULL,
      subject_id  TEXT NOT NULL,
      replacement TEXT NOT NULL,
      secret      BYTEA NOT NULL,
      stage       TEXT NOT NULL,
      erased_at   TIMESTAMPTZ NOT NULL,
      UNIQUE (app_id, subject_id)
  );
  CREATE INDEX erasures_stage_idx ON erasures (stage, app_id, erased_at);
  CREATE TABLE erasure_visitors (
      erasure_id   TEXT NOT NULL REFERENCES erasures (id) ON DELETE CASCADE,
      app_id       TEXT NOT NULL,
      anonymous_id TEXT NOT NULL,
      subject      TEXT NOT NULL,
      replacement  TEXT NOT NULL,
      since        TIMESTAMPTZ NOT NULL,
      linked_at    TIMESTAMPTZ NOT NULL,
      until        TIMESTAMPTZ NOT NULL,
      PRIMARY KEY (app_id, anonymous_id, until)
  );
  CREATE INDEX erasure_visitors_erasure_idx ON erasure_visitors (erasure_id);
  CREATE TABLE erasure_scans (
      app_id   TEXT NOT NULL,
      stage    TEXT NOT NULL,
      position TEXT NOT NULL DEFAULT '',
      failed   INTEGER NOT NULL DEFAULT 0,
      PRIMARY KEY (app_id, stage)
  );
  UPDATE cask_migrations SET checksum = '0c07a3237922500ce8e8250945049fc93cdd1437a9f50bba51970c5edc5ad154' WHERE version = 1;
  COMMIT;
  ```

  Then, and for a database of main from before the apps were in it, whose checksum is `0c07a323…`:

  ```sql
  BEGIN;
  CREATE TABLE apps (
      app_id        TEXT PRIMARY KEY,
      enabled       BOOLEAN NOT NULL DEFAULT true,
      events_only   BOOLEAN NOT NULL DEFAULT false,
      ward_key      TEXT NOT NULL DEFAULT '',
      ward_key_hint TEXT NOT NULL DEFAULT '',
      revision      BIGINT NOT NULL,
      created_at    TIMESTAMPTZ NOT NULL,
      updated_at    TIMESTAMPTZ NOT NULL
  );

  CREATE TABLE app_keys (
      id         TEXT PRIMARY KEY,
      app_id     TEXT NOT NULL REFERENCES apps (app_id) ON DELETE CASCADE,
      name       TEXT NOT NULL,
      kind       TEXT NOT NULL CHECK (kind IN ('read', 'publish')),
      env        TEXT NOT NULL DEFAULT '',
      digest     TEXT NOT NULL UNIQUE,
      hint       TEXT NOT NULL,
      created_at TIMESTAMPTZ NOT NULL,
      created_by TEXT NOT NULL DEFAULT '',
      CHECK ((kind = 'read') = (env <> ''))
  );
  CREATE INDEX app_keys_app_idx ON app_keys (app_id, created_at, id);

  CREATE TABLE app_webhooks (
      app_id     TEXT PRIMARY KEY REFERENCES apps (app_id) ON DELETE CASCADE,
      enabled    BOOLEAN NOT NULL,
      settings   JSONB NOT NULL,
      secrets    TEXT NOT NULL DEFAULT '',
      hints      JSONB NOT NULL DEFAULT '{}',
      revision   BIGINT NOT NULL,
      updated_at TIMESTAMPTZ NOT NULL
  );

  CREATE TABLE settings_revision (
      id       BOOLEAN PRIMARY KEY DEFAULT true CHECK (id),
      revision BIGINT NOT NULL
  );
  INSERT INTO settings_revision (revision) VALUES (1);
  UPDATE cask_migrations SET checksum = 'f73b9036ef18c19f19f9da8f5d0bf96a046e019117686649983142c86740529d' WHERE version = 1;
  COMMIT;
  ```

  Then, and for a database of main from before kills beside a release, whose checksum is `f73b9036…`:

  ```sql
  BEGIN;
  CREATE TABLE IF NOT EXISTS flag_kills (
      app_id    TEXT NOT NULL,
      env       TEXT NOT NULL,
      flag_key  TEXT NOT NULL,
      comment   TEXT NOT NULL DEFAULT '',
      killed_by TEXT NOT NULL DEFAULT '',
      killed_at TIMESTAMPTZ NOT NULL,
      PRIMARY KEY (app_id, env, flag_key)
  );

  ALTER TABLE flag_instances ADD COLUMN IF NOT EXISTS takes_kills BOOLEAN NOT NULL DEFAULT false;
  UPDATE flag_instances SET takes_kills = false;

  UPDATE cask_migrations SET checksum = 'a00fe81101a79265b1c0629fc828b8755d2ca92d6e0e0d32cb854c20b7e15cce' WHERE version = 1;
  COMMIT;
  ```

  The mast of main from before runs on that, too, once the checksum is set back to `f73b9036…`. It does not know of `flag_kills`, and would serve the flags in there: publish in each environment first, until the table is empty.

  An older mast does not start on it: go back with the backup. What was deleted meanwhile is then there again, until mast reads ward's events again or [an operator deletes it](README.md#deletions-that-mast-missed).
- **Move the apps into the database.** mast refuses `[[apps]]`, `ward.secret_keys` and `webhooks.allow_private_networks` in its configuration. After the SQL, and before mast starts, write the new file without them and with `[secrets]`, and run `mast import old.toml -yes -config mast.toml`: see [the README](README.md#moving-apps-out-of-the-configuration-file). Keys, flags, experiments and events stay as they are. To go back, put the file from before back with the backup of the database.
- Give those who are to set up apps the role `mast.settings` in the console's app. Until somebody has it, an operator's key can.
- Replace till and mast together, as said under Changed: stop till, let mast take what waits in till's stream, and start both anew. ward, lark and bell can go before or after.
- The upgrade deletes nobody whom ward deleted before it. Once mast runs, [have `mast user delete` find them](README.md#deletions-that-mast-missed), which takes a secret key of each app from ward, entered in the console.
- With the archive in S3, let its key list the bucket and get objects besides putting them. In a bucket that keeps old versions, have those expire.
- Alert on `messaging_client_connected`, since `/readyz` no longer tells that NATS is away, and with the archive on `mast_archive_objects_unreadable_total`.
- The new `archive.erase_every` and `[ward]` settings are optional. Remove them before going back to v0.3.0, which refuses them.

### Added

- The console can be embedded in [deck](https://github.com/luminyra/deck), one console for all services: `web/` is a package that exports its pages and a card for deck's first page. By itself it works as before.
- **Apps, their keys and webhooks are set up in the console**, and hold within about a second, without a restart. They are in the database, and `mast.admin.v1.AdminService` under `/v1/admin/apps` changes them. Keys are made by mast, shown once and kept as digests. An app can be turned off, which is `MAST_APP_DISABLED` to its keys and users, or be limited to the platform's events, for apps that people operate services with. See [Apps](README.md#apps).
- The role `mast.settings` (`auth.settings_roles`, `MAST_AUTH_SETTINGS_ROLES`), which it takes to set up apps. A publisher may not without it. `/v1/me` says `settings`.
- `mast import` moves the apps out of a configuration file from before, once, and `mast keygen` makes the key of `[secrets]`, which seals what mast keeps of others' secrets.
- A kill switch reaches the backends of an app that is turned off. They learn which flags are killed and nothing else, with this SDK: `PollRelease` has `killed_flags` and `app_disabled` for it. Backends with an older SDK, which poll without `takes_kills`, are refused with `MAST_APP_DISABLED` as before, and try again every 2 seconds: the SDK v0.1.0 would ask thousands of times a second if it were told.
- **A flag can be killed while mast cannot read its latest release**, such as after going back to an older mast. The kill holds within seconds for backends that have the SDK of this version and for browsers, with the release that is in use, and stays in force until somebody restores the flag. `RollbackRelease` with `over_unreadable_version` gets past such a release, and the console asks before it does. Publishing is refused with `MAST_FAILED_PRECONDITION` and the way on. In `flag.killed`, `version` is 0 for a kill that no release has yet. See [When a release cannot be read](README.md#when-a-release-cannot-be-read). Backends with an older SDK do not get such a kill before the next release; the console says so, has a button that writes the kill into one, and marks those backends under Instances (`takes_kills`). `mast user status` and `mast user delete` say which release or draft they could not look into.
- An unreadable release tells its flags, for each to be killed on its page. An unreadable draft no longer keeps flags from being killed in the console, and can be discarded: `GetDraft` returns it as `unreadable` instead of an error.
- `mast_flags_stale_duration_seconds`, for how long the latest release of an environment has not been served, and `mast_flags_unreadable`, how many environments have one that cannot be read. The latter is an ERROR in the log and a notice in the console.
- `/v1/admin/deletedApps` lists the apps that were deleted, whose audit logs who sets up apps can still read.
- Webhooks have signing secrets that mast makes, and that can be rotated while the one before still signs for up to 7 days.
- Flags are answered while the database is away: snapshots and evaluations have the release that the replica served last. They failed before.
- `auth.viewer_roles`, `auth.editor_roles` and `auth.publisher_roles` name the roles in the ward app of `auth.console_app` that make somebody a viewer, an editor or a publisher in mast. The defaults take `mast.viewer`, `mast.editor` and `mast.publisher` besides the names of before, so nothing changes until you set them. In an app that several services share, give people only the new names, and [stop taking the plain ones](README.md#the-consoles-app): a `publisher` there could publish in every service. An older mast refuses the three settings: take them out before going back.
- mast takes every type of event that till and lark send today: `till.subscription.cancellation_needed`, `lark.report.created` and `lark.report.settled` are new. It takes murmur's too, posts, comments, reactions and reports, with a `[[platform]]` named `murmur`. They leave out what anyone wrote.
- `mast check` warns when one of these lists still takes a plain name while another takes only mast's own.
- `Events.AppID` of the SDK: a receiver that serves one app names it, and events of any other are logged and dropped.
- **When ward deletes a user, mast deletes what it stores of them**: their anonymous IDs at once, and then, in the background, who they were in stored events, rejected events, queues and the archive. Metric series and experiments keep their numbers. Events of theirs that arrive late or again are not taken, and linking an anonymous ID to them fails with `MAST_CONFLICT`. The README says [what is deleted, replaced and kept, and for how long](README.md#when-a-user-is-deleted). mast stored `user.deleted` as an event and did no more.
- `mast user delete` finds and deletes users whose deletion mast missed: it asks ward about each that it has something of, with the app's key at `ward.origin`, and only lists them without `-yes`. `mast user status` shows what is under way and which flag rules name a deleted user. mast changes no rule on its own, and logs a warning.
- `archive.erase_every` (`MAST_ARCHIVE_ERASE_EVERY`), 24 hours by default: how often deleted users are taken out of the archive.
- `mast_archive_objects_unreadable_total`: objects of the archive that deleted users could not be taken out of, since they could not be read or written. The log has their keys.
- `NewConsumer`, `Subjects` and `Events.Dove` in the SDK receive mast's events over NATS, with the same functions as the webhook.
- `messaging_client_connected{messaging_system="nats"}`: whether mast is connected to NATS.
- The console names an app, and shows its icon, as [ward](https://github.com/luminyra/ward) does, in place of its ID. It reads them from the browser, at ward's public `/oauth2/apps`, and keeps them for a minute; while ward is out of reach, or is one without icons, and for an app that ward does not know, the ID stands there as before. The console's `Content-Security-Policy` needs ward's origin in `img-src`, beside `connect-src`; the nginx image does that by itself.
- `data.userId` in `event.ingested`: the user the event is about, under the name that all services' events share.
- Read-only keys, `mr_`: one syncs and evaluates the flags of one app and environment and reports events and instances, may link an anonymous ID to a user, which holds in every environment of the app, and cannot publish, kill, roll back or change anything else. An event ID counts once in an app, and `limits.ingest_per_window` is the app's, so what one environment's key reports can still get in the way of another's. The SDK works with them as it is. `mk_` keys do what they did.
- Create and revoke app keys on the console's settings page. mast shows a new key once and stores its digest in the database. `mast import` accepts `read_keys.<env>` under `[[apps]]` in the old file.
- The console marks events of the platform, and those that an app reported under a platform service's name.
- The web console draws how flags answer, from a flag through its rules and audiences to the value returned, with the share each rollout lets in. Pressing a rule changes its share, into the draft. A draft and a release are drawn as before and after, above their text. On a phone, and for who prefers it, the same is a table.
- The console draws which release each service and instance runs, and says of one that refused a release why, with the way to the flag.
- An experiment's page shows its primary event day by day and whether the split is as it was set; the list of experiments shows how each stands.
- `pnpm look` serves the console over made-up data; no mast has to run.
- The console's `config.json` takes a `look_domain`, such as `example.com`: the language, the scheme and the theme color picked in one console below it are then those of all, and so are the first two when picked on the login page of a ward with the same `look_domain`. Without it nothing changes. An older console ignores it.

### Changed

- The console names the roles that it speaks of as mast is configured with them by default, such as `mast.viewer`, and no longer the plain ones.
- `[[apps]]` and `ward.secret_keys` are gone from the configuration, and `webhooks.allow_networks`, a list of networks, takes the place of `webhooks.allow_private_networks`. A webhook's address must be https, unless it is in one of them.
- `mast key` makes operator keys alone, with `-operator`; `mast check` no longer counts apps.
- Platform streams take the events of the apps in the database, as they are when an event comes.
- `/v1/apps/{app_id}/settings` no longer has `keys` and `webhook`: `AdminService` has them.
- Releases and the audit log name the key that made a change, `key:<app>/<name>`; before, all keys of an app were `key:<app>`. Names are unique in an app.
- A key of an app at ward must only read, `rk_`, which takes ward's of 26 December 2026 or later. `mast import` leaves out one that starts with `sk_` and says so.
- A webhook's address is kept as a secret, and only its host and end are shown.
- A backend that waits for a release is refused within seconds when its key is revoked.
- `ward.user.*` events have no `phone_verified`, which ward no longer tells, and `ward.user.deleted` has no properties. Those stored before keep theirs.
- mast starts without NATS and stays ready while it is away. It went out of service with it, though flags and events need only PostgreSQL, and did not start. Its subscriptions are made when NATS comes, and an account that NATS refuses no longer stops the start: the metric and the log tell.
- A platform event that mast cannot store, as when PostgreSQL is away, is tried until it can. It was dropped after 50 attempts, about an hour.
- Events of ward's machines are stored without `owner_user_id`.
- **Breaking:** the bodies of mast's events, in webhooks and on NATS, are `{"type","timestamp","data"}`, as those of all services: the `appId` beside `type` is gone, and `data.appId`, which was always there, says the same. In the event module `Message` is dove's envelope, without `AppID`.
- **Breaking:** till's events are read with the shared body, of a till that sends it. An event of an older till is skipped with a warning, so replace till and mast together, once mast has taken what waits. Events of ward are read with the app in their subject or without, through the same durable consumer.
- **Breaking:** a ward user without a role in mast gets and reports only what is their own ([who may do what](README.md#who-may-do-what)). With a token of the app they could read an environment's rules through `…/sync`, with the user IDs and descriptions in them, report events and link anonymous IDs in the name of others, and list made-up backends. Now:
  - `PollRelease` (`…/sync`) and `ReportInstance` fail with `MAST_FORBIDDEN`. Call them with an `mr_` key, as the Go SDK does.
  - `Snapshot` is of the token's user. A `caller` that names another subject, organization or app, or any roles, scopes, authentication method or attributes, fails with `MAST_OTHER_USER`. Leave out all but `platform` and `client_version`; for flags that depend on attributes, ask from the backend with a key.
  - `IngestEvents` puts the token's user and organization on events, and rejects those that name another. Report events about other users from the backend with a key.
  - `AliasIdentity` links to the token's user, fails with `MAST_OTHER_USER` for another, and with `MAST_CONFLICT` when the anonymous ID is another user's already.
- **Breaking:** the edge endpoint for events takes a `subject_id` or an `org_id` only with the access token of that user, and rejects other events that have one. It took any without a token, and put the token's user on events that named another. Without a token send `anonymous_id` alone, or report from the backend. Events queued for a user should go before they sign out.
- **Breaking:** the edge endpoint for events answers 401 to a token that does not hold, and 503 when ward's keys cannot be had, in place of taking the events as nobody's. Get a new token and send them again.
- **Breaking:** the roles `viewer`, `editor`, `publisher`, `admin` and `operator` count in mast only when they were given in the ward app of `auth.console_app`, for every app as before. mast went by the name alone, so that a `publisher` of any app it served could publish that app's flags and open the console, and an `operator` could do so in all. Give those who manage flags a role in the console's app. Without `auth.console_app`, only keys manage.
- **Breaking:** a `viewer` can no longer report events and instances or link anonymous IDs, which takes an `editor`.
- An RPC or an endpoint of the console whose callers are not declared is refused to everybody.
- Events that apps report, over gRPC, HTTP or the edge endpoints, are rejected when their `event_id` starts with `ward:`, `till:` or `lark:`, or their `source` with `platform:`, whatever the case, and with space before it or invisible characters in it too. An app could pass its own events off as the platform's, or take the ID of a payment, whose event mast then dropped as sent twice. Names such as `till.payment.succeeded` stay free to a backend.
- The console says what went wrong in its own language, with mast's original message under it, and names what to do.
- The edges of fields and buttons in the web console are lighter and alike, and darken when pointed at or when the system asks for more contrast; a field, its label and the button beside it line up. When a flag's rollout starts and ends is picked from a calendar in the console's language, with a time beside it, not in the browser's own field.
- The language, the theme color and the scheme are three buttons in the console's top bar. The user menu no longer has them, and on a phone it shows the picture alone.
- The web console is orange until another color is picked, so that one sees which console it is. The crumbs stand in the top bar.
- A schema is deleted from the menu of its row in the web console, as things are in the other consoles.

- **Breaking:** whoever has no access token is the subject `anon:<anonymous ID>` in flags, experiments and metric series, in place of the bare ID. Sending a user's ID as an anonymous one gave that user's flags, and an exposure sent so moved the user to another variant of an experiment. See [anonymous visitors](README.md#anonymous-visitors).
  - Rules whose `subjects` list anonymous IDs need `anon:` before them.
  - Visitors get new places in percentages and splits, once. Users keep theirs. An experiment that runs over visitors should be started anew: a visitor may see another variant than the one they were first counted in.
  - Stored events stay as they are; they count under the new subject from when they are next read. Series already counted keep their numbers.
  - Listing events by `subject_id` finds an anonymous ID as `anon:<ID>`.
- **Breaking:** an event sent without a token does not count for the user that its anonymous ID is linked to when it arrives after the link. Whoever knew the ID could report in the user's name. Send events with the token after signing in. Those from before the link count as they did, and so do those that a backend reports with the anonymous ID alone. Those it reports of `anon:<anonymous ID>` after the link are the visitor's.
- **Breaking:** the edge endpoint for flags answers 401 to a token that does not hold, and 503 when ward's keys cannot be had, in place of the flags of nobody.
- **Breaking:** events of browsers and apps are stored under `client:<sender>:<their ID>`, with the source `client` or `client:<source>`, was `edge`. A user could take the ID of an order before the backend reported it, whose event was then dropped as sent twice, and so could one user or visitor from another: `<sender>` is a digest of the token's user, or of the anonymous ID. One sent before the upgrade and again after it counts twice. A backend's `event_id` must not start with `client:`.
- **Breaking:** browsers and apps cannot report events whose name starts with `ward.`, `till.` or `lark.`. Report them from the backend, or under another name.
- What users and visitors report no longer counts towards the limit of the app's backend. One user, or one address without a token, may report `limits.client_per_window` events, 1,000 by default, all users together `limits.users_per_window` and all visitors together `limits.visitors_per_window`, 10,000 each, so that visitors keep no user out. An older mast refuses the three settings: take them out before going back. **Behind a proxy or a gateway, set `http.trusted_proxies`**, or all visitors share one limit. mast warns once when a request has `X-Forwarded-For` and came from an address that is not in it.
- A token whose user has an ID that starts with `anon:` is refused, as its user would be taken for a visitor.
- An endpoint of the console that does not say who may call it is refused to operators and `mk_` keys too, and the endpoints of the edge now have to say it as well.
- `mast check` warns when `auth.console_app` is unset, has space around it, is also served, or does not exist at ward. It asks ward with one request that carries that ID alone; without an answer it says so, and so it does of a redirect, which it does not follow. A warning does not fail the check.

### Fixed

- Adding an app while ward is out of reach no longer locks out the users of every app until it is back: mast keeps the keys of ward that it has. It checks tokens, app IDs and ward keys with `ward/sdk/apps` now, as the other services do. A user of an app that is gone is in the log at info, with the app.
- The edge endpoints know the user behind a gateway that signs the identity and keeps the token to itself, as the API does.
- A backend's poll for a release that brings nothing new is answered instead of failing with `DeadlineExceeded`. mast ended each after 10 seconds, though the SDK waits 25 by default: the SDK logged "mast flag sync failed" about every 12 seconds, did not poll for 2 seconds after each, and never reported the instance again, so that mast stopped listing it after two minutes. mast now answers before the call's deadline, also to older SDKs, and the SDK's polls carry a deadline of their own, which also ends one over a connection that died unnoticed.
- mast stops at once while backends poll it for releases. It waited for their polls, up to 22 seconds with the default `lifecycle`, and then exited with an error. A poll that comes while it stops fails with `MAST_UNAVAILABLE`, and backends try again after 2 seconds.
- The SDK polls once a second at most when mast answers at once that nothing is new, as it does for a context that ends within half a second. It polled again without a pause.
- Events of ward, till and lark no longer count towards the `limits.ingest_per_window` of their app. An app that reported more than that, or a browser that did it at the edge, held up its own payments, and mast dropped them after an hour of tries.
- The console takes over a language and a scheme from its address only when they come with the answer to its own sign-in.
- What the console says about a sign-in at ward that failed is in the language of the page.
- After a restart of PostgreSQL the first requests no longer fail with an internal error: mast does not use a pooled connection that the server has closed, with the driver of `cask/postgres`, and begins a transaction again when its connection is lost meanwhile.

### Security

- An error about the configuration no longer quotes a value that is malformed or lacks its quotation marks, which may be a secret, and one about `nats.url` does not quote the address, which may hold a password.
- **Breaking:** `telemetry.otlp_endpoint` must be `host:port` or a gRPC target such as `dns:///collector:4317`; one with `http://`, `https://` or a password is refused at the start, without quoting it. A `nats.url` needs a scheme or a port, as in `nats://nats` or `nats:4222`: a password in its place was looked up as the name of a server, and the log told it.
- `mast check` finds a malformed `nats.url`, such as a host name alone, and so does the start, before it connects to anything. Until now only the attempt to connect did.

## [sdk 0.2.0] - 2026-12-27

Released as `sdk/v0.2.0`.

### Added

- sdk: `NewConsumer`, `Subjects` and `Events.Dove` receive mast's events over NATS.
- sdk: a client takes a read-only key, `mr_`, too.
- sdk: `Events.AppID`: a receiver that serves one app names it, and events of any other are logged and dropped.

### Changed

- sdk: requires api v0.2.0, event v0.2.0 and dove/envelope v0.2.0.

## [event 0.2.0, api 0.2.0] - 2026-12-27

Released as `event/v0.2.0`, `api/v0.2.0`.

### Added

- event: `userId` in `EventIngestedData`, for an event of a user.
- api: `mast.admin.v1.AdminService`, which sets up apps, their keys and webhooks.

### Changed

- **Breaking:** event: `Message` is that of dove/envelope, the body that the events of all services share. The app is in the data, as `appId`.
- event: requires dove/envelope v0.2.0.

## [0.3.0] - 2026-12-23

Released as `v0.3.0`. The schema is unchanged. Only the console changes; deploy it again.

### Changed

- The console has a new look, shared with ward's: white cards on a cool page, in place of tickets on paper. The overview shows, in place of a large drawing, what waits for somebody, such as an instance that refused the release or a killed flag, and the latest releases. The sign-in at ward keeps the language and the scheme picked here, and brings back what is picked there.
- The console's shell, tables, forms and dialogs come from `@luminyra/console`, the package Luminyra's consoles share, in place of its own copies. Pages, fields and permissions are the same.

### Fixed

- A list that could not be read says why in place of its rows, and no longer also says that it is empty.
- In the user menu, the arrow keys reach the theme colors.
- A detail page has its heading while it loads, and when it cannot be read.
- A quick second click on the button of a dialog or a form no longer sends it twice.

## [0.2.0] - 2026-12-23

Released as `v0.2.0`. The schema is unchanged. Only the console changes; deploy it again.

### Changed

- The web console has the ticket look of ward's console, from `ticket.css` of `@luminyra/theme`: the way around it on a blue field, the page on a white sheet torn along the perforation, and tickets for the overview, flags, releases and experiments. The sign-in page is the same ticket, with mast's signal flags on its stub, and the logo is the one of mast's README. Pages, fields and permissions are the same.

### Fixed

- The web console's loading placeholders show again.
- An experiment's results fit a phone and a small window.
- Line numbers in the web console's diffs and documents are legible, code scrolls from the keyboard, and screen readers get one main landmark and a name for every field of a flag, a schema and an experiment.

## [0.1.0] - 2026-12-23

Released as `api/v0.1.0`, `event/v0.1.0`, `sdk/v0.1.0`, `v0.1.0`. The first release, of the service and its three Go modules.

`0001_init.sql` changed in place. A database of the first mast needs this, with mast stopped and the database backed up:

```sql
CREATE SEQUENCE flag_draft_revisions;
ALTER TABLE flag_drafts ADD COLUMN revision BIGINT;
UPDATE flag_drafts SET revision = nextval('flag_draft_revisions');
ALTER TABLE flag_drafts ALTER COLUMN revision SET NOT NULL;
CREATE INDEX events_received_at_idx ON events USING brin (received_at) WITH (pages_per_range = 32, autosummarize = on);
DROP INDEX ingest_errors_app_time_idx;
CREATE INDEX ingest_errors_app_time_idx ON ingest_errors (app_id, occurred_at, id);
CREATE INDEX ingest_errors_time_idx ON ingest_errors (occurred_at);
CREATE TABLE job_progress (job TEXT PRIMARY KEY, done_to TIMESTAMPTZ NOT NULL);
CREATE TABLE nodes (id BIGINT PRIMARY KEY, owner TEXT NOT NULL, host TEXT NOT NULL, expires_at TIMESTAMPTZ NOT NULL);
UPDATE cask_migrations SET checksum = '27da951d3de65a7c2901d559d161c524b4f112e3ddcaee276643ddd88e69fa3b' WHERE version = 1;
```

### Added

- Initial mast service: multi-app feature flag & experiment control plane (`vane`), event ingestion with schema validation (`veto`) and PII redaction, experiment attribution and statistical analysis (two-proportion z-test, Welch's t-test, SRM chi-square check), PostgreSQL persistence (`cask`), audit trail (`wake`), NATS/Webhook outbound (`dove`/`hail`), S3/R2/MinIO archival (`silo`), edge HTTP endpoints (`/v1/snapshot`, `/v1/events`), Luminyra platform NATS event consumers, Go SDK (`mast/sdk`), and web console (`mast/web`).
- Console endpoints: `GET /v1/login` names the ward that signs operators in, `GET /v1/me` the caller, their role and apps, and `GET /v1/apps/{app_id}/settings` how the service is set up, without secrets.
- `auth.console_app`: the ward app of the web console. Its `viewer`, `editor` and `publisher` roles hold in every app mast serves.
- `page_token` and `next_page_token` on the lists of releases, events and rejected events, and the pages of the console that show them.
- `[retention]`: `instances` (2 minutes) is how long a backend is listed after its last report, `rejected_events` (7 days) how long the record of an event that mast did not take is kept. Both were kept for good.
- Registering and deleting an event schema is in the audit log.
- The flags that are killed in a release are named in its audit log entry, `killed_flags`, and its `flag.release.published` event, `killedFlags` (`ReleasePublishedData.KilledFlags`); neither is there when there are none. The console names them as you roll back.

### Changed

- **Breaking for users of the Go modules:** mast's event types are a module of their own, `github.com/luminyra/mast/event`, on dove's `envelope`; they were `github.com/luminyra/mast/api/event`. The events themselves are the same. Errors on a body that is not an event match `event.ErrMalformed`.
- **Breaking for users of `mast/sdk`:** `Webhook{...}.Handler()` returns the `http.Handler` of an app's webhook URL, in place of `VerifyAndDispatch`, and takes `whsec_` secrets as text; `WebhookHandlers` is `Events`. It answers 401 to what mast did not sign, 413 to a body over 1 MiB, 500 when a function fails, for mast to send the event again, and 204 to an event that does not decode, which is logged: no retry would help it.
- **Breaking for users of `mast/sdk`:** `Dial` takes dial options as arguments, and the new `Connect` the options of `trans/rpc`, such as a TLS configuration, a discoverer or tracing; `ClientConfig.TLS`, `ClientConfig.DialOpts` and `NewClient` are gone. `ClientConfig` can be filled by conf, and its `Key` is required.
- A platform event of a type that this mast does not know is logged as `platform event type not known to this version`, at INFO and once for each type and start. It was `platform event skipped` at WARN, as for an event that cannot be read, which stays so: an alert on that line now means a lost event.
- An app cannot report an event whose ID starts with `murmur:`, nor a browser one whose name starts with `murmur.`, as with those of ward, till and lark.
- A replica takes its `node_id` in the database and does not start while another holds it: "node_id 1 is in use by the replica on host ...". The IDs of events and experiments are only unique when no two replicas have the same. A replica that stops gives it back; that of one that crashed is free after 30 seconds, for which mast waits as it starts. A replica that cannot reach the database for that long makes no IDs until it can, and stops if another took its `node_id`. **Give each replica its own before you upgrade**, and stop the old one first where a rolling update would start a second with the same `node_id`.
- The consumers of platform streams stop within `lifecycle.shutdown_timeout`, shared with the rest of mast, instead of 10 seconds each. dove logs their failures and retries, with the attributes `source` and `id`; the lines "platform consumer stopped; retrying" and "platform event ingest failed" are gone.
- An argument that mast does not know is an error with exit code 2, such as `conf: flag: unexpected argument "chekc"`. It used to be dropped with every flag after it, so `mast chekc -config prod.toml` served with `deploy/mast.toml`, and `mast key operator` made an app key. Remove such arguments from scripts.
- mast loads its configuration as the other services do. `MAST_CONFIG` names the file when `-config` does not, `mast -h` lists the `MAST_` variables, and errors name a setting by its key and the variable that sets it. **`${VAR}` in the file is replaced with the variable `VAR`**, and an undefined one is an error: write `$${` for a literal `${`. The file is read again within 1 second of a change instead of 2.
- **What is hidden in the properties of events is decided by [veil](https://github.com/luminyra/veil).** Keys such as `sk-…`, `ghp_…` and `AKIA…`, passwords in database URLs, `Basic` credentials, private keys and `access_token=…` in a URL used to be stored as they came. Email addresses, phone numbers, bank card numbers, resident identity numbers and IP addresses are now masked as well, in names of properties too. Numbers in `max_tokens`, `token_count` and other counts of tokens are no longer hidden, nor are `token_type` and names such as `classname`, in which `ssn` is not a word. Every other name with `token` or `ssn` in it, such as `access_token_raw`, is hidden as before. Names with the word `pin`, `iban`, `jwt` or `passport`, such as `cardPin` and `passport_no`, are hidden too, but not those of pins on a map or of pinned things, such as `pin_color` and `is_pinned`; `session_id` is kept, so it must not be one that signs a user in. A credential in text becomes `[REDACTED:api_key]` or another kind instead of `[REDACTED]`. The `flag` and `variant` of an exposure, numbers, UUIDs and the fields beside the properties are never changed, so experiments and metric series are not affected; analyses that group by a masked property are. Events already stored stay as they are. See [What is hidden in events](README.md#what-is-hidden-in-events).
- Reactions of lark, `message.reaction_added` and `message.reaction_removed`, are not taken.
- The web console is rebuilt to match ward's, quay's and weir's. It signs in at ward instead of taking a pasted key, and covers what the API offers: editing flags as a form or JSON, reviewing and discarding the draft, comparing and rolling back releases, trying flags out, creating, running and concluding experiments with guardrails and interval charts, event trends and schemas, rejected events, instances, the audit log and the service's settings. English and Chinese, light and dark, desktop and phone.
- **A kill switch is only taken back by restoring the flag.** Rolling back to a release from before a flag was killed used to turn it on again at once, as did publishing a document with the flag not `killed`. Both now leave it killed, and so does saving a draft; the rest of the document is as asked. This holds for a flag that was removed while it was killed and comes back, too. If you turned flags on again by rolling back or publishing, call `POST …/flags/{flag_key}:kill` with `"killed": false`, or use Restore in the console. The document that `PUT …/draft`, `POST …/releases` and `POST …/releases:rollback` answer with may therefore have `"killed": true` where the one sent or rolled back to does not, and another `sha256`. A restored flag serves by its rules in the latest release, as before. No request or table changed.
- Metric series count only the hours that events reached since the last rollup, on one replica at a time, instead of the last two hours again every minute on each. With 1.2 million events in two hours a rollup takes 0.2 s instead of 9 to 12 s. Days are brought up to date every `rollup.day_every`, 15 minutes by default, so a chart by day may lag that much. `rollup.lookback` is gone; remove it from your configuration, and `GET /v1/apps/{app_id}/settings` answers `rollup.dayEvery` in its place.
- Ingesting a batch takes a few round trips to PostgreSQL instead of three per event: 500 events take about 26 ms instead of 0.9 to 1.3 s, and 65 ms instead of over a second with `events.enabled`. Replicas book a hundredth of `limits.ingest_per_window` at a time, 100 events at most, so with several of them an app may be limited that much early.
- **Breaking for API clients:** saving a draft and publishing name what they were made from, and are refused with `MAST_CONFLICT` (409) when that changed meanwhile. `PUT …/draft` takes `expected_base_version`, the latest release or 0 before the first, and `expected_revision`, the saved draft's `revision` or 0 for none; `POST …/releases` takes `expected_base_version` and `expected_draft_revision`. 0 used to skip the check. Publishing a `document_json` with no `expected_draft_revision` leaves a saved draft alone instead of deleting it. `DELETE …/draft` takes an optional `expected_revision`.
- The archive takes every day that is older than `archive.hot_max_age` in one run, `archive.batch_size` events (now 10,000) at a time: 100,000 events took half a second. It used to take 1,000 events every ten minutes, so a busy deployment never caught up. Objects are named after the events in them, so a run that failed halfway writes the same object again rather than a second copy.
- An experiment's results are computed and saved once, as it is concluded. Until then they are worked out on each read and not saved.
- Events of ward, till and lark are read by the types their event packages define, instead of by looking for likely field names. Their properties are now a few named ones, in snake case, without email addresses, phone numbers, names or message text; `platform_source` and `raw_type` are gone. Queries and schemas over the old, nested properties need changing. A type that mast does not know, or a body that does not match its type, is skipped and logged. `subject_prefix` of a `[[platform]]` defaults to the service's own.
- `mast check` and startup refuse settings that would leave something quietly off, and list all of them at once: no apps, malformed or repeated app IDs, keys without their `mk_` or `mo_` prefix or used twice, a webhook without a usable URL or secret or with event patterns that match nothing, gateway secrets without `auth.issuer`, a `[[platform]]` that mast has no events of or without a stream, an archive with nowhere to write to or with two places, durations that are not positive, a `node_id` out of range and malformed addresses. A configuration with any of these no longer starts.
- `mast/sdk`: `Dial` uses TLS unless `ClientConfig.Insecure` is set; without either it used to fail. An interceptor in the dial options no longer takes the place of what sends the key.
- `mast/sdk`: `Reporter.Observe` reports a user's variant of a flag once every `ExposureInterval`, an hour by default, instead of on every evaluation. An experiment counts users from the first exposure after it starts, so one just reported joins it up to that much later. An evaluation takes about 0.17 µs of reporting instead of 1 µs.
- `mast/sdk`: a full buffer drops the event that finds no room rather than the oldest, and is also bounded to 32 MiB. `Reporter.Dropped` counts what was lost, and `Run` logs it.
- Each replica keeps the latest release of an environment compiled, and asks the database only for its version. With 200 flags a snapshot takes 0.14 ms instead of 3 to 4 ms, an evaluation 0.08 ms instead of 2 ms, and each look of a waiting `PollRelease` 0.08 ms instead of 1.5 ms.
- The SDK reports its instance with every poll, not only when it takes a release. Instances with an older SDK are no longer listed two minutes after they took one.

### Fixed

- An environment without a release or a draft reads as empty on PostgreSQL instead of failing with 404, so the first release can be published.
- The webhook queue, event outbox and rate limit tables are created at startup. Without them each process limited ingestion on its own rather than sharing `limits.ingest_per_window`, and publishing for an app with a webhook failed.
- `http.cors_origins` covers the management API as well as the edge endpoints, so a console on its own origin can call it, and trusts those origins to make changes. Wildcard origins can only read.
- A day's metric bucket counts the whole day, from midnight UTC. The rollup overwrote it every minute with the last two hours alone, and cut the oldest hour short the same way.
- The metric series are worked out in steps with the progress kept, the current hour and day first. A run that has more to count than time for, such as the first one on an existing database, goes on in the next; the first runs after the upgrade may take a while to reach the latest past days, whose earlier counts show until then. Only days that the series have reached are archived, and nothing is while the series are more than two days behind, which is logged as a warning, "nothing archived until the rollups catch up".
- What the archive left of an hour or a day does not lower its count. The archive of the first mast cut through hours, which the first rollup after the upgrade would have counted again from the rest.
- An event that arrives late counts in the hour and the day it occurred in. Those older than two hours never reached the metric series.
- An event sent twice is published once. A batch with anything new in it used to publish all of it again, under new message IDs.
- An event that PostgreSQL cannot store is rejected on its own instead of failing its batch: a value that is not finite, an `event_id` over 256 characters, an exposure's flag that is not a string or is over 512 bytes, or a NUL character in an identifier. NUL characters in properties are dropped. An alias with a NUL character and an `instance_id` over 1024 bytes are refused with `MAST_INVALID_ARGUMENT` instead of an internal error.
- The console kept its draft text at an empty document, so publishing from it could remove every flag; it also showed average metrics as percentages.
- Publishing a draft started before a kill switch was thrown is a conflict; it used to turn the flag back on. A rollback at the same time as a kill switch leaves the flag killed, whichever comes first. Releases of an environment are made one at a time, so of two published at once the second is a conflict instead of an internal error, and a kill switch is always applied to the latest. The console says so and offers to reload.
- Events that a running or paused experiment is measured by stay in PostgreSQL until it is concluded. They used to be archived with the rest, which took them out of its results.
- Changes to an experiment are made one at a time. Pausing one while it was being concluded could undo the conclusion, and two conclusions at once could both hold, with an event of each.
- Platform events carry the right figures: a refund counts the refund and not the whole payment, a failed invoice what was due, till's events the time they happened, and lark's and machines' events the sender, actor or machine rather than `system:lark` and `system:ward`.
- The edge endpoints answer 429 over the ingest limit and 5xx when mast itself fails, which is logged, instead of 400 for everything, which tells a client to drop its events. Their errors are sent as `application/json`.
- `mast/sdk`: events that could not be sent are kept and sent again; a failed batch used to be lost. Each gets its ID when it is tracked, so sending it again does not count it twice. Batches stay within what mast accepts, and an event that mast refuses for good, or that cannot be sent at all, is dropped alone, counted and logged, without holding up the rest or costing those sent with it.
- `mast/sdk`: text that is not UTF-8 in an event, an exposure or an alias arrives with U+FFFD in its place. gRPC refuses to send it, so one such event kept every event behind it from leaving.
- `mast/sdk`: an event whose properties are not JSON, such as one with a NaN, is dropped, counted and logged. It used to be sent without its properties.
- `mast/sdk`: the key replaces an authorization that the context of a call carries, such as a user's token. Both used to be sent, which mast refuses.
