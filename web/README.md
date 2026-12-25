# mast console

The web console of mast: a single-page application that edits an environment's feature flags as a draft, shows what publishing would change, publishes, rolls back and throws kill switches, tries flags out on a made-up caller, runs experiments and reads their results, and watches events, their schemas and the backends that sync. It signs in at [ward](https://github.com/luminyra/ward) and has no accounts or sign-in form of its own. It is a static site, built and deployed apart from mast.

## Build

Node.js 24 and pnpm 12:

```sh
pnpm install --frozen-lockfile
pnpm build          # dist/
pnpm lint && pnpm types:check && pnpm test
```

`make web` and `make web-check` in mast's root do the same. For live reloading against a running mast, `MAST_SERVER=http://127.0.0.1:8080 pnpm dev` serves the console and proxies `/v1/` to it; a `public/config.json` naming a server (ignored by git) calls that server instead, which needs `http://localhost:5173` in its `http.cors_origins`.

## Code

The console is assembled from the same parts as [ward's](https://github.com/luminyra/ward/tree/main/web), [quay's](https://github.com/luminyra/quay/tree/main/web) and [weir's](https://github.com/luminyra/weir/tree/main/web), whose look it shares: the shell, tables, forms, dialogs and overview parts are [@luminyra/console](https://github.com/luminyra/theme/tree/main/console), and are changed there. Quay's README describes those parts, the look and the palette. What is mast's own:

- the app and environment are in the address (`/#/<app>/<env>/flags`), so a link opens on the same place, and the switcher in the sidebar changes them;
- `src/lib/doc.ts` reads and compares [vane](https://github.com/luminyra/vane) documents, and carries a draft over a release that came out after it was started: what the release changed stays, unless the draft changed the same setting, which the draft page points out;
- `src/lib/flag-form.ts` turns a flag into form values and back, and keeps every key the form has no field for. The same flag can be edited as JSON;
- the pages Apps and Settings add apps of ward, turn them off, and make and revoke their keys and webhooks, for who has the role `mast.settings`; everybody else sees them without the buttons. mast makes keys and signing secrets, and each is shown once;
- saving reads the draft again and changes only the flag at hand. Publishing sends the document that was reviewed. A flag that is killed stays killed in the draft and in a rollback, as mast has it, and only its Restore button takes that back. mast refuses either when the draft or the live release changed meanwhile, and the console then offers to reload.

`pnpm look` serves the console over made-up data (`look/mock.ts`), so no mast and no ward have to run: it signs in by itself, and changes are accepted and forgotten. `pnpm test:browser` builds that and opens every page and its states, in both languages and schemes and at three widths, under the policy of `deploy/nginx.conf.template`, checks them with [axe](https://github.com/dequelabs/axe-core) and by the keyboard, signs in and out, and sets up an app; run `pnpm exec playwright install chromium` once before. CI runs it.

`src/features` holds a folder per page, `src/components` the parts pages share, and `src/lib` the API client, ward sign-in and the logic that `pnpm test` covers. Text is in `src/locales/en.json` and `zh.json`, and a test keeps their keys equal.

## In bridge

[bridge](https://github.com/luminyra/bridge), the console of all services, shows these pages too. It installs this directory from git as `mast-console` and imports `mast-console/embed` (`src/embed.tsx`): the whole console without its frame, and a card for its first page (`src/features/embed`). bridge signs the operator in and picks the app, which has to be an ID of ward's; the environment is picked here, over the list of pages. [Embedding a console](https://github.com/luminyra/theme/blob/main/console/README.md#embedding-a-console) says how the two fit together. `src/app.tsx` and `src/main.tsx` are of the console that stands alone.

## Sign in

The console asks mast (`GET /v1/login`) for its ward and app, and signs in there as an OpenID Connect public client: the authorization code flow with PKCE (`S256`), `state` and `nonce`. The tokens stay in the tab's sessionStorage. Opened without a session, the console goes straight to ward and comes back to the page asked for; a page of its own shows only when signing in failed, after signing out, and when mast has no ward configured.

Register an app for the console in ward, and give it:

- the console's address, such as `https://mast.example.com/`, as a redirect URI and a post-logout redirect URI;
- the console's origin among its allowed origins, since the browser calls the token endpoint;
- users with one of the roles `mast.viewer`, `mast.editor` or `mast.publisher`. Viewers read; editors change drafts, schemas and create experiments; publishers also publish, roll back, kill flags and run experiments. `mast.settings` lets its holder set up apps, their keys and webhooks, whatever other role they have. The console hides what a role cannot do.

Whoever holds one of these roles in it manages the flags of every app mast serves, and the same names in any other app count for nothing at mast. The app may be mast's alone or shared with the consoles of other services; mast also takes the plain names `viewer`, `editor` and `publisher`, which [a shared app must not use](../README.md#the-consoles-app). Then name the app to mast:

```toml
[http]
cors_origins = ["https://mast.example.com"]

[auth]
issuer = "https://auth.example.com"
console_app = "<the app's ID in ward>"
```

List the origin itself: a wildcard such as `https://*.example.com` lets a page read but not change anything.

## Configure

`config.json`, beside `index.html`, names the mast the console calls:

```json
{ "server": "https://mast-api.example.com" }
```

Without the file, or without `server`, the console calls its own origin: put the console and mast's `/v1/` behind one reverse proxy and no CORS is involved.

`look_domain`, optional, is the domain above ward and the consoles of a deployment, such as `example.com`, and the same in all of them and in ward's configuration. What is picked in one console, the language, the theme color and the light or dark scheme, and the language or the scheme picked on ward's login page, are then [those of all](https://github.com/luminyra/theme/tree/main/console#one-look-in-all-of-a-deployments-consoles). Without it each console keeps its own.

## Deploy

Upload `dist/` and a `config.json` to any static host or CDN, or run the nginx image:

```sh
docker build -t mast-console .
docker run -p 8081:80 -e MAST_SERVER=https://mast-api.example.com -e MAST_WARD=https://auth.example.com mast-console
```

The image writes `config.json` from `MAST_SERVER` and the optional `LOOK_DOMAIN` at start and serves the console with the headers in `deploy/nginx.conf.template`; `MAST_WARD` is ward's origin, which the console fetches discovery, tokens and the names and icons of apps from. On another host, set the same headers yourself. The console needs neither `'unsafe-inline'` nor `'unsafe-eval'`.

Serve it over HTTPS: the token travels in every request's `Authorization` header.
