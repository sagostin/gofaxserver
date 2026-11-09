# Proposed SMS Architecture

> **Design only — not implemented.**
> This document compares the verified fax portal with a possible SMS service
> and portal. Component names, flows, and ownership rules below are proposals,
> not existing configuration or API contracts. Do not build clients against
> them.

## Purpose and primary difference

The useful fax pattern is a **portal control plane over a routing core**:

- Human admins and org users authenticate to the portal.
- The routing core never needs to issue their web sessions or know their TOTP
  secrets.
- A portal org maps to a routing tenant.
- The portal uses a dedicated machine account when acting for that org.
- Routing callbacks return inbound content and delivery state to the portal.

The main SMS difference is tenant lifecycle. Fax org creation currently creates
a new gofaxserver tenant. An SMS deployment may already have tenants, numbers,
sender IDs, routes, and direct-integration users that must remain authoritative.
The SMS portal should therefore treat **linking to an existing routing tenant**
as a first-class workflow, not assume that every org owns a newly created empty
tenant.

## Fax patterns to retain or change

| Area | Verified fax behavior | Proposed SMS interpretation |
|---|---|---|
| Service boundary | Separate portal binary, SPA, and PostgreSQL DB | Retain the separate control plane and identity domain |
| Org-to-tenant mapping | `orgs.gofax_tenant_id` points at a newly created core tenant | Store an SMS core tenant ID, but support linking an existing tenant |
| Human org users | `portal_users`, `role=user`, one `org_id` | Retain initially; decide whether SMS needs multi-org membership |
| Admins | Global `role=admin`; no org-admin role | Retain global admins; explicitly decide whether delegated org admins are required |
| Machine access | One generated `svc_*` core tenant user per org | Use a dedicated least-privilege SMS service credential per linked org |
| Direct integrations | Core tenant users authenticate external systems, not the portal | Preserve without confusing those credentials with human portal users |
| Number assignment | Local join controls caller ID, inbox, and receipt rules | Map to sender IDs/numbers only if the SMS core has equivalent ownership rules |
| Outbound status | Push for low latency, polling for convergence | Delivery receipts plus reconciliation; define which record is authoritative |
| Inbound delivery | Core callback with org path and shared key | MO/inbound-message callback with org correlation, authentication, and idempotency |
| Content privacy | Admins see inbound metadata but cannot read PDFs | Make an explicit decision for message bodies; do not inherit accidentally |
| Media pipeline | PDF conversion, previews, cover pages, TIFF/FreeSWITCH/T.38 | Replace with message encoding, segments, media/MMS if supported, providers, and delivery receipts |
| Background work | Status poller, session janitor, retention sweeper | Retain the patterns for receipt reconciliation, session cleanup, and message retention |

Reuse the security and ownership ideas, not fax-specific names or workflows.
A new Go module also cannot casually reuse `portal/internal/*` as a public
library. Shared code should be extracted deliberately, or the SMS implementation
should own its adapted implementation with its own tests.

## Proposed system topology

```text
                               SMS portal PostgreSQL (future)
                               ┌────────────────────────────┐
                               │ orgs and tenant links      │
                               │ human users, roles, MFA    │
                               │ sender assignments         │
                               │ messages and receipt state │
                               │ sessions and audit         │
                               └─────────────▲──────────────┘
                                             │
Browser ── HTTPS/session ──► SMS portal ─────┤
                               │             │
             core admin API key│             │svc credential per org
                               ▼             │
                         SMS routing core (existing/future)
                               │             │
                               │ existing    │ inbound messages / receipts
                               │ tenants,    ▼
                               │ sender IDs, authenticated callbacks
                               │ routes,
                               │ providers,
                               │ core users │
                               └────────────┘
```

The diagram shows trust boundaries, not proposed URL paths. The browser should
never receive the core admin key, per-org service password, provider secrets,
or callback pre-shared key.

### Responsibility split

**SMS routing core**

- Owns pre-existing tenants and their routing configuration.
- Owns sender IDs/numbers, providers, route selection, submission, MO handling,
  and delivery-receipt generation.
- Authenticates core administration and machine/direct-integration accounts.
- Remains the source of truth for whether a sender/route belongs to a tenant.

**SMS portal**

- Owns human accounts, global admin authorization, org membership, sessions,
  CSRF, TOTP, and portal audit records.
- Maps portal orgs to core tenants without silently taking over core routing.
- Applies per-user sender permissions before calling the core.
- Stores portal-facing message metadata and any message content/attachments it
  is explicitly designed to retain.
- Reconciles submitted messages and delivery receipts with core records.

## Identity and account model

The fax portal uses one human account table with a `role` and nullable org ID.
That is simple and sufficient for its two roles. SMS should choose its roles
explicitly before copying the schema.

| Proposed account type | Human or machine | Intended scope | Core representation |
|---|---|---|---|
| Global portal admin | Human | All portal orgs and selected core administration | None required |
| Org admin, if needed | Human | User/sender management within one org | None required |
| Org user | Human | Send/view only within permitted org and sender scope | None required |
| Org service account | Machine | Portal → core calls for one linked tenant | Dedicated core tenant/service credential |
| Direct-integration user | Machine | External system → core, independent of portal | Existing core tenant user |
| Core admin credential | Machine | Portal → privileged core administration | Core configuration, not a portal user |

Important boundaries:

- A core tenant user is not automatically a portal user.
- A portal admin is not automatically a core admin; privileged core calls use
  the configured core admin credential server-side.
- TOTP enrollment belongs to the portal identity domain. It does not change
  core Basic Auth, provider credentials, or direct integrations.
- Org service credentials should be unique per org and never shared with a
  human account or displayed in the SPA.
- Usernames being globally unique is a fax limitation/choice. SMS should decide
  whether to retain it or use `(org_id,username)` uniqueness before migration.

### Role decisions to settle

1. Is global admin + org user enough, or does SMS need delegated org admins?
2. Can a human belong to multiple orgs, or is one `org_id` sufficient?
3. Are global admins subject to a separate mandatory 2FA policy? Fax org policy
   does not cover global admins.
4. Can admins read message bodies and attachments, metadata only, or only
   audited privileged exports?
5. Can org users see all org messages, only their own submissions, or messages
   for assigned sender IDs? The fax model uses own jobs + assigned-number inbox.

## Attaching organizations to existing tenants

This is the largest required departure from the fax lifecycle.

### Proposed tenant-link record

A future org should store at least:

- Portal org ID and display name.
- Core tenant ID, with a uniqueness constraint if the mapping is one-to-one.
- A link/ownership mode such as `linked` or `managed`.
- Dedicated service-account identifier and sealed secret reference.
- Active state, portal 2FA policy, and portal retention policy.
- Optional sender/route mirror version or last-reconciled timestamp.

`linked` would mean the core tenant and its routes pre-date the portal and are
not portal-owned. `managed` would mean the portal intentionally created and may
lifecycle-manage the tenant. These names are illustrative; the behavior matters
more than the enum.

### Link-existing flow

A safe future workflow should:

1. Require a global portal admin to select an existing core tenant explicitly.
2. Verify the tenant exists through a read-only core API and is not already
   linked to another portal org.
3. Display the tenant's existing sender IDs/routes for confirmation. Do not
   silently rewrite them.
4. Create or designate a dedicated least-privilege service credential and
   verify it using the core's real authentication path.
5. Seal the credential using a portal-owned encryption key.
6. Save the org-to-tenant link and record an audit event.
7. Run a read-only reconciliation report before enabling user sending.

Creating a brand-new managed tenant can remain a separate workflow for greenfield
customers. It should not be the only way to create an SMS org.

### Lifecycle rules

| Action | Linked existing tenant | Portal-created managed tenant |
|---|---|---|
| Deactivate org | Block portal user access; leave core routes untouched | Same |
| Rotate service credential | Rotate only the portal-dedicated account | Same |
| Reconcile | Report missing tenant, credential failure, sender drift, and route conflicts without mutation | Same, plus managed-field drift if applicable |
| Remove/purge org | Delete portal state and optionally revoke the dedicated credential; preserve the core tenant/routes by default | Core deletion must be separate, explicit, and confirmed |
| Delete core tenant out-of-band | Mark link broken; stop portal sends; require relink/repair | Same |

The fax purge behavior must not be copied blindly: it best-effort deletes the
upstream tenant and numbers. That is dangerous for a portal attached to a
pre-existing production SMS tenant.

### Reconciliation without taking ownership

Reconciliation should answer questions, not silently repair everything:

- Does the core tenant still exist?
- Does the dedicated service account still authenticate?
- Is it scoped to the expected tenant and only the expected permissions?
- Do mirrored sender IDs still exist and belong to that tenant?
- Has core routing changed in a way that affects portal assumptions?
- Are callback/message IDs missing locally or upstream?

Repairs should be explicit per concern: rotate service credentials, refresh a
read-only sender mirror, relink the org, or resend portal-owned callback
configuration. Avoid the fax pattern of recomputing and overwriting an entire
routing-related field unless the SMS core declares that field portal-owned.

## Proposed data ownership

| Data | Authoritative owner | Portal copy/purpose |
|---|---|---|
| Core tenant, routes, providers | SMS core | Tenant ID and read-only reconciliation metadata |
| Human users, roles, org membership | SMS portal | Authoritative |
| Sessions, CSRF, pending MFA, TOTP secrets | SMS portal | Authoritative and never sent to core |
| Org service credential | Core for authentication; sealed portal copy for calls | Rotation must verify core before replacing local copy |
| Sender IDs/numbers and core ownership | SMS core | Optional mirror for pickers and user assignment |
| User-to-sender permission | SMS portal | Authoritative narrower permission checked before core submission |
| Submitted message ID and core delivery state | SMS core | Correlation ID and reconciled user-facing state |
| Portal user/org attribution | SMS portal | Store local user/org alongside core message ID |
| Message body/media | Explicit policy decision | Encrypt and scope if retained; do not store by default without need |
| Delivery receipts | Core event/result | Idempotent portal projection keyed by core receipt/message ID |
| Portal audit records | SMS portal | Actor, action, target, metadata, IP, timestamp |

Every cross-store flow needs a stable correlation ID and a defined answer to
"what happens if the core accepts but the local insert fails?" The fax send
path returns the accepted upstream UUID in its error response; SMS needs an
equivalent recovery/reconciliation strategy.

## Message flows

The following are behavioral requirements, not proposed concrete endpoints.

### Outbound message

1. An org user authenticates to the portal and passes any required TOTP check.
2. The portal verifies active user/org state, rate limits, message validation,
   and the user's permission for the selected sender ID.
3. The portal unseals that org's dedicated service credential and submits the
   message to the core. The browser never sees the credential.
4. The core independently verifies tenant/sender ownership, chooses a route,
   and returns a message/submission ID after acceptance.
5. The portal stores the ID with local org/user attribution and an initial
   state. If local persistence fails after acceptance, the ID must still be
   surfaced/reconcilable.
6. Delivery receipts and/or polling advance the local state without allowing a
   late duplicate receipt to regress a terminal state.

SMS state needs its own model. `queued/sending/success/failed` is not enough for
every provider. Consider accepted, submitted, delivered, undeliverable,
expired, rejected, and unknown/pending, with provider-specific detail retained
separately.

### Inbound message (MO)

1. The core receives a provider message and resolves the destination sender
   ID/number to a core tenant.
2. It authenticates and posts an idempotent callback correlated to the portal
   org, or makes the event available for portal polling.
3. The portal validates the callback key/signature, org/tenant correlation,
   message ID, size/type limits, and duplicate constraints.
4. The portal stores metadata and any permitted content under the org and
   sender assignment.
5. Users see the message only if their current role/sender scope allows it.

A service username in a callback path may identify the org, as it does in fax,
but it is not authentication by itself. Use a shared key with strict network
boundaries or, preferably where providers require it, a per-org secret or
signature scheme with replay protection.

### Delivery receipts and reconciliation

- Make receipt handling idempotent on the core/provider receipt ID or a
  documented `(tenant,message,receipt-type)` key.
- Define ordering rules for delayed and out-of-order provider receipts.
- Keep provider raw status/detail separate from the normalized user-facing
  state.
- Use polling/read APIs to recover callbacks missed during portal downtime.
- Record callback and reconciliation outcomes for audit/support without
  logging message bodies or credentials by default.

## Authentication and security patterns to carry forward

The fax portal provides useful baseline mechanics:

- bcrypt password hashes and strong random session tokens stored only as hashes.
- HttpOnly, SameSite=Lax, path-scoped cookies, Secure behind TLS.
- CSRF required on every browser mutation.
- Pending MFA tokens that are hashed, single-use, rate-limited, and short-lived.
- TOTP secrets sealed with a domain-separated key; no session until enrollment
  and verification complete.
- Sessions revoked on password reset, deactivation, deletion, and TOTP reset.
- Org state and role checks enforced server-side on every request.
- Per-user resource ownership included in database queries.
- Encryption-key backup coupled to database backup.
- Login/send/prepare limits and audit events.

SMS should adapt rather than copy the policy gaps. In particular, decide global
admin 2FA, delegated org-admin capabilities, message-body privacy, retention,
and multi-replica rate limiting before implementation.

### SMS-specific review items

- Destination/sender normalization and canonical matching.
- Message-length, encoding, Unicode, segment-count, and provider-limit rules.
- MMS/media type and size validation if media is supported.
- Provider webhook signature/replay validation where callbacks originate
  outside the trusted core network.
- Tenant isolation when one sender ID or route is shared by multiple services.
- Message-body and attachment encryption, redaction in logs, and admin access.
- Org-level retention and deletion across portal copies, core history, and
  provider systems, which are not one atomic delete.
- Opt-out/help handling, blocked destinations, quiet hours, and jurisdictional
  compliance if the product scope requires them.
- Per-org/per-user/provider rate limits and backpressure so one org cannot
  exhaust a shared route.

## Component reuse map

| Fax component | SMS disposition |
|---|---|
| Org/service-account/number ownership concepts | Adapt, especially tenant-link ownership |
| Session, CSRF, password, TOTP, and crypto patterns | Reuse design and tests; extract or deliberately reimplement |
| RBAC middleware and audit model | Reuse pattern; extend if org admins/multi-org membership are required |
| Typed `fsclient` boundary | Replace with a typed SMS core client and explicit auth contexts |
| Org and user management SPA patterns | Adapt navigation and scoped management screens |
| Number assignment UI | Replace with sender-ID assignment if supported by the core |
| Inbound/status callback handlers | Replace payload/idempotency/state logic; retain auth and org-scoping principles |
| Poller and retention workers | Retain pattern; replace status and retention semantics |
| `FaxJob`, `InboundFax`, prepared-document models | Replace with message, receipt, MO, and optional media models |
| Document conversion/previews | Do not carry over |
| FreeSWITCH gateways, dialplan, T.38/fax policies | Do not carry over; SMS needs its own provider/route administration |
| Fax `email_report`/`portal->` notify DSL | Do not assume it fits SMS; define core-native message/receipt callbacks |

## Decisions required before implementation

1. **Core contract:** actual tenant, sender, route, submission, status, MO, and
   service-auth APIs, including pagination and error semantics.
2. **Tenant linking:** one-to-one versus many portals per core tenant,
   linked/managed ownership, relinking, and deletion safeguards.
3. **Human roles:** global admin, org admin, org user, membership cardinality,
   and username uniqueness.
4. **Sender permissions:** whether assignments control outbound only, inbound
   only, or both, and how shared sender IDs work.
5. **Message visibility:** own messages versus org-wide history and whether
   admins can access content.
6. **State machine:** normalized message states, terminal rules, out-of-order
   receipts, and reconciliation authority.
7. **Content retention:** body/media storage, encryption, retention, deletion,
   and backup requirements.
8. **Callback security:** shared versus per-org secrets, signatures, replay
   protection, retry status codes, and idempotency keys.
9. **Provider/compliance scope:** SMS only versus MMS, supported encodings,
   opt-outs, delivery assumptions, and regional requirements.
10. **Deployment layout:** future core/portal modules and shared libraries.
    Do not create a code layout that hides these boundaries behind imports or a
    shared database.

Only after these decisions are made should this directory gain runnable code,
configuration samples, database migrations, and an API reference. At that point
this document must be split into verified current behavior and any remaining
future proposals.

## Verified fax references

- [Fax portal architecture and data ownership](../../docs/PORTAL.md#architecture-and-data-ownership)
- [Fax organization and tenant lifecycle](../../docs/PORTAL.md#organization-and-tenant-lifecycle)
- [Fax sessions, CSRF, and request scoping](../../docs/PORTAL.md#sessions-csrf-and-request-scoping)
- [Fax portal API and callback contracts](../../docs/PORTAL_API_REFERENCE.md)
- [Core fax tenant and endpoint semantics](../../docs/TENANTS.md)
