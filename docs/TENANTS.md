# Tenant Configuration Guide

This document details the tenant data model, endpoint types, and configuration modes.

## Data Models

### Tenant

Represents a customer organization.

```go
// gofaxserver/tenants.go:10-15
type Tenant struct {
    ID      uint           `gorm:"primaryKey" json:"id"`
    Name    string         `json:"name"`
    Notify  string         `json:"notify"` // notify list, comma-separated: type->dest,type->dest
    Numbers []TenantNumber `gorm:"foreignKey:TenantID" json:"numbers"`
}
```

### TenantNumber

A phone number assigned to a tenant.

```go
// gofaxserver/tenants.go:26-33
type TenantNumber struct {
    ID       uint   `gorm:"primaryKey" json:"id"`
    TenantID uint   `gorm:"index;not null" json:"tenant_id"`
    Number   string `gorm:"unique;not null" json:"number"` // 10 digits or whatever format matches the dialplan transforms
    Name     string `json:"name"`     // Caller ID name
    Header   string `json:"header"`   // Fax header displayed at top
    Notify   string `json:"notify"`   // Per-number notify; merged with tenant-level (both fire)
}
```

### Endpoint

A connection point for fax routing.

```go
// gofaxserver/endpoints.go:23-31
type Endpoint struct {
    ID           uint   `gorm:"primaryKey" json:"id"`
    Type         string `json:"type"`          // "tenant", "number", or "global"
    TypeID       uint   `json:"type_id"`       // Tenant ID, TenantNumber ID, or 0
    EndpointType string `json:"endpoint_type"` // "gateway", "webhook", "email", "portal"
    Endpoint     string `json:"endpoint"`      // gateway: "xml_name:publicIP"; webhook: URL; email: addr; portal: svc_username
    Priority     uint   `json:"priority"`      // Lower = higher priority
    Bridge       bool   `json:"bridge"`        // Enable T.38/G.711 transcoding
}
```

**Type values:**
- `type` ∈ `{tenant, number, global}`
- `endpoint_type` ∈ `{gateway, webhook, email, portal}`

**Priority 666** — special value meaning "do not receive inbound faxes". The endpoint is filtered out of `getEndpointsForNumber` (inbound delivery) but is still present in `getEndpointsForBridge` for use as a source gateway in outbound bridge calls.

**Priority 999** — reserved for the implicit upstream-fallback group the Router synthesizes when no tenant/number endpoint matches (see [Architecture](ARCHITECTURE.md)).

---

## Integration Modes

### Relay Mode

Faxes pass through without transcoding. T.38 is passed end-to-end when both sides support it.

**When to use:**
- Both PBX and carrier support T.38
- Want lowest latency, no quality loss from transcoding
- Existing setup where both ends are T.38-capable

**Configuration:**
```bash
curl -X POST http://<FAX_SERVER>:8080/admin/endpoint \
  -H "Authorization: Basic ..." \
  -d '{
    "type": "tenant",
    "type_id": <TENANT_ID>,
    "endpoint_type": "gateway",
    "endpoint": "pbx_<NAME>:<PBX_IP>",
    "priority": 0
  }'
```

> **Note:** gateway endpoints created via gateway provisioning
> (`POST /admin/gateway` or the portal's Gateways tab) are *managed* — direct
> `PUT/DELETE /admin/endpoint/{id}` on them is refused with 409. Update or
> deprovision them through the gateway API instead.

**Router behavior** (`gofaxserver/router.go:31-231`):
- Incoming fax from upstream → lookup endpoint for destination number
- Endpoint found → queue fax directly to that gateway
- No transcoding occurs

---

### Transcoding/Bridge Mode

Converts between T.38 and G.711 audio. Enables fax communication between endpoints with different capabilities.

**When to use:**
- PBX does NOT support T.38 (only G.711)
- Customer has FXS gateway for physical fax machines
- Mixed T.38/G.711 environment
- **Recommended default for new customers**

**Configuration:**
```bash
curl -X POST http://<FAX_SERVER>:8080/admin/endpoint \
  -H "Authorization: Basic ..." \
  -d '{
    "type": "tenant",
    "type_id": <TENANT_ID>,
    "endpoint_type": "gateway",
    "endpoint": "pbx_<NAME>:<PBX_IP>",
    "priority": 0,
    "bridge": true
  }'
```

**Router/bridge behavior** (`gofaxserver/router.go:250-313` and `freeswitch_inbound.go`):
- `detectAndRouteToBridge` returns `(bridgeGateway, true)` when the call came from an upstream gateway AND the destination has a bridge-enabled tenant/number endpoint.
- The inbound leg is bridged to the destination gateway with `t38_gateway self nocng` on either side, transparently transcoding between T.38 and G.711.
- Falls back to G.711 softmodem if T.38 negotiation fails (Postgres-backed fax policy rules + persisted per-pair flip-flop probing).

---

## T.38 Negotiation Strategy

T.38/ECM/V.17 policy is resolved per call by the Postgres-backed fax policy
engine (`gofaxserver/faxpolicy.go`):

1. **Policy rules first** — manual and auto-learned rules from the
   `fax_policy_rules` table are resolved (pair > dst > src, manual > auto,
   off beats on). Rules can target softmodem and bridged (transcoded) calls
   independently (`applies_to`), so e.g. T.38 can be disabled for softmodem
   calls to a destination while bridged calls to the same destination still
   use T.38.
2. **Auto-learning** — softmodem-path failures (repeated negotiations, bad
   rows, T.38 refusals) escalate automatically: `t38_off` → `ecm_off` →
   `v17_off`; consecutive successes or expiry heal the rules (re-probing).
   A learned `t38_off` applies to both call types so a destination known not
   to support T.38 is never offered it (including far-end re-INVITEs).
3. **Upstream gateways only** — T.38 enabled only for calls to/from carriers; tenant/peer gateways always run G.711.
4. **Flip-flop probing** — when no rule decides T.38, the persisted per-pair
   state (`fax_pair_states`, separate for softmodem/bridge) alternates T.38
   on/off within the `pair_state_ttl` window (default 15m). Mainly relevant
   for bridged calls, which have no fax result telemetry.

Rules are managed via `GET/POST/PUT/DELETE /admin/fax-policies` (see
[ARCHITECTURE.md](ARCHITECTURE.md)) and the portal's "Fax Policies" admin view.

---

## Endpoint Resolution & Delivery Semantics

### Scope resolution: number shadows tenant (group-level, never merged)

`getEndpointsForNumber` (`gofaxserver/tenants.go:215`) resolves the endpoint set
for a destination number in exactly two steps:

1. If the **number** has any valid endpoints (`type=number`, priority ≠ 666) →
   use those, and **only** those. Tenant endpoints are not consulted, appended,
   or merged — the number scope shadows the tenant scope as a whole.
2. Only if the number has **zero** valid endpoints → fall back to the **tenant**
   endpoints (`type=tenant`, priority ≠ 666).
3. If neither scope yields anything → the Router falls back to the global
   upstream gateway group (priority 999).

**Practical consequence:** if a number has a `portal` endpoint for portal
delivery and the tenant has a `gateway` endpoint, inbound faxes to that number
are delivered to the portal only — the tenant's gateway is invisible for that
number. To deliver to **both**, assign both endpoints to the same scope
(typically the number).

### Delivery: parallel across endpoint types, failover within a type

The Queue (`gofaxserver/queue.go:processFax`) groups the resolved endpoint set
by `endpoint_type` and runs **each type in its own goroutine, concurrently** —
with independent retry loops and independent success/failure reporting. One
type failing does not block, delay, or fail another type.

Within a single type:

- Priority tiers are tried in ascending order (999 always last).
- Within a priority tier, endpoints are tried **sequentially as failover**:
  the first success stops the tier; if all endpoints in the tier fail, the
  next priority tier is tried.

**Implications:**

| Configuration | Behavior |
|---|---|
| `portal` + `gateway` endpoint on the same number | Both fire in parallel: portal gets its `/inbound` POST, the gateway gets an outbound transmission of the received TIFF (receive-and-forward). |
| Two `webhook` endpoints, same type + priority | Failover, **not** broadcast — only the first one that succeeds receives the fax. Same-type fan-out does not exist. |
| `gateway` endpoint with `bridge=true` | Inbound calls from an upstream gateway are bridged *before* `rxfax` runs — no TIFF is produced, so portal/webhook/email delivery is impossible for that call. Use `bridge=false` for receive-and-forward. |
| `priority=666` on a number endpoint | Filtered out of inbound delivery entirely; if it is the number's only endpoint, the tenant scope takes over (see `getEndpointsForBridge` for the outbound-bridge-source exception). |

**Example — receive to portal AND forward to a PBX gateway:**

```bash
# Portal delivery endpoint on the number
curl -X POST http://<FAX_SERVER>:8080/admin/endpoint \
  -H "Authorization: Basic ..." \
  -d '{"type": "number", "type_id": <TENANT_NUMBER_ID>,
       "endpoint_type": "portal", "endpoint": "<svc_username>", "priority": 0}'

# Gateway forwarding alias on the SAME number, pointing at the already
# provisioned gateway — no re-provisioning (see GATEWAYS.md → alias endpoints)
curl -X POST http://<FAX_SERVER>:8080/admin/gateway/pbx_<NAME>/endpoints \
  -H "Authorization: Basic ..." \
  -d '{"type_id": <TENANT_NUMBER_ID>, "priority": 0, "bridge": false}'
```

Because they are different `endpoint_type`s, priorities do not order them
relative to each other — they always run concurrently.

---

## Priority-Based Routing (within one endpoint type)

Endpoints of the same type support priority for failover:

```json
{
  "endpoint": "pbx_primary:192.168.1.10",
  "priority": 0
},
{
  "endpoint": "pbx_secondary:192.168.1.11",
  "priority": 1
}
```

Lower priority number = higher preference. If primary fails, secondary is tried.

---

## Number-Specific Endpoints

Endpoints can be assigned directly to a number (not just tenant-level). `type_id` is the `TenantNumber.ID` (DB primary key, **not** the phone-number string):

```bash
curl -X POST http://<FAX_SERVER>:8080/admin/endpoint \
  -H "Authorization: Basic ..." \
  -d '{
    "type": "number",
    "type_id": <TENANT_NUMBER_ID>,
    "endpoint_type": "gateway",
    "endpoint": "special_gw:<IP>",
    "priority": 0
  }'
```

Number-specific endpoints take precedence over tenant endpoints **as a group** — if the number has any valid (non-666) endpoints, the tenant's endpoints are ignored entirely for that number, not merged in. See [Endpoint Resolution & Delivery Semantics](#endpoint-resolution--delivery-semantics) above.

---

## Global Upstream Endpoints

Upstream carrier gateways shared by all tenants. Registered with `type=global, type_id=0` via the same `/admin/endpoint` API:

```bash
curl -X POST http://<FAX_SERVER>:8080/admin/endpoint \
  -H "Authorization: Basic ..." \
  -d '{
    "type": "global",
    "type_id": 0,
    "endpoint_type": "gateway",
    "endpoint": "upstream_carrier:198.51.100.10",
    "priority": 0
  }'
```

Global gateway endpoints are loaded into `Server.UpstreamFsGateways` and used as a fan-out fallback when no tenant/number endpoint matches. The Queue treats them as a single aggregated group with `isGlobalUpstreamGatewayGroup` detection — see `queue.go:64-76, 275-364`.

> **Why `endpoint` includes the IP even for upstream?** gofaxserver's `fsGatewayACL` matches inbound source IP against the `Endpoint` value, so the `xml_name:publicIP` format is required for inbound ACL to pass.

---

## Notification Configuration

The `notify` field on a tenant and on each tenant number specifies destinations for fax completion notifications. The field is parsed by `gofaxserver/notify.go:parseNotifyString` (split on commas → split on `->`).

### When Notifications Fire (Direction Semantics)

Notifications fire when a queued fax job **concludes (after all retries)**, regardless of direction:

- **Outbound transmissions** (e.g. `POST /fax/send`) resolve destinations from the **source side**: the *caller* number's `notify` **merged with** the *source tenant's* `notify` — both fire, deduplicated by `type->destination` (`notify.go:processNotifyDestinations`, src branch; `SrcTenantID` is stamped from the caller number in `router.go:routeFax`).
- **Inbound receptions** resolve from the **destination side**: the *callee* number's `notify` merged with the destination tenant's `notify`. **Failed receptions with at least one page transferred (partial faxes)** are routed like successful ones: endpoints receive the partial content (webhook/portal deliveries carry `call_partial`/`call_total_pages` metadata so consumers can flag them), the job stays marked **failed** (the reception leg is authoritative for the collapsed outcome), and failure types such as `email_full_failure` still fire. **Bridged calls** notify as *notify-only* jobs (no endpoint delivery). **Zero-page failed receptions** (e.g. the losing leg of a simultaneous-ring gateway pair, immediate hangups) are stored but never notified or delivered — they carry no usable content.
- Both sides receive notifications for the same job when both are known tenants/numbers (identical `type->destination` entries are deduplicated).

`email_report` is sent on job completion **whether the attempts succeeded or failed** — the attached report rows show per-attempt status. Only `email_full_failure` gates on failure.

### Notify Field Format

```
<type>-><destination>,<type>-><destination>
```

**Example:**
```
email_report->support@customer.com,webhook_form->https://n8n.example.com/webhook/123,email_full_failure->fax-failures@customer.com
```

### Supported Notification Types

| Type | Description | Content |
|------|-------------|---------|
| `email_report->` | Email with PDF report only | Fax result report (attempts, status, timestamps) |
| `email_full->` | Email with report + original fax | PDF report + original fax TIFF file attached |
| `email_full_failure->` | Like `email_full` but only on failure | Only sent when fax fails; original fax included |
| `webhook->` | HTTP POST with JSON payload | Base64-encoded PDF report + fax job data as JSON |
| `webhook_form->` | Multipart form POST | First page PDF attached to form data |
| `portal->` | HTTP POST to gofaxportal | Compact final-outcome JSON (see below) |

**Notes:**
- `email_report` sends a PDF report with attempt history but no fax attachment; it fires on completion in both directions (success or failure).
- `email_full` includes the actual fax TIFF file as an attachment (large).
- `email_full_failure` is like `email_full` but only triggers on failed faxes (`all_attempts_failed == true`). For inbound receptions the call outcome decides: a partial reception (≥1 page) that delivered successfully to endpoints still counts as failed, so `email_full_failure` fires with the partial fax attached.
- `webhook` sends a JSON POST with base64-encoded PDF report and fax job data.
- `webhook_form` sends a multipart form POST with the first page of the fax as a PDF attachment (useful for n8n workflows).
- `portal` sends a compact JSON status push to `portal.url + /portal/api/notify/<destination>`, where the destination is the portal org's service-account username (the portal manages this entry itself via its number assignments — see [PORTAL.md](PORTAL.md)). Carries no file data; requires `portal.url` (and `portal.api_key` when the portal has `inbound_api_key` set) in `config.json`.
- The legacy `email->` type is treated as an alias for `email_report`. Other unknown types are logged (Warn) and dropped — only the documented types above are dispatched.
- **Bridged calls** (fax passthrough via a `bridge` endpoint) never produce a local fax file or real fax status, so *all* notify destinations are suppressed for them — the call outcome is still stored and tracked, but nothing is dispatched. `webhook_form` additionally skips gracefully whenever no first-page PDF exists (e.g. preview generation failed).
- Every dispatch (sent, failed, or skipped — e.g. an `email_full_failure` suppressed because an attempt succeeded) is persisted as a `notify` row in `fax_job_results`, correlated by `job_uuid` and visible in the admin fax-results listing alongside the job's call legs. Notify rows never affect the job's outcome.

### Multiple Recipients

Multiple email addresses for the **same** notification type are separated by `;` — only valid for `email_*` types (the SMTP layer splits on `;` and `,`):

```
email_report->addr1@customer.com;addr2@customer.com
```

Multiple webhooks require separate `webhook->` entries, comma-separated.

### Tenant-Level Notifications

Applied to all numbers under a tenant, merged with any number-level `notify`:

```json
{
  "name": "Customer Name",
  "notify": "email_report->support@customer.com,webhook_form->https://n8n.example.com/webhook/123"
}
```

### Number-Level Notifications

Additional notifications for specific numbers (fired in addition to the tenant-level `notify`, not instead of it):

```bash
curl -X PUT http://<FAX_SERVER>:8080/admin/number/<ID> \
  -H "Authorization: Basic ..." \
  -d '{
    "tenant_id": <TENANT_ID>,
    "number": "5551234567",
    "name": "Main Fax",
    "header": "ACME Corp",
    "notify": "email_full_failure->fax-failures@acme.com"
  }'
```

### Notification Processing

Notifications are processed asynchronously after fax completion. Number-level and tenant-level `notify` are **merged** — both fire, and identical `type->destination` entries are deduplicated. Every resolution step is logged under the `NOTIFY.RESOLVE` log type, so a number/tenant producing zero destinations is always visible in the logs.

```go
// gofaxserver/notify.go:153-206
func (q *Queue) processNotifyDestinations(f *FaxJob) ([]NotifyDestination, error)
```

---

## Related Documentation

- [INSTALLATION.md](INSTALLATION.md) — Full installation guide
- [SETUP.md](SETUP.md) — Step-by-step setup procedure
- [ARCHITECTURE.md](ARCHITECTURE.md) — System architecture
- [API_REFERENCE.md](API_REFERENCE.md) — Full API documentation
- [GATEWAYS.md](GATEWAYS.md) — FreeSWITCH gateway configuration
- [PORTAL.md](PORTAL.md) — Web portal (uses notify strings for user receipts)
- [PORTAL_API_REFERENCE.md](PORTAL_API_REFERENCE.md) — Portal API and gofaxserver callback contracts
