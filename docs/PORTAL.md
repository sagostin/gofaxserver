# Fax Portal (gofaxportal)

A standalone multi-tenant **send & receive fax portal** for gofaxserver. It is a
separate Go module, separate binary, and separate database — its compose stack
runs its own dedicated PostgreSQL container on **port 5433**, fully isolated
from gofaxserver's database on 5432 — and never imports gofaxserver packages — it talks to gofaxserver exclusively over its
HTTP API (outbound + admin) and receives inbound faxes from gofaxserver over a
single delivery endpoint (`POST /portal/api/inbound/<svc_username>`, see
[Receiving faxes](#receiving-faxes-inbound)).

> **Task-oriented guides:** [PORTAL_USAGE.md](PORTAL_USAGE.md) walks through
> creating portal orgs, users, and numbers and using the portal day to day.
> [DIRECT_TENANTS.md](DIRECT_TENANTS.md) covers non-portal API users,
> gateways, and endpoints.

```
Browser ──(session cookie)──► Portal :8081 ──┬─(admin:<API_KEY>)──► gofaxserver /admin/*
   ▲                                         └─(svc_<org>:<pw>)──► gofaxserver /fax/send, /fax/status
 login page
gofaxserver ──(POST /portal/api/inbound/<svc>, X-API-Key)──► Portal :8081
```

Neither the admin API key nor service-account passwords ever reach the browser.

> **Two integration models coexist on one server.** The portal is *one* way
> tenants use gofaxserver, not *the* way. Portal orgs are ordinary tenants
> whose `svc_*` service-account user is owned by the portal — don't hand-edit
> or rotate those users via `/admin/*`. Alongside them, **direct-integration
> tenants** keep working unchanged: an admin provisions their tenant, numbers,
> and users via `/admin/*` (see [SETUP.md](SETUP.md)) and their on-site
> systems call `/fax/*` with their own tenant-user username/password. Both
> share the same tenant database, queue, and gateways.

## Architecture and data ownership

The portal is a control plane and end-user application in front of gofaxserver,
not another routing engine and not an extension of gofaxserver's login system.
It is a separate Go module and binary with its own PostgreSQL schema. The two
services communicate over HTTP; the portal never imports gofaxserver packages
or writes gofaxserver tables directly.

```
                                      Portal PostgreSQL :5433
                                      ┌───────────────────────┐
                                      │ orgs, portal_users    │
                                      │ numbers, user_numbers │
                                      │ fax_jobs, inbound     │
                                      │ sessions, MFA, audit  │
                                      └──────────▲────────────┘
                                                 │ GORM
Browser ── HTTPS/session cookie ──► Caddy ──► gofaxportal :8081
                                      │  Vue SPA + Iris API  │
                                      └───────┬───────▲──────┘
                         admin:<web.api_key>  │       │ X-API-Key + svc path
                         svc_* Basic Auth     │       │ inbound PDF / status
                                              ▼       │
                                      gofaxserver :8080
                                      │ router, queue, API │
                                      └───────┬───────▲──────┘
                                              │ GORM  │ ESL :8021/:8022
                                      Core PostgreSQL │ FreeSWITCH
                                      tenants, users, │ mod_sofia/spandsp
                                      numbers, routes,│
                                      fax_job_results │
                                      └───────────────┘
```

There are four distinct API trust paths:

| Path | Credentials | Purpose |
|---|---|---|
| Browser → `/portal/api/*` | Portal session cookie; `X-CSRF-Token` on mutations | Human admin and org-user actions |
| Portal → gofaxserver `/admin/*` | Basic `admin:<web.api_key>` | Tenant, number, endpoint, gateway, policy, and result administration |
| Portal → gofaxserver `/fax/*`, `/tenant/user/authenticate` | The org's `svc_*` username/password | Sending and per-org status polling |
| gofaxserver → `/portal/api/inbound/{svc_username}`, `/notify/{svc_username}` | Optional shared `X-API-Key`; service-account path selects the org | Inbound fax and final-status callbacks; no browser session or CSRF |

The browser never receives the gofaxserver admin key, org service-account
password, or callback pre-shared key.

### Which database owns what

| Portal PostgreSQL | gofaxserver PostgreSQL | Link between them |
|---|---|---|
| `orgs` | `tenants` | `orgs.gofax_tenant_id = tenants.id` |
| `portal_users` | No corresponding rows for portal logins | Portal-local identity; `role` + nullable `org_id` |
| `numbers` | `tenant_numbers` | `numbers.gofax_number_id = tenant_numbers.id` |
| `user_numbers` | No corresponding rows | Portal-only per-user number allowlist and inbox visibility |
| `fax_jobs` | `fax_job_results` and in-memory tracker | Shared upstream `job_uuid` |
| `inbound_faxes` | Reception/delivery rows in `fax_job_results` | Shared `job_uuid`; encrypted PDF exists only in portal DB |
| `sessions`, `pending_auths`, TOTP secrets | No corresponding rows | Portal-only web authentication |
| `audit_logs`, branding, prepared documents | No corresponding rows | Portal-only operational state |
| No local mirror for direct tenants | `tenant_users` for service/direct API accounts | Org service username is stored on `orgs`; direct tenants remain backend-only |

The portal's `numbers` table is a deliberate mirror, not a second routing
source of truth. gofaxserver resolves calls from its own tenant, number, and
endpoint rows. Portal handlers enforce the narrower per-user rules before they
call gofaxserver, and gofaxserver independently enforces tenant ownership of
the caller number.

## Quick start (from zero)

0. **Deploy the updated gofaxserver** — for full functionality it must be
   running a current build: the read-only list endpoints (`GET
   /admin/tenants|numbers|users|endpoints`) or Admin → Reconcile fails; the
   `portal` endpoint type or inbox delivery fails; the `portal` notify type
   or outbound status pushes are silently skipped (the poller still covers
   status, just delayed). Older builds degrade to outbound-only with manual
   gateway work.
1. **Portal database** — nothing to do for the Docker path: `make portal-up`
   brings up a dedicated PostgreSQL container on :5433 and auto-creates the
   user/database from `portal/.env`; the schema auto-migrates on first start.
   (Host-binary installs against an existing instance: SQL under
   [Build & run](#build--run).)
2. **Secrets & env** — `make portal-env` from the repo root (or `cd portal &&
   cp sample.env .env`), fill the five required values (see
   [Configuration](#configuration) /
   [How config reaches the container](#how-config-reaches-the-container)):
   `PORTAL_SESSION_SECRET`, `PORTAL_ENCRYPTION_KEY` (back it up with the DB!),
   `PORTAL_ADMIN_API_KEY` (= gofaxserver `web.api_key`), `PORTAL_DB_PASSWORD`,
   `PORTAL_BOOTSTRAP_PASSWORD`.
3. **Start it** — `make portal-up` from the repo root (host networking,
   :8081), or `docker compose up -d --build` from `portal/`. To build the
   portal image without starting anything: `make portal-docker-build` from
   the repo root (npm + Go run inside Docker — no host toolchain needed).
   To build the binary locally instead (needs npm + Go on the host):
   `make portal-build` from the repo root (builds the frontend dist, then
   the binary to `bin/gofaxportal`), or by hand
   `cd portal/frontend && npm install && npm run build` then
   `cd portal && go build -o gofaxportal ./cmd/portal`.
4. **Reverse proxy** — in the combined deployment, Caddy runs with the main
   stack (`make up`); the `Caddyfile` at the repo root (seeded by
   `make setup`) defaults to plain HTTP on :80. Set your DNS name in it for
   automatic HTTPS (see [Reverse proxy & TLS](#reverse-proxy--tls-caddy)).
   Separated/standalone installs get **no** bundled proxy — front :8081 with
   your own. While on plain HTTP,
   set `PORTAL_COOKIE_SECURE=false` in `portal/.env` or logins won't stick.
5. **First login** — sign in with the bootstrap admin, then immediately rotate
   its password through the authenticated admin API as shown in
   [Bootstrap and global-admin password rotation](#bootstrap-and-global-admin-password-rotation).
   The current SPA has no global-admin password screen, and the bootstrap
   password otherwise remains in plaintext env/config until removed.
6. **Provision a customer** — Admin → Orgs: create org (auto-provisions a new
   gofaxserver tenant + service account) → Manage → Numbers: add number →
   Users: create fax user → Numbers: assign number to the user (also wires the
   receipt email and inbox access). Org → Settings configures inbound
   retention. If the customer needs a PBX gateway, follow
   [Adding a new customer whose PBX delivers/receives via FreeSWITCH](#adding-a-new-customer-whose-pbx-deliversreceives-via-freeswitch).
7. **Verify** — walk the [First-run smoke checklist](#first-run-smoke-checklist).

## Concepts

- **Organization** — a portal control-plane tenant. Creating one provisions a
  new gofaxserver `tenant` plus one generated **service account**
  (`svc_<slug>_<random>`) whose password is stored AES-256-GCM encrypted in the
  portal DB. Portal users are not created on gofaxserver.
- **Org user / fax user** — a `portal_users` row with `role=user` and one
  `org_id`. There is no separate `OrgUser` table and no many-to-many org
  membership. Usernames are globally unique across the portal, not unique only
  within an org. Passwords are bcrypt hashes local to the portal.
- **Global admin** — a `portal_users` row with `role=admin`, normally with no
  `org_id`. Admins manage every org and backend administration surface. There
  is no org-scoped admin role and no self-service org administration.
- **Numbers and assignments** — each number is registered on gofaxserver under
  the org's tenant and mirrored locally. `user_numbers` assigns portal users to
  local numbers. That one assignment controls outbound caller-ID permission,
  inbound inbox visibility, and inclusion in completion-receipt email rules.
- **Direct-integration tenant** — a gofaxserver tenant used by an external
  system rather than by portal end users. Its `tenant_users` are API
  credentials, not portal accounts, and it has no portal org, users, or inbox.
- **Poller** — reconciles portal job state every few seconds from `/fax/status`
  using per-org service credentials, plus `/admin/faxes` for active-job state.
  It remains the convergence mechanism when a status callback is missed.
- **Inbound inbox** — numbers with **Inbox** enabled get a gofaxserver
  `endpoint_type=portal` endpoint. Received PDFs are encrypted in the portal DB
  and visible to users currently assigned to the receiving number.

### Role and content-access matrix

| Capability | Global admin | Org user |
|---|---|---|
| Log into the portal | Yes | Yes, if user and org are active |
| Org-enforced TOTP | Not covered by org policy | Required when enabled on the org |
| Manage all orgs, users, numbers, and assignments | Yes | No |
| Manage direct tenants, endpoints, gateways, dialplan, policies, security, and branding | Yes | No |
| View all portal job and inbound metadata | Yes | No; own jobs and assigned-number inbox only |
| Send faxes | No; admin role is excluded from the user realm | Yes, using active assigned numbers only |
| View own prepared documents and previews | N/A | Yes, owner-scoped |
| Download a received fax PDF | **No admin content route exists** | Yes, only for an assigned matched number |
| View upstream call/job metadata | Yes | Limited to own portal job history |
| Delete inbound fax rows/PDFs | Yes, audited | No |

Admins are managers, not implicit fax users. In particular, global admins do
not bypass the user realm to read fax content. Unmatched inbound faxes appear
in admin metadata, but their PDFs cannot be downloaded through any admin API.

### Credential and secret map

| Secret/account | Where it lives | What it authenticates | Browser visible? |
|---|---|---|---|
| Portal user password | bcrypt hash in portal DB | Portal password login | Only while the user submits it |
| Portal session token | SHA-256 hash in portal DB | `gofaxportal_session` cookie | HttpOnly cookie only |
| CSRF token | Per-session portal DB row | `X-CSRF-Token` on browser mutations | Returned by login/`auth/me` to the SPA |
| TOTP shared secret | Domain-separated AES-GCM sealed in portal DB | Portal's second factor | QR/manual secret shown during enrollment only |
| Org `svc_*` password | AES-GCM sealed on `orgs` in portal DB; encrypted by gofaxserver upstream | Portal → `/fax/send`, `/fax/status`, service-account verification | Never |
| Direct tenant-user password | Encrypted by gofaxserver with core `psk` | External system → `/fax/*` and `/tenant/user/authenticate` | Returned once when created through the portal |
| Direct tenant-user API key | gofaxserver `tenant_users.api_key` | Metadata/credential field returned by direct-user APIs; `/fax/*` still uses username/password | Visible in the direct-tenant admin UI |
| gofaxserver `web.api_key` | Core config and portal config | Portal → gofaxserver `/admin/*` as Basic `admin:<key>` | Never |
| Callback pre-shared key | Core `portal.api_key` and portal `inbound_api_key` | gofaxserver → inbound/status `X-API-Key` | Never |
| Portal `encryption_key` | Portal config and backups | Service-password, inbound-fax, prepared-document, and TOTP sealing domains | Never |

The callback path's `{svc_username}` identifies the org; it is not a second
password check. Configure the shared callback key whenever the callback is not
strictly loopback-only.

## Organization and tenant lifecycle

### Create and link

`POST /portal/api/admin/orgs` currently performs this sequence:

1. Create a **new** gofaxserver tenant using the admin API key.
2. Generate a `svc_*` username, random password, and API key, then create that
   tenant user upstream.
3. Verify the service username/password through `/tenant/user/authenticate`.
4. Seal the service password and save the portal org with the returned
   `gofax_tenant_id` and `svc_username`.

Later failures trigger a best-effort compensating upstream tenant deletion.
The org's service API key is rotated with the account but is not what the
portal uses for `/fax/*`; those calls use the service username/password.

**There is no adopt-existing-tenant operation.** Creating an org always creates
a new gofaxserver tenant. Admin → Tenants can manage pre-existing direct
tenants, but that does not turn them into portal orgs or give them portal
users. This distinction is important when copying the model to a system whose
routing tenants already exist.

### Numbers, users, and derived notify rules

Adding a number creates the upstream `tenant_number`, then the local mirror.
With Inbox enabled it also creates a number-scoped `portal` endpoint whose
value is the org's service username. Assigning users recomputes and pushes the
number's notify string:

```
email_report->active.assigned.users@example.com,portal->svc_org[,custom segments…]
```

The `email_report` segment is included only for active assigned users with an
email and `email_notify=true`; `portal->` is always present. Changing a user's
email, active flag, notification toggle, assignments, or deleting the user
re-pushes affected numbers. Custom segments stored in the portal are preserved;
out-of-band upstream edits are reported as drift and can be overwritten by a
portal resync.

The same assignment list gates sending and inbox access. Deactivating a number
removes it from the user's active outbound list; removing an assignment also
removes that user's inbox visibility for subsequently queried historical rows.

### Activate, deactivate, purge, and recover

| Action | Portal effect | Upstream effect |
|---|---|---|
| Deactivate org | Blocks new org-user logins and every user-realm request; admin management remains available | Tenant and routes are left intact |
| Reactivate org | Restores org-user access, subject to user active/TOTP state | No change |
| Disable org 2FA | Bypasses TOTP for that org's users but retains their sealed secrets | No change; gofaxserver never sees TOTP |
| Rotate credentials | Stores a newly sealed password after upstream verification | Updates or recreates the org's service user with a new password/API key |
| Reconcile | Read-only report of tenant, service-auth, number, and notify drift | Reads live tenants, users, numbers, and service authentication |
| Re-sync notify | Recomputes all derived + custom number rules | Rewrites each upstream number's notify field |
| Purge org | Deletes local numbers, inbound rows, and assignments; deactivates users and revokes their sessions; deletes the org row | Best-effort deletion of portal endpoints, numbers, and tenant |

Purge is destructive and is not an atomic cross-database transaction.
Portal-endpoint and per-number deletion errors are ignored. Only the final
upstream tenant-deletion error is included in the audit detail; none of these
best-effort upstream failures stops the local purge or prevents the
`purged:true` response. Treat backups and the reconciliation report as
prerequisites for any recovery planning.

Do not hand-edit a portal-owned tenant or its `svc_*` user through the direct
tenant UI, CLI, or curl. Use **Rotate credentials**, **Re-sync notify**, and
**Reconcile** so the portal mirror and sealed credentials remain valid.

## Portal UI map

The Vue SPA is served under `/portal` and uses separate role homes.

| Area | Route | Purpose |
|---|---|---|
| User: Send Fax | `/portal/app` | Prepare, preview, and send using assigned caller IDs |
| User: My Faxes | `/portal/app/faxes` | Own job history and live/terminal state |
| User: Inbox | `/portal/app/inbox` | Assigned-number inbound faxes and PDF downloads |
| Admin: Orgs | `/portal/admin` and `/portal/admin/orgs/:id/{users,numbers,settings}` | Org lifecycle, org users, numbers, assignments, 2FA, and retention |
| Admin: Tenants | `/portal/admin/tenants` | Direct gofaxserver tenants, tenant users, and numbers |
| Admin: Active Faxes / All Jobs / Inbound Faxes | `/portal/admin/{active,jobs,inbound}` | Active calls, all local and upstream results, inbound metadata |
| Admin: Security / Audit | `/portal/admin/{security,audit}` | SIP sentry and portal audit trail |
| Admin: Configure | `/portal/admin/{endpoints,gateways,templates,dialplan,fax-policies,branding}` | Backend routing and portal branding administration |

The legacy `/admin/users` and `/admin/numbers` SPA paths redirect to Orgs.
Org-user management lives under **Admin → Orgs → Manage → Users**. The current
SPA has no global-admin creation or password-reset screen; those operations
use the authenticated admin API described below.

### Bootstrap and global-admin password rotation

The bootstrap account is created only when the entire `portal_users` table is
empty. Once any user exists, restarting with bootstrap variables set does not
reset a password or create a recovery admin.

After the first login, rotate the bootstrap password through
`POST /portal/api/admin/users/{id}/password`. The response from login contains
both the admin `id` and session `csrf_token`. For example:

```bash
# Save the session cookie; copy id and csrf_token from the JSON response.
curl -c portal.cookies -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"<bootstrap-password>"}' \
  https://<host>/portal/api/auth/login

curl -b portal.cookies \
  -H 'Content-Type: application/json' \
  -H 'X-CSRF-Token: <csrf_token>' \
  -d '{"password":"<new-password-at-least-10-chars>"}' \
  https://<host>/portal/api/admin/users/<admin-id>/password
```

Password reset revokes all of that user's sessions. Additional global admins
can be created with `POST /portal/api/admin/users` using `role:"admin"` and no
`org_id`; org users are created in the org UI with `role:"user"` and a required
`org_id`. Admin creation accepts a nonempty password, while the password-reset
operation enforces at least 10 characters. Use a strong password for both.

## Receiving faxes (inbound)

The portal is no longer outbound-only: each org's numbers can receive faxes
straight into the portal inbox.

**How delivery works.** When an admin adds a number with Inbox enabled, the
portal creates a gofaxserver endpoint `type=number`,
`endpoint_type=portal`, `endpoint=<org's svc_username>` (toggling Inbox off,
or deleting the number, removes it again). When a fax arrives for that
number, gofaxserver converts it to PDF and POSTs it to
`<portal.url>/portal/api/inbound/<svc_username>` — the same JSON payload and
retry/backoff semantics as `webhook` endpoints (`FaxJobWithFile`: flattened
job fields + base64 PDF, `X-File-SHA256`/`X-File-Bytes` headers). The
payload also carries the reception's call outcome (`call_success`,
`call_partial`, `call_total_pages`, `call_hangup_cause`, `call_result_text`):
**partial receptions** (the call dropped after ≥1 page transferred) are
delivered like complete faxes but flagged `call_partial=true`, and the
portal inbox shows them with a `partial` badge and a pages ratio (e.g.
10/15). The portal
URL and an optional pre-shared key live in gofaxserver's config:

```json
"portal": { "url": "http://127.0.0.1:8081", "api_key": "shared-secret" }
```

`portal.api_key` must match the portal's `inbound_api_key` /
`PORTAL_INBOUND_API_KEY`; the portal rejects deliveries with a wrong or
missing key (401). Both empty is acceptable when the services are
loopback-only. Unknown service accounts (e.g. backend tenants not managed by
the portal) get a non-retriable 404.

**Encryption at rest.** Received PDFs are sealed with AES-256-GCM before
they touch the database (`inbound_faxes.file_enc` bytea). The key is
domain-separated from the service-account password box — both derive from
`encryption_key`, but blobs sealed for one purpose cannot be opened with the
other box. The plaintext SHA-256 and byte size are stored alongside; the
SHA-256 is re-verified on every decryption. Losing/rotating `encryption_key`
makes stored faxes undecryptable, so back it up with the DB. Plaintext exists
only in memory while serving a download.

**Visibility.** A fax is linked to the org (via the service account) and to
the mirrored number (via the callee). Users see inbox items for numbers on
their current assignment list — the same per-user list that gates outbound
sending — and can view/download the decrypted PDF. Faxes whose callee isn't
mirrored in the portal are stored with `number_id=null` and appear as
"unmatched" in admin metadata. Admin inbound access is deliberately limited
to metadata, upstream attempt details, and audited deletion; there is no admin
PDF route. Delivery is idempotent on `(org, job_uuid)`, so gofaxserver retries
never duplicate an inbox entry.

**Retention.** Each org has a `retention_days` setting under **Admin → Orgs →
Manage → Settings**. The default is 30 days, valid nonzero values are 1–3650,
and 0 keeps inbound faxes indefinitely. The retention worker runs at startup
and hourly, deleting expired inbound rows and their sealed PDFs in batches.
Outbound `fax_jobs` metadata and upstream `fax_job_results` are not deleted.
Admins can also delete individual inbound rows manually; purging an org deletes
its stored inbound faxes too. The same worker independently sweeps expired
prepared outbound documents and previews according to their converter TTL.

## Outbound send and status flow

1. The user prepares a document or chooses the legacy one-shot PDF/TIFF path.
   Preparation, conversion, previews, and cover-page generation happen in the
   portal. Prepared content is sealed in the portal DB and owner-checked.
2. `POST /portal/api/faxes` revalidates the session, user realm, org state,
   rate limit, upload, and exact `caller_number` against the user's active
   assignments. This is narrower than gofaxserver's tenant-level check.
3. The portal unseals the org's service password and calls
   `POST /fax/send` with Basic `svc_*` credentials, the document,
   `caller_number`, `callee_number`, and `source=portal`.
4. gofaxserver validates that the caller number belongs to the authenticated
   service account's tenant, creates the job UUID and submission result, then
   applies dialplan transforms and resolves source/destination tenants,
   endpoints, gateway policy, queue retries, and FreeSWITCH transmission.
5. After upstream acceptance, the portal inserts its own `fax_jobs` row with
   the same UUID, org/user ownership, numbers, filename, and `queued` state.
   A successful prepared upload is deleted at this point. If the local insert
   fails after upstream acceptance, the API returns 500 **with the upstream
   `job_uuid`** so the accepted job is not silently lost.
6. The portal learns progress in two ways: the final-status callback updates
   nonterminal jobs immediately, while the poller reads `/fax/status` and the
   active-fax tracker. Duplicate/late callbacks never regress a terminal job,
   and polling converges missed callbacks. Jobs with no terminal upstream
   result after 24 hours are marked failed by the poller.

For routing and delivery semantics after handoff, see
[TENANTS.md](TENANTS.md#endpoint-resolution--delivery-semantics) and
[ARCHITECTURE.md](ARCHITECTURE.md#data-flow).

## How receipts actually work (verified against gofaxserver source)

gofaxserver dispatches notifications at the end of every queued fax job
(`queue.go:processFax` → `notify.go:processNotifyDestinationsAsync`),
regardless of direction:

- **Outbound (portal sends):** destinations resolve from the **source side** —
  the *caller* number's `notify` **merged with** the source tenant's (both
  fire, deduplicated by `type->destination`). The router stamps `SrcTenantID`
  from the caller number (`router.go:routeFax`), so a number registered to an
  org receives its own transmission receipts. This is what the portal wires up
  on assignment.
- **Inbound receptions:** same mechanism from the destination side (callee
  number's `notify` merged with the destination tenant's). A number therefore
  also gets reception notices — harmless for outbound-only assignments.

Behavior details worth knowing:

- `email_report->…` fires **once per job when all attempts conclude — success
  or failure** — attaching a PDF report (caller/callee/timestamps + per-attempt
  status table). It does not attach the fax itself (`email_full` does), and it
  is not failure-gated (`email_full_failure` is).
- Multiple recipients on one entry are `;`-separated (the SMTP layer splits).
- Number-level and tenant-level `notify` are **merged** at dispatch — both
  fire, deduplicated by `type->destination` (see TENANTS.md). Assignment and
  number-resync operations write number-level strings; an org's separate
  `tenant_notify` setting writes tenant-level rules.
- **Custom notify rules** survive re-syncs because the portal owns them: each
  number has a `custom_notify` field and each org an optional `tenant_notify`
  field (both validated `type->destination[,…]` segment lists). The derived
  string pushed upstream is `assigned-user emails + portal->svc + custom
  segments`, so assignment changes, user edits, and full org re-syncs rewrite
  the derived portion while custom segments ride along untouched. Rules set
  out-of-band (direct on gofaxserver) are *not* preserved — reconcile flags
  them as drift and the next re-sync removes them; enter customs in the portal
  instead. The direct TenantsView admin UI warns when editing a tenant claimed
  by a portal org.
- Lookups are exact string matches on the registered number, so numbers must
  be stored in the dialplan-normalized format (e.g. 10 digits) — the same
  value used as `caller_number` in `/fax/send`.
- Success-only / failure-only *report* emails are not supported natively and
  would require a gofaxserver change (deliberately out of scope).

## Outbound status push (notify type `portal`)

The portal tracks outbound jobs primarily by polling gofaxserver
(`internal/poller` → `/fax/status`). To make final outcomes land instantly,
the portal also registers itself as a notify destination: every number's
pushed notify string is

```
email_report->user1@x;user2@y,portal-><org svc_username>[,custom segments…]
```

(the `email_report` part only when assigned users with emails *and* the
`email_notify` toggle on exist; the `portal->` part always; custom segments
only when the number's `custom_notify` field is set). gofaxserver's
notify dispatcher understands the
`portal` type: at job completion it POSTs a compact JSON payload — **no file
data** — to `<portal.url>/portal/api/notify/<svc_username>` with the same
`X-API-Key` pre-shared-key auth as inbound fax delivery:

```json
{
  "uuid": "3f7c1f2e-…", "success": true, "all_attempts_failed": false,
  "attempts": 2, "transferred_pages": 4,
  "result_text": "OK", "hangup_cause": "NORMAL_CLEARING",
  "caller_id_number": "+17785559876", "callee_number": "+16045551212",
  "start_ts": "…", "end_ts": "…"
}
```

The receiver (`handlers_notify.go`) flips the matching `FaxJob` to
`success`/`failed` (with pages, result text, completed-at) — but only while
the job is still non-terminal, so duplicate or late pushes never regress a
finished job. Unknown job UUIDs are 200 no-ops: inbound faxes and faxes
submitted outside the portal trigger the same notify string and must not
error. The push is fire-and-forget upstream (one POST, logged on failure) —
**the poller remains the source of truth** and converges anything a push
missed (portal down, network blip, `portal.url` unset).

Notes:

- The notify string lives on the gofaxserver number, so existing numbers pick
  up `portal->…` on their next portal-side update (assignment change, number
  edit, assigned-user profile change, Admin → Orgs → **Re-sync notify**, or
  re-adding the number).
- Requires `portal.url`/`portal.api_key` on gofaxserver and `inbound_api_key`
  on the portal — the same pair inbound delivery already uses.
- Mid-transmission events (page-by-page progress) are not pushed; the
  queued→sending transition still comes from the poller's active-faxes
  snapshot.

## Adding a new customer whose PBX delivers/receives via FreeSWITCH

The portal provisions gofaxserver-side state (tenant, service account,
numbers, endpoints). FreeSWITCH gateway configuration can also be automated
when gofaxserver has `freeswitch.gateway_config_dir` set (a path shared with
the FreeSWITCH host/container — `/etc/freeswitch/gateways` on Path B,
`./volumes/gateways` on Path A):

**Admin → Gateways** — pick a template (`sbc` for upstream carriers, `pbx`
for customer PBXs), enter the gateway name (e.g. `pbx_<customer>`), the
`realm` (PBX/SBC host or IP), optional SIP-auth credentials
(`register` + username/password), the scope (tenant/number/global), priority,
and whether to use bridge/transcoding mode. Scope targets are chosen from
dropdowns: **portal** orgs/numbers (translated to the linked gofaxserver
tenant/number automatically) or **direct** gofaxserver tenants/numbers —
including tenants that have no portal org at all. Submitting renders the XML
into the gateways directory, reloads the `fax` sofia profile over the event
socket, and creates the matching endpoint in one step. The table shows each
gateway's live `sofia status` state — registered gateways additionally show
the monitor's tracked `last_state`.

The Gateways tab header also exposes **FreeSWITCH profile control**:
**Rescan profile** (`reloadxml` + `sofia profile fax rescan`, safe) and
**Restart profile** (full restart — drops active calls, double-confirmed).

Gateway-kind endpoints that exist without a managed gateway (e.g. rows from
an imported database) are listed under **Unmanaged gateway endpoints** with a
**Provision…** action: pick a template, adjust the extracted params (realm
defaults to the endpoint's IP), and the portal renders the FreeSWITCH XML and
links the existing endpoint to the new managed gateway — no routing row is
recreated.

The Gateways tab also surfaces **drift** between the database and disk:
XML files present in the directory with no DB record appear under
"Unmanaged files" with **Adopt** / **Delete** actions, and managed gateways
whose file went missing show a **Re-render** repair action. Endpoints created
by provisioning are marked "⚙ managed" on the Endpoints tab (edit/delete
there is disabled; gofaxserver's API refuses such edits with 409).

Templates themselves are database-backed and editable under **Admin →
Templates** (Go template syntax; declared `{{.variables}}` drive the
provision form). The dialplan is editable under **Admin → Dialplan** when
gofaxserver runs with `dialplan.source = "db"` (the tab shows a banner when
config-file mode is active and the rules are inactive). Full parameter
reference: [GATEWAYS.md](GATEWAYS.md).

**Admin → Fax Policies** manages gofaxserver's T.38/ECM/V.17 policy rules
(`fax_policy_rules`): create/edit/delete manual rules scoped by dst, src, or
src/dst pair and by call type (`softmodem` vs `bridge`), inspect auto-learned
rules with their failure/success counters, expire a rule to reset it to
probing, dry-run policy resolution for any src/dst/call-type, and browse or
clear the persisted flip-flop pair states. See
[API_REFERENCE.md](API_REFERENCE.md#fax-policy-rules-t38--ecm--v17).

When provisioning is **not** enabled (no `gateway_config_dir`, or no shared
filesystem with FreeSWITCH), the gateway XML must still be created manually
(`./volumes/gateways` on Path A, `/etc/freeswitch/gateways` on Path B) and
loaded with `fs_cli -x "sofia profile fax rescan"` (`docker exec freeswitch
fs_cli -x …` on Path A)
— see [GATEWAYS.md](GATEWAYS.md); then register the matching endpoint in the
portal (**Admin → Endpoints** or `POST /portal/api/admin/endpoints`):
`type=tenant`, scope source `portal` with `type_id=<portal org id>`
(or `direct` with `type_id=<gofaxserver tenant id>`), `endpoint_type=gateway`,
`endpoint=pbx_<customer>:<PBX_IP_OR_HOSTNAME>`, desired priority (use `666` for
outbound-only, i.e. no inbound delivery).

## Direct-integration tenants (Admin → Tenants)

Not every customer belongs on the portal. **Admin → Tenants** manages
gofaxserver tenants directly — nothing is mirrored into the portal database,
and every change is proxied live to gofaxserver's `/admin/*` API and recorded
in the audit log (`DIRECT_TENANT_*`, `DIRECT_USER_*`, `DIRECT_NUMBER_*`).
For each tenant you can:

- create/rename/delete the tenant and set its notify list,
- manage **auth users** (username/password + API key) used for direct
  `/fax/send` basic-auth sending and `/tenant/user/authenticate`; blank
  password/API key on creation auto-generates them. The plaintext password is
  returned only in the creation response and cannot be retrieved later; API
  keys remain visible in the direct-tenant admin UI and list responses,
- assign/remove **numbers** (number, caller-ID name, fax header, notify) —
  including to tenants that were created out-of-band (imported databases,
  CLI provisioning).

These tenants keep working entirely outside the portal: no org, no portal
users, no inbox. Inbound routing for them is managed via **Admin →
Endpoints** with the `direct` scope source.

## Layout

| Path | Purpose |
|------|---------|
| `cmd/portal/` | entrypoint |
| `internal/config` | config + env overrides |
| `internal/models`, `internal/db` | GORM models + migration (own DB) |
| `internal/auth` | bcrypt, sessions, rate limiting |
| `internal/crypto` | AES-GCM secret sealing |
| `internal/fsclient` | typed gofaxserver API client (incl. reconciliation lists) |
| `internal/api` | Iris HTTP API + RBAC middleware + audit |
| `internal/convert` | portal-side docx/doc/png/jpeg/tiff → PDF, cover pages, B&W previews, prepared-doc store |
| `internal/poller` | job status reconciliation loop |
| `frontend/` | Vue 3 + Vite SPA (embedded into the binary via `go:embed`) |

## Document conversion, previews & cover pages

The portal accepts **PDF, TIFF, PNG, JPEG, DOCX and DOC** uploads for sending
and converts everything to a normalized PDF **portal-side** — gofaxserver is
untouched and still receives only PDF/TIFF via its unchanged `/fax/send`
pipeline. The send flow is two-step: **Prepare preview → review → Send**.

Engines per input type (`internal/convert`):

| Input | Engine |
|-------|--------|
| `.png` / `.jpg` / `.jpeg` | pure-Go rasterization onto a US Letter page (1728×2156, fax geometry), embedded via fpdf |
| `.docx` / `.doc` | **Gotenberg** sidecar container (LibreOffice), loopback-only |
| `.tif` / `.tiff` | ImageMagick (multi-page CCITT fax TIFFs), at the file's own resolution |
| `.pdf` | pass-through (validated + page-counted) |

- **Image fit modes** — `constrain` (default: preserve aspect, white
  letterbox), `fill` (cover the page, crop overflow), `stretch` (distort to
  exactly fill).
- **Cover page** — optional; fill in To / From / Subject / Comments and a
  Letter cover sheet is generated (fpdf) and prepended (pdfcpu merge) with an
  automatic "pages: N (including this cover page)" line.
- **Fax-accurate preview** — Ghostscript renders every page to B&W PNG at
  204×196 dpi, the same geometry gofaxserver's own tiffg3 conversion uses, so
  what the user sees is what the receiving fax machine prints. Preview
  rendering is best-effort: if `gs` is unavailable the document is still
  sendable, just without previews.
- **Lifecycle** — prepared documents are stored **in the portal DB**, sealed
  with AES-256-GCM under a domain-separated key derived from `encryption_key`
  (`prepared_faxes` + `prepared_fax_previews` tables — the same construction
  as received faxes, nothing plaintext on disk; the whole pipeline runs in
  memory and external tools exchange plaintext over pipes). Documents are
  deleted on send, on explicit discard, or by the retention sweeper after
  `converter.prepare_ttl_minutes` (default 60). Every access is owner-checked
  in the SQL query itself (no cross-user oracle); `max_pages` (default 50)
  caps converted documents.

Gotenberg runs on bridge networking with its API published on
`127.0.0.1:${GOTENBERG_PORT:-3200}` only (see `portal/docker-compose.yml`) —
LibreOffice is the component that parses untrusted office files, so it stays
outside the portal process and image. Preparing is separately rate-limited
(`PORTAL_PREPARE_RATE_PER_HOUR`, default 240/h/user) and every prepare,
failure, discard and send is audit-logged.

The one-shot `POST /portal/api/faxes` with a raw `file` field still works for
PDF/TIFF exactly as before (back-compat); other formats must go through the
prepare flow.

## Configuration

Copy `portal/config.json.sample` to `portal/config.json`, configure through
supported environment variables, or use both. The loader starts with defaults,
overlays the JSON file when present, then applies recognized environment
overrides. A missing file is allowed.

### Settings and Compose pass-through

**Forwarded** below means the checked-in `portal/docker-compose.yml` explicitly
passes the variable into the `gofaxportal` container. Writing an unforwarded
variable in `portal/.env` does **not** make it visible to the portal process;
use the mounted JSON config for those settings or add the variable through a
Compose override. This distinction currently matters for the callback key,
trusted proxies, and several converter/rate settings.

| JSON key / default | Environment override | Forwarded | Purpose |
|---|---|---:|---|
| `listen` (`:8081`) | `PORTAL_LISTEN` | No | Portal HTTP listen address |
| `cookie_secure` (Go default false; Compose default true) | `PORTAL_COOKIE_SECURE` | Yes | Sets Secure on the session cookie; required for HTTPS, must be off for plain HTTP |
| `database.host/port/user/password/database` | `PORTAL_DB_HOST`, `PORTAL_DB_PORT`, `PORTAL_DB_USER`, `PORTAL_DB_PASSWORD`, `PORTAL_DB_NAME` | Yes | Portal-only PostgreSQL connection; Compose defaults to port 5433 |
| `database.sslmode` (`disable`) | `PORTAL_DB_SSLMODE` | No | PostgreSQL SSL mode |
| `database.timezone` (`America/Vancouver`) | None | N/A | PostgreSQL session timezone |
| `session_secret` (required) | `PORTAL_SESSION_SECRET` | Yes | Random secret for the portal deployment |
| `encryption_key` (required) | `PORTAL_ENCRYPTION_KEY` | Yes | Root key for domain-separated service-password, fax, prepared-document, and TOTP encryption; back up with the DB |
| `gofaxserver.base_url` (`http://127.0.0.1:8080`) | `PORTAL_GOFAX_BASE_URL` | Yes | gofaxserver API base URL |
| `gofaxserver.admin_api_key` (required) | `PORTAL_ADMIN_API_KEY` | Yes | Matches gofaxserver `web.api_key` |
| `inbound_api_key` (empty) | `PORTAL_INBOUND_API_KEY` | **No** | Shared `X-API-Key` for inbound and status callbacks; must match core `portal.api_key` |
| `trusted_proxies` (`127.0.0.1`, `::1`) | `PORTAL_TRUSTED_PROXIES` (comma-separated) | **No** | Direct proxy peers allowed to supply forwarded client-IP headers |
| `poll_interval_seconds` (5) | None | N/A | Outbound status reconciliation interval |
| `upload_max_mb` (20) | None | N/A | Raw upload and decoded inbound-PDF limit |
| `login_rate_per_minute` (5) | None | N/A | Login/TOTP sliding-window limit |
| `send_rate_per_hour` (120) | None | N/A | Per-user send limit |
| `prepare_rate_per_hour` (240) | `PORTAL_PREPARE_RATE_PER_HOUR` | **No** | Per-user prepare limit |
| `bootstrap_admin.username` (`admin`) | `PORTAL_BOOTSTRAP_USERNAME` | Yes | First portal admin username |
| `bootstrap_admin.password` (empty) | `PORTAL_BOOTSTRAP_PASSWORD` | Yes | Creates the first admin only when the user table is empty |
| `bootstrap_admin.email` (empty) | `PORTAL_BOOTSTRAP_EMAIL` | **No** | Optional first-admin email |
| `converter.enabled` (true) | `PORTAL_CONVERTER_ENABLED` | Yes | Enables prepare/conversion routes |
| `converter.gotenberg_url` (`http://127.0.0.1:3200`) | `PORTAL_GOTENBERG_URL` | Yes | DOC/DOCX conversion sidecar |
| `converter.ghostscript_bin` (`gs`) | `PORTAL_GS_BIN` | **No** | Preview renderer |
| `converter.imagemagick_bin` (`magick`) | `PORTAL_MAGICK_BIN` | **No** | TIFF conversion |
| `converter.prepare_ttl_minutes` (60) | `PORTAL_CONVERTER_TTL_MINUTES` | **No** | Prepared-document lifetime |
| `converter.max_pages` (50) | `PORTAL_CONVERTER_MAX_PAGES` | **No** | Converted-document page cap |
| `converter.default_fit_mode` (`constrain`) | `PORTAL_CONVERTER_DEFAULT_FIT` | **No** | `constrain`, `fill`, or `stretch` |
| Compose-only DB bind (`127.0.0.1`) | `PORTAL_DB_LISTEN_ADDRESSES` | PostgreSQL only | Portal PostgreSQL listen address, not a portal application setting |
| Compose-only Gotenberg publish port (3200) | `GOTENBERG_PORT` | Gotenberg only | Loopback host port mapped to Gotenberg container port 3000 |

The JSON sample uses DB port **5432** for a host-binary/external-PostgreSQL
setup. `portal/sample.env` and the Compose stack use **5433** for the dedicated
portal PostgreSQL container. These are deployment-specific defaults, not two
names for the same database.

Environment overrides only apply when recognized. In particular,
`PORTAL_COOKIE_SECURE=true` or `1` enables Secure cookies, but `false` cannot
override `"cookie_secure": true` from a mounted JSON file. Change the JSON value
to `false` for plain HTTP in that mode. Invalid/nonpositive numeric environment
overrides are ignored, preserving the current JSON or built-in value.

On first start with an empty user table and a bootstrap password set, an
initial global admin is created. If omitted on an empty DB, the portal starts,
logs a warning, and nobody can log in until the variable is set and the portal
restarts. Bootstrap variables are ignored once any portal user exists; they
are not a general lockout-recovery mechanism.

> **Why a bootstrap password even though gofaxserver is already deployed?**
> Portal logins never use gofaxserver `tenant_users`. Portal identities live in
> the portal's own initially empty database, so one initial global admin is
> needed before the admin API/UI can be used. Rotate its password as described
> in [Bootstrap and global-admin password rotation](#bootstrap-and-global-admin-password-rotation),
> then blank the bootstrap password.

### How config reaches the container

- **Env-only (default):** no file is needed for the settings explicitly
  forwarded by `portal/docker-compose.yml`. Fill `portal/.env` from
  `portal/sample.env`. The required application secrets are session secret,
  encryption key, and gofaxserver admin key; Compose also needs the portal DB
  password and a bootstrap password for first run.
- **Mounted JSON config:** uncomment this volume in
  `portal/docker-compose.yml`:
  ```yaml
  volumes:
    - ./config.json:/etc/gofaxportal/config.json:ro
  ```
  This is currently the simplest checked-in way to configure values not
  forwarded by the Compose environment block, including `inbound_api_key` and
  `trusted_proxies`. Recognized forwarded env values still take precedence over
  file values, subject to the Secure-cookie caveat above.
- **Host binary:** pass `-c /path/to/config.json`, or export supported env vars
  directly in the process environment. A host process is not affected by the
  Compose pass-through limitation.

Generate independent secrets and back up the encryption key with the portal
database:

```bash
openssl rand -hex 32   # PORTAL_SESSION_SECRET
openssl rand -hex 32   # PORTAL_ENCRYPTION_KEY
```

Losing the encryption key makes sealed service credentials, received faxes,
prepared documents, and TOTP secrets undecryptable. Replacing it is not a
rotation procedure for existing ciphertext.

## Reverse proxy & TLS (Caddy)

Caddy is part of the **main stack only** (`docker-compose.full.yml`) and
fronts **both** services on one address in the combined single-host
deployment. The portal's own compose file deliberately ships **no** proxy:
if you run the portal separated (portal/docker-compose.yml used directly,
e.g. split-host), front `:8081` with your own proxy/TLS — the root Caddyfile
assumes both services share a host and won't fit that topology. The
`Caddyfile` lives at the repo root, seeded from `Caddyfile.sample` by
`make setup` (never clobbered):

- **Default: plain HTTP on :80** — no DNS or certificates needed; TLS is not
  forced. Set `PORTAL_COOKIE_SECURE=false` in `portal/.env` in this mode or
  logins won't stick (Secure cookies are never sent over http).
- **HTTPS: set your DNS name** — switch to the commented hostname block in
  the `Caddyfile` (DNS must resolve to the host; 80/443 reachable) and Caddy
  obtains/renews certificates automatically, redirecting http → https. Set
  `PORTAL_COOKIE_SECURE=true` again once live.

Caddy runs with `make up`; manage it individually with `make caddy-up` /
`caddy-down` / `caddy-logs`. It uses host networking, so it works against
host-installed (Path B) services exactly the same.

The address is split by path:

- `/portal/*` → portal (`127.0.0.1:8081`)
- everything else (`/fax/*`, `/admin/*`, `/tenant/*`, `/health`) → gofaxserver
  (`127.0.0.1:8080`), proxied through byte-for-byte — existing API clients
  (Basic-auth curl scripts etc.) keep working on the hostname unchanged, and
  can also keep hitting `:8080` directly if it's firewalled to them.

**Guidance for direct-integration tenants** (on-site systems calling `/fax/*`
with their own tenant-user credentials): Basic auth sends credentials
base64-only, so any client reaching the server over an untrusted network
should use `https://<host>` — the API is byte-for-byte identical through
Caddy, only the scheme and port change. On a LAN/VPN, continuing to hit
`:8080` firewalled to the tenant's IPs is fine.

`Caddyfile.sample` ends with a commented IP-restriction snippet for `/admin/*`
you can add to your site block while leaving tenant-user fax endpoints
public. If you do **not** want gofaxserver's admin API on the address at all,
delete the fallback `handle` block instead and expose only `/portal/*` —
clients then continue using direct `:8080` access.

## Build & run

Host builds use the same toolchain references as the container build: Node 20.19+
for the frontend and the Go version declared by `portal/go.mod` (currently Go
1.26). Host-runtime conversion additionally needs Ghostscript and ImageMagick;
DOC/DOCX needs Gotenberg.

```bash
cd portal/frontend && npm install && npm run build   # outputs to internal/web/dist
cd .. && go build -o gofaxportal ./cmd/portal
./gofaxportal -c config.json
```

Host-binary installs additionally need `ghostscript` + `imagemagick` on PATH
(previews / tiff→pdf) and, for docx/doc, a Gotenberg instance
(`docker run -p 127.0.0.1:3200:3000 gotenberg/gotenberg:8`) pointed at by
`converter.gotenberg_url`. Without them, PNG/JPEG conversion and sending still
work; previews and docx/doc/tiff conversion degrade gracefully with an error.

Docker (host networking to match the root compose) — this starts **three**
containers: `gofaxportal-postgres` (its own PostgreSQL on :5433, data in
`portal/postgres/data`), `gofaxportal` (:8081) and `gofaxportal-gotenberg`
(bridge networking, loopback-only :3200 — docx/doc conversion):

```bash
docker compose -f portal/docker-compose.yml up -d --build
```

Database: the compose path needs no manual setup — the postgres container
auto-creates the user/database from `PORTAL_DB_USER` / `PORTAL_DB_PASSWORD` /
`PORTAL_DB_NAME` on first boot, and the portal auto-migrates its schema. For
host-binary installs against an existing PostgreSQL instance, create a
`gofaxportal` database and user by hand:

```sql
CREATE DATABASE gofaxportal;
CREATE USER gofaxportal WITH PASSWORD '...';
GRANT ALL PRIVILEGES ON DATABASE gofaxportal TO gofaxportal;
GRANT ALL ON SCHEMA public TO gofaxportal;
```

> **Migrating an existing portal DB out of gofaxserver's postgres?** Older
> installs kept the portal database inside the main instance on :5432. To move
> it into the dedicated container:
> ```bash
> pg_dump -h 127.0.0.1 -p 5432 -U gofaxportal gofaxportal > portal_dump.sql
> make portal-up   # creates the fresh :5433 container
> psql -h 127.0.0.1 -p 5433 -U gofaxportal gofaxportal < portal_dump.sql
> # then set PORTAL_DB_PORT=5433 in portal/.env and restart the portal
> ```

## First-run smoke checklist

After deployment, walk this once against your live gofaxserver:

1. `curl https://<host>/portal/api/health` → `{"status":"ok"}`
2. Log in with the bootstrap admin → rotate its password through
   `POST /portal/api/admin/users/{id}/password` (see the bootstrap runbook)
3. Create an org (Admin → Orgs) — this provisions a new gofaxserver tenant + `svc_*` account
4. Add a number to the org, create a fax user under Org → Users, and assign
   the number under Org → Numbers
5. Log in as the user, send a small test PDF
6. Watch My Faxes flip `queued → sending → success/failed` — the final
   transition lands instantly via the `portal->` status push (the ~5 s poller
   is the fallback)
7. Confirm the `email_report` receipt lands in the user's inbox
8. Send a fax *to* the org's number — it should appear in the user's Inbox and
   open as a PDF. Admin → Inbound Faxes should show the same item's metadata
   and upstream attempts, but no admin PDF action
9. Admin → Orgs → **Reconcile** should report a clean diff
   (`tenant_exists`, `svc_account_ok`, `svc_auth_ok` all true; no drift rows)

## API surface (session cookie + CSRF)

The complete method/path, payload, response, error, and upstream-proxy
reference is [PORTAL_API_REFERENCE.md](PORTAL_API_REFERENCE.md).

### Path layout (behind Caddy or direct)

The portal serves everything under the `/portal` prefix so one hostname can
front both services without breaking existing gofaxserver API clients:

```
/portal/*        → portal UI (SPA, Vue)
/portal/api/*    → portal API
/fax/*, /admin/*, /tenant/*, /health → gofaxserver (unchanged)
```

Direct access still works too: `http://<host>:8081/portal` (portal) and
`http://<host>:8080/fax/...` (gofaxserver). Session cookies are scoped with
`Path=/portal`.

| API group | Authentication and authorization |
|---|---|
| Login, health, and public branding | No session; login is rate-limited |
| TOTP setup/verify | Short-lived pending-auth token from password login, not a session |
| `/auth/logout`, `/auth/me` | Active portal session; logout requires CSRF |
| `/me/numbers`, `/faxes`, `/inbox` | `role=user`, active org, and enrolled TOTP when required |
| `/admin/*` | `role=admin`; mutations require CSRF |
| `/inbound/{svc_username}`, `/notify/{svc_username}` | gofaxserver callback with active org path and optional shared `X-API-Key`; no session/CSRF |

`GET /portal/api/health` is an unauthenticated static liveness response; it
does not test database or gofaxserver health. Successful login and
`GET /auth/me` return the per-session `csrf_token`. Browser mutations require
that value in `X-CSRF-Token`. Unknown `/portal/api/*` paths return JSON 404,
never the SPA shell.

## Branding / whitelabelling

**Admin → Branding** whitelabels the whole portal (global, not per-org):

- **Portal name** — replaces "Fax Portal" in the navbar, login page heading,
  and browser tab title.
- **Accent color** — overrides the `--accent` CSS variable (buttons, active
  nav links). Empty keeps the built-in default.
- **Navbar logo** — shown in the topbar (28px height) and above the login
  form. PNG/JPEG/GIF/WebP, max 1 MiB. SVG is deliberately not accepted: it is
  served unauthenticated and raster formats cannot carry script.
- **Favicon** — injected as the tab icon. PNG/JPEG/GIF/WebP/ICO, max 1 MiB.

Images live in the portal database (singleton `brandings` row, auto-migrated),
so they are covered by the normal database backup and need no extra volumes.
The public endpoints are read-only and cache for 5 minutes; the SPA busts the
cache with `?v=<updated_at>` after each change, so edits apply immediately.
All changes are written to the audit log.

## Sessions, CSRF, and request scoping

Password login or TOTP completion creates a random 256-bit session token and a
separate random CSRF token. Only the session token's SHA-256 hash is stored.
The browser receives the raw token in `gofaxportal_session`, scoped to
`Path=/portal`, `HttpOnly`, `SameSite=Lax`, and optionally `Secure`. The SPA
receives the CSRF token in the login/`auth/me` JSON and sends it as
`X-CSRF-Token` on POST, PUT, PATCH, and DELETE.

Server-side sessions have a 24-hour lifetime and slide when looked up after
the halfway point. Logout destroys the current session. Password reset,
account deactivation, account deletion, and TOTP reset revoke all sessions for
that user; expired sessions and pending-auth rows are also purged hourly.
Org deactivation does not need to rely on session revocation because the user
realm reloads and rejects an inactive org on every request.

Authorization is enforced in Iris middleware, not by hiding Vue navigation:

- `requireAuth` rejects missing/inactive sessions and checks CSRF on mutations.
- `requireAdminRealm` requires `role=admin`.
- `requireUserRealm` requires `role=user`, a linked active org, and a current
  user row marked TOTP-enrolled when the org currently requires it. This blocks
  pre-existing sessions for users who have not enrolled, but sessions do not
  carry an MFA-verified marker: an already-enrolled user's password-only
  session created while 2FA was disabled remains valid if 2FA is re-enabled.
- Handlers add ownership predicates for jobs, prepared documents, and inbound
  faxes. A foreign object's ID is generally returned as 404 rather than
  revealing its existence.

Login and TOTP limits use in-memory sliding windows keyed by client IP and
username/token; send and prepare limits are per user. Client-IP resolution
trusts forwarded headers only from configured direct proxy peers. These limits
are process-local, so a multi-replica deployment would need an external/shared
limiter to enforce one global budget.

## Two-factor authentication (TOTP)

2FA is opt-in per organization: **Admin → Orgs → Require 2FA** sets
`totp_required` on the org. From then on, every fax user in that org must
complete TOTP before a session is issued:

- **Not enrolled yet** — after password verification the login API returns
  `{"mfa": "enroll_required", "mfa_token"}`; the SPA shows a QR code
  (scannable by Google Authenticator, 1Password, Authy, …) plus the base32
  secret for manual entry, and the first valid code both confirms enrollment
  and completes login.
- **Already enrolled** — login returns `{"mfa": "totp_required",
  "mfa_token"}` and a 6-digit code completes it.

The `mfa_token` is a short-lived (10 min), single-use, rate-limited bridge
stored only as SHA-256; no session cookie is set until the code verifies.
Secrets are AES-256-GCM sealed at rest under a domain-separated key derived
from `encryption_key` (`NewTOTPBox`), live only in the portal database, and
are never exposed to gofaxserver. Codes are standard RFC 6238 (SHA-1, 6
digits, 30 s period, ±1 period skew). Sessions belonging to users who are not
currently enrolled are blocked from the user realm (`403
totp_enrollment_required`) until they re-login and enroll. Sessions do not
record whether MFA completed: re-enabling 2FA does not invalidate an
already-enrolled user's existing password-only session.

Toggling **Disable 2FA** fully bypasses TOTP for the org's users — enrolled
secrets stay stored. Re-enabling requires those retained secrets on subsequent
logins and blocks unenrolled users' sessions, but does not invalidate existing
sessions of already-enrolled users. Recovery when a user loses their
authenticator: **Admin → Orgs → Manage → Users → Reset 2FA**
erases the secret, revokes sessions and pending MFA tokens, and forces
re-enrollment at next login if the org still requires 2FA. Admin accounts
(`role=admin`) are not covered by org 2FA.

## Security notes

- bcrypt(12) password hashes; 256-bit session tokens stored only as SHA-256.
- HttpOnly + SameSite=Lax cookies (enable `cookie_secure` behind TLS).
- Per-user number allowlist enforced server-side before proxying upstream;
  gofaxserver independently enforces tenant-level ownership of caller numbers.
- Upload validation: extension allowlist + magic-byte sniffing (extension and
  sniffed content type must agree) + size cap on both the prepare and
  one-shot send paths; converted output is additionally page-capped.
- Untrusted docx/doc parsing happens only inside the Gotenberg sidecar
  container (LibreOffice), never in the portal process; its API is published
  on loopback only.
- Prepared documents live in the portal DB, sealed AES-256-GCM
  (domain-separated key, same construction as received faxes) with plaintext
  SHA-256 integrity verified on open. Ownership is enforced inside the SQL
  query (another user's prepared id is indistinguishable from an unknown
  one), and rows are deleted on send/discard or swept after the TTL.
  Ghostscript/ImageMagick run with `-dSAFER` and timeouts, exchanging data
  over pipes — plaintext never touches the filesystem.
- Login/send rate limiting; full admin audit trail.
- Optional org-enforced TOTP 2FA (see below); pending-auth tokens are
  single-use, hashed at rest, rate-limited, and expire after 10 minutes;
  TOTP secrets are sealed with a domain-separated AES-256-GCM key.
- Sessions slide: renewed past the halfway point of their 24 h lifetime; all
  of a user's sessions are revoked on password reset or deactivation.
- Jobs that never reach a terminal state (e.g. gofaxserver restarted before
  writing attempt rows) are force-marked `failed` after 24 h by the poller.
- Gateway provisioning runs on gofaxserver behind its admin API key; the
  portal only proxies it for `role=admin` users and audit-logs every action.
  Gateway secrets (SIP passwords) are stored encrypted by gofaxserver
  (`psk`), masked as `********` in API responses, and template params are
  XML-escaped at render time so values cannot inject markup into FreeSWITCH
  config.
- Received fax PDFs are stored AES-256-GCM encrypted (domain-separated key
  derived from `encryption_key`) with plaintext SHA-256 integrity checks on
  every decryption; downloads are scoped to users assigned to the receiving
  number.

## Reconciliation

Because gofaxserver previously had no list APIs, drift was possible if people
edited it out-of-band. It now exposes read-only `GET /admin/tenants|numbers|
users|endpoints`; the portal's per-org **Reconcile** button diffs the mirror
against live state: missing tenants/numbers/users, ID mismatches, whether the
service account exists (`svc_account_ok`) **and whether the stored password
still authenticates** (`svc_auth_ok`), plus per-number `notify` drift against
the computed string (derived + custom segments), and tenant-level notify drift
(`tenant_notify_drift`) when the org manages tenant rules. Reconcile is
read-only; repairs are explicit actions: **Rotate credentials** (fresh svc
password + API key, recreates the upstream user if missing) and **Re-sync
notify** (re-pushes the computed notify string for every number in the org,
custom segments included). The rule:
**manage gofaxserver tenants through the portal**, treat CLI/curl edits as
exceptional, and re-run reconcile after them.

## Related Documentation

- [INSTALLATION.md](INSTALLATION.md) — Full installation guide (gofaxserver + FreeSWITCH + portal)
- [PORTAL_USAGE.md](PORTAL_USAGE.md) — Organization onboarding and daily portal usage
- [DIRECT_TENANTS.md](DIRECT_TENANTS.md) — Direct-integration tenant, gateway, and endpoint onboarding
- [SETUP.md](SETUP.md) — Step-by-step setup procedure
- [GATEWAYS.md](GATEWAYS.md) — FreeSWITCH gateway configuration + API-driven provisioning
- [TENANTS.md](TENANTS.md) — Tenant, endpoint, and notify configuration
- [API_REFERENCE.md](API_REFERENCE.md) — gofaxserver API the portal proxies
- [PORTAL_API_REFERENCE.md](PORTAL_API_REFERENCE.md) — Complete portal browser and callback API reference
- [ARCHITECTURE.md](ARCHITECTURE.md) — System architecture
- [../sms/docs/ARCHITECTURE.md](../sms/docs/ARCHITECTURE.md) — **Design only:** how this model may influence a future SMS service

