# Running Rezible

Rezible runs as three container images. This document is the contract any deployment of them needs; it does
not assume a platform.

| Image | Default command | Port |
| --- | --- | --- |
| `ghcr.io/rezible/backend` | `rezible serve` | `HTTP__PORT` (or `PORT`), 7002 by default |
| `ghcr.io/rezible/documents-server` | `bun run index.js` | `PORT`, 7003 in the image |
| `ghcr.io/rezible/frontend` | Caddy | 80 |

Every image runs as a non-root user: the backend and frontend as UID and GID 10001, the documents-server as
the base image's `bun` user. None writes to the filesystem at runtime except Caddy, which keeps its state under
`/data` and `/config` in the frontend image; neither needs a persistent volume.

Configuration is read from environment variables. For the backend, each variable is a configuration path in
upper case with `__` between sections: `http.auth.session_secret` is `HTTP__AUTH__SESSION_SECRET`.

## Routing

- **Frontend.** Browsers load the app from the frontend's public origin. Caddy serves the single-page app,
  falling back to `index.html`, and proxies `/api/*` to `PROXY_API_UPSTREAM_HOST` with the `/api` prefix
  removed. Leave the backend's `HTTP__BASE_PATH` empty behind it.
- **Backend through the frontend.** Browsers reach the backend's sign-in, callback and API routes through the
  frontend's origin, under `/api`. Whatever sits in front must preserve `Cookie` and `Set-Cookie` and must not
  cache authenticated responses.
- **Backend at its own domain.** Integration webhooks (Alertmanager, GitHub, Slack, webhook deployments) are
  issued as `https://<APP__API_DOMAIN>/webhooks/...`, so providers must reach the backend at that domain.
- **Documents-server.** Browsers connect to the documents-server directly at its own public URL, not through
  the frontend. The backend advertises that URL as `DOCUMENTS__SERVER_URL`, and whatever routes to it must allow
  the websocket upgrade.

## Configuration

### Backend

Required:

| Variable | Meaning |
| --- | --- |
| `APP__FRONTEND_DOMAIN` | The frontend's public host, such as `app.example.com`. Links and the default sign-in callback (`https://<domain>/api/auth/callback`) use it. |
| `APP__API_DOMAIN` | The backend's public host, used for webhook URLs and as the OIDC resource. |
| `HTTP__AUTH__SESSION_SECRET` | Secret for signing session cookies. |
| `HTTP__AUTH__OIDC__ISSUER`, `HTTP__AUTH__OIDC__CLIENT_ID`, `HTTP__AUTH__OIDC__CLIENT_SECRET` | The OIDC provider and client used for sign-in. `HTTP__AUTH__OIDC__REDIRECT_URL` overrides the callback. |
| `DOCUMENTS__SERVER_URL` | The documents-server's browser-accessible URL. When the frontend is served over HTTPS it must be secure: `wss://`, or `https://`, which browsers accept for websockets. |
| `DOCUMENTS__SESSION_KEY_HEX` | 64 hex characters (32 bytes). Must equal the documents-server's value. |
| `POSTGRES__HOST`, `POSTGRES__PORT`, `POSTGRES__DATABASE` | The database. Defaults are `postgres`, 5432 and `rezible`. |
| `POSTGRES__SSLMODE` | `require` by default. |
| `POSTGRES__ROLE_APP__NAME`, `POSTGRES__ROLE_APP__PASSWORD` | The role `rezible serve` connects as. |
| `POSTGRES__ROLE_ADMIN__NAME`, `POSTGRES__ROLE_ADMIN__PASSWORD` | The role `rezible migrations apply` connects as. |
| `POSTGRES__FIELD_ENCRYPTION_KEY_HEX` | 64 hex characters (32 random bytes), such as the output of `openssl rand -hex 32`. Sensitive database fields, including every integration's configuration, are encrypted under it. See [Field encryption key](#field-encryption-key). |

`INTEGRATIONS__ALLOW_PRIVATE_PROVIDER_URLS`, when `true`, lets provider URLs that admins enter reach loopback
and private network addresses. It is for local development; never set it in a hosted deployment.

`APP__ENABLE_UNFINISHED_FEATURES`, when `true`, serves the API operations of unfinished features, which
otherwise answer 404. It is for local development; never set it in a hosted deployment.

Optional sections, each validated only when one of its variables is set: `AI__PROVIDERS__*` and
`AI__MODELS__*` for investigations, and `TELEMETRY__*` (below). The GitHub and
Slack sections require these once set:

| Section | Required |
| --- | --- |
| `INTEGRATIONS__GITHUB__*` | `INTEGRATIONS__GITHUB__WEBHOOK_SECRET`. |
| `INTEGRATIONS__SLACK__<APP>__*`, for each Slack app configured, `AGENT` or `INCIDENTS` | `..._OAUTH_CLIENT_ID` and `..._OAUTH_CLIENT_SECRET` when `..._ENABLED` is `true`. `..._WEBHOOK_SIGNING_SECRET` unless `..._SOCKETMODE_ENABLED` is `true`; with it, `..._APP_TOKEN` and `..._BOT_TOKEN` instead. |

Models are named as `provider/model`. With one provider enabled and no model set, each use runs on that
provider's default model, `anthropic/claude-haiku-5-5` or `googleai/gemini-flash-latest`, except investigations
on Anthropic, which run on `anthropic/claude-sonnet-5-5`, the model the investigation budget was measured on.
`AI__MODELS__DEFAULT` sets the model of every use, and is required when more than one provider is enabled.
`AI__MODELS__INVESTIGATION`, `AI__MODELS__CHAT`, `AI__MODELS__SITUATION_JUDGE` and
`AI__MODELS__THREAD_CLASSIFIER` override it for investigations, the Slack agent, the situation judge and the
thread classifier.

`rezible print-config` prints the loaded configuration.

### Documents-server

| Variable | Meaning |
| --- | --- |
| `DOCUMENTS__SESSION_KEY_HEX` | Required. The same 64 hex characters as the backend. |
| `DOCUMENTS__ALLOWED_ORIGINS` | Comma-separated origins allowed to open websockets. It must include the frontend's origin, such as `https://app.example.com`. An empty list rejects every browser connection. |
| `DB_URL` | A PostgreSQL connection URL. Without it, the URL is built from `POSTGRES__USER` (default `documents`), `POSTGRES__PASSWORD` (required), `POSTGRES__HOST`, `POSTGRES__PORT`, `POSTGRES__DATABASE` (default `rezible`) and `POSTGRES__SSLMODE` (default `require`). |
| `PORT`, `HOST` | Listen address; the image sets 7003 and `0.0.0.0`. |

### Frontend

| Variable | Meaning |
| --- | --- |
| `PROXY_API_UPSTREAM_HOST` | Required. The backend's address as Caddy reaches it, such as `backend:7002`. |

### Field encryption key

`POSTGRES__FIELD_ENCRYPTION_KEY_HEX` cannot be rotated: every encrypted field must be read with the key it
was written under, and there is no re-encryption. Losing the key loses every integration's configuration: a
database restored without it cannot read them. Back it up alongside the database.

## Database

PostgreSQL holds all persistent state. Before the first migration, the database needs:

- the `rezible` and `river` schemas, owned by the admin role;
- the app role, with `USAGE` on both schemas, default privileges for `SELECT`, `INSERT`, `UPDATE` and `DELETE`
  on their tables and `USAGE`, `SELECT` on their sequences, and `search_path` set to `rezible, river`;
- a role for the documents-server with `SELECT` and `UPDATE` on `documents`, `SELECT` on `retrospectives`, and
  `rezible` on its `search_path`. The app role is enough.

`devenv/scripts/database.ts` (`ensure`) is the reference for these statements.

## Migrations

`rezible migrations apply`, with no argument, applies the schema and job queue migrations as the admin role.
Run it to completion, once, before a new version serves traffic. It exits non-zero on failure.

The previous version keeps running until the new one replaces it, so a migration must not break it: add
columns and tables in one release, and remove what the old version uses only in a later one.

## Response headers

The backend sets `Strict-Transport-Security` (one year), `X-Content-Type-Options: nosniff`,
`Referrer-Policy: no-referrer` and `X-Frame-Options: DENY` on every response, including API responses proxied
through the frontend.

No `Content-Security-Policy` is set anywhere, and where it goes is undecided. The backend serves only the
API, sign-in and webhook routes, not the app's HTML. In the images above, the frontend image's Caddy serves the
HTML and scripts, and its Caddyfile sets no CSP. The hosting configuration is not in this repository, so it is
not confirmed that the hosted deployment serves the frontend through that image rather than through, for
example, a CDN or another proxy in front of it. Deciding needs: what serves the frontend's HTML in the hosted
deployment (the CSP goes there), and the origins the app loads from and connects to (the API through the
frontend's origin, and the documents-server's `DOCUMENTS__SERVER_URL` websocket origin).

## Replicas and state

- The backend and frontend keep no local state, so any number of each can run. During a deploy the old and new
  backend versions run at the same time.
- Worker limits apply to each backend process. Each one runs up to `AI__AGENTS__MAX_WORKERS` agent turns at
  once (4 by default), so two processes, including the old and new version during a deploy, can run twice as
  many turns and spend twice as much on the model.
- The live agent session stream endpoint is disabled: it only receives events from the backend process it is
  connected to, so with more than one backend a stream could miss events produced by another process.
- Scheduled jobs run on whichever backend currently leads the job queue. Each new leader restarts the
  schedule, so jobs that run less often than deploys happen also run when the leader starts.
- The documents-server holds live documents and their pending writes in memory, with no synchronization
  between instances. Run exactly one replica, and fully stop the old instance before starting its replacement.
  Collaborative editing is briefly unavailable during a deploy. No persistent volumes are needed.

## Documents-server shutdown

On `SIGTERM` or `SIGINT` the documents-server:

1. reports not ready on `/ready` and rejects new websocket connections with 503, while HTTP stays up;
2. closes every connection and stores each document's pending writes;
3. closes the database and stops.

The whole sequence is limited to 30 seconds. If a write cannot be stored, or the time runs out, it logs the
failure and exits non-zero. Give the deployment a termination grace period longer than 30 seconds.

## Backend shutdown

On `SIGTERM` or `SIGINT` the backend:

1. stops accepting requests and gives open requests 10 seconds to finish;
2. stops the job queue, giving running jobs 20 seconds to finish;
3. stops the message queue, in up to 5 seconds;
4. closes the database and flushes telemetry, in up to 30 and 5 seconds.

A Slack app in socket mode adds up to 5 seconds. A request still running after its 10 seconds has its
connection closed. A job still running after its 20 seconds is cancelled; the job queue retries it, after up to
an hour if the process stopped before the attempt was recorded. Give the backend a termination grace period of
at least 75 seconds.

## Health checks

| Service | `/health` | `/ready` |
| --- | --- | --- |
| Backend | 200, or 500 when any started service reports itself unhealthy | 200 once the listener is up and the database answers a ping within 2 seconds, otherwise 503 |
| Documents-server | 204 while the process serves HTTP | 200 when the database answers `SELECT 1` within 2 seconds, otherwise 503; always 503 once shutdown has begun |

## Telemetry

- The backend logs to stdout as JSON. Traces and metrics go to an OTLP gRPC collector when
  `TELEMETRY__TRACING__ENABLED` and `TELEMETRY__METRICS__ENABLED` are set. `TELEMETRY__OTLP_ENDPOINT` names the
  collector, such as `http://collector:4317`; without it, the standard `OTEL_EXPORTER_OTLP_*` variables apply.
  `TELEMETRY__SERVICE_NAME` names the service.
- `TELEMETRY__LOGGING__CONSOLE__LEVEL` accepts `trace`, `debug`, `info` (default), `warn` and `error`.
  Use `debug` to follow event handling and `trace` to inspect Watermill acknowledgements and empty channels.
  The router logs each subscriber stopping at `info`. A persistent subscriber that discards an in-flight
  message during shutdown produces a warning.
- `rezible ai evals run` prints progress, warnings, errors and a final summary. Add `--verbose` to include
  application logs at the configured console level. Each run writes detailed results under `.evals/` by
  default. Those files can contain model outputs and tool arguments.
- The documents-server logs plain text lines to stdout and exports no telemetry.

## Admin panel

`rezible admin panel`, run from the backend image as its own process, serves read-only pages for operators:
every organization, and for each its integrations, alerts, open situations, investigation usage this month and
failed jobs. It loads the same configuration as `rezible serve`, required variables included, and connects to
the database as `POSTGRES__ROLE_APP__*`.

| Variable | Meaning |
| --- | --- |
| `REZIBLE_ADMIN_PANEL_USERNAME`, `REZIBLE_ADMIN_PANEL_PASSWORD` | Required. Every page asks for them with HTTP Basic authentication. The panel refuses to start without both; `rezible serve` does not need them. The backend reads any value containing a space as a list, so neither may contain one. |
| `REZIBLE_ADMIN_PANEL_ADDRESS` | The listen address, `127.0.0.1:7004` by default. |

The panel shows every organization's data. Keep its listener private to the deployment, reachable only from an
internal network or through a tunnel; never route a public domain to it. Basic authentication sends the
credentials with every request, so anything between the operator and the panel must be trusted or encrypted.

## Deleting an organization

Deletion covers Rezible's data only; the accounts service owns organizations, membership and billing.

1. Close the organization in the accounts service first. Otherwise the next sign-in by one of its members
   creates a new, empty organization. The command cannot check this.
2. From the deploy environment, with the backend's image and configuration, run
   `rezible admin tenants delete <tenant-id> --confirm <accounts-organization-id>`. Without `--confirm`, or with a
   value that is not the organization's accounts id, it prints the tenant id, the organization's name, its
   accounts id and its number of users, deletes nothing and exits non-zero. With the matching value, one
   transaction asks the tenant's running jobs to cancel, deletes its other jobs and its outbox messages, and
   deletes the tenant with all its data, including integration credentials and document content. It prints what
   it deleted.
3. If the customer asks, remove the provider-side installations: the Slack apps, the GitHub App and webhook
   URLs in their pipelines stay on their side. Deliveries to a deleted installation are not processed.

A job that was running ends as cancelled once its worker stops, unless the worker finishes first, and its record
is removed within 24 hours. A job for the organization that another process committed after the command ran is
cancelled without acting for it, and its record is removed within 24 hours. A durable message for the
organization can no longer be published once the command has run; an agent turn still running can stream its
remaining output to open sessions. An editor open at the time keeps its copy until it disconnects, and its saves
write nothing.

Database backups and telemetry keep the organization's data for the deployment's own retention periods.
