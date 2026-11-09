# Portal API Reference

Complete HTTP surface registered by `portal/internal/api/server.go:BuildApp`.
For architecture, operational workflows, and routing behavior, start with
[PORTAL.md](PORTAL.md). For the backend endpoints proxied here, see
[API_REFERENCE.md](API_REFERENCE.md).

## Conventions and access control

Portal paths below are relative to **`/portal/api`**. Admin paths in the admin
section are relative to **`/portal/api/admin`**. A trailing `/` is shown where
the route registration uses it.

| Code | Access |
|---|---|
| **P** | Public; no session or CSRF check |
| **MFA** | Public, but requires a valid 10-minute pending-auth token created after password verification |
| **A** | Active portal session of either role; POST/PUT/PATCH/DELETE require `X-CSRF-Token` |
| **U** | **A** plus `role=user`, an active linked org, and confirmed TOTP enrollment when required by that org |
| **D** | **A** plus `role=admin`; all admin mutations require CSRF |
| **CB** | gofaxserver callback outside session/CSRF middleware; `{svc_username}` must identify an active org and a configured `inbound_api_key` must match `X-API-Key` |

The session cookie is `gofaxportal_session`, with `Path=/portal`, `HttpOnly`,
`SameSite=Lax`, configurable `Secure`, and a 24-hour sliding server-side
lifetime. Login and `GET /auth/me` return the session's `csrf_token`.

Common behavior:

- Errors are normally JSON `{"error":"..."}`.
- Local JSON validation failures are 400, missing local objects 404, and local
  DB/crypto failures 500 unless noted otherwise.
- Most admin upstream failures become 502, including upstream 4xx responses.
  Explicit exceptions are noted below.
- Successful responses are 200 unless another status is shown.
- Unknown `/portal/api/*` paths return 404 `{"error":"not found"}`, never the
  SPA shell.

`Me` means `{id,username,email,role,org_id,totp_enabled,csrf_token,org_name?,numbers?}`.
For org users, `numbers` contains active assigned
`{id,number,name,header}` rows.

## Public, login, TOTP, health, and branding

| Method/path | Access | Request and success | Important behavior |
|---|---|---|---|
| `POST /auth/login` | P | JSON `{username,password}` → `Me` plus session cookie, or `{mfa:"totp_required",mfa_token}` / `{mfa:"enroll_required",mfa_token}` without a session | 400 missing fields; 401 bad credentials; 403 inactive user/org; 429 IP+username rate limit |
| `POST /auth/totp/setup` | MFA | JSON `{mfa_token}` → `{secret,otpauth_url,qr_png}`; QR is a PNG data URL | 400 missing token; 401 invalid/expired token or wrong purpose; reuses an unconfirmed enrollment secret |
| `POST /auth/totp/verify` | MFA | JSON `{mfa_token,code}` → `Me` plus session cookie; enrollment also sets `totp_enabled=true` | 400 missing fields; 401 invalid/expired token or code; 429 IP+token limit. A valid code consumes the pending token |
| `GET /health` | P | → `{"status":"ok"}` | Static liveness only; does not test DB or gofaxserver |
| `GET /branding` | P | → `{name,accent_color,has_logo,has_favicon,v}` | Missing row/DB failure falls back to built-in branding |
| `GET /branding/logo` | P | → Stored image bytes with MIME, ETag, five-minute public cache, `nosniff` | 404 when no image is set |
| `GET /branding/favicon` | P | Same as logo | 404 when no image is set |

## gofaxserver callbacks

Callbacks use the active org identified by `{svc_username}` and do not consume
browser sessions or CSRF tokens. If `inbound_api_key` is empty, the key check is
disabled; use that mode only on a trusted loopback/network path.

### `POST /inbound/{svc_username}` — CB

Receives a flattened fax job plus base64 PDF. Important JSON fields are:

```json
{
  "uuid": "job-uuid",
  "call_uuid": "call-uuid",
  "cidnum": "caller",
  "cidname": "caller-name",
  "number": "callee",
  "npages": 3,
  "ts": "2026-01-02T03:04:05Z",
  "file_data": "base64-pdf",
  "call_success": true,
  "call_partial": false,
  "call_total_pages": 3,
  "call_hangup_cause": "NORMAL_CLEARING",
  "call_result_text": "OK"
}
```

`X-File-SHA256` and `X-File-Bytes` can carry plaintext integrity metadata.
Responses and behavior:

- **201** `{ok:true,id}` after encrypted storage.
- **200** `{ok:true,duplicate:true}` for the same `(org_id,uuid)`.
- 401 for a bad configured API key; 404 for an unknown/inactive service account.
- 413 for an oversized body/decoded PDF; 422 for malformed JSON, base64, or
  checksum; 500 for storage failures.
- An unmatched callee is stored with `number_id=null` for admin metadata.
- Upstream retries 5xx/408/429; other 4xx responses fail fast.

### `POST /notify/{svc_username}` — CB

Accepts `{uuid,success,all_attempts_failed,attempts,transferred_pages,total_pages,result_text,hangup_cause,caller_id_number,callee_number,start_ts,end_ts}`.
No file data is included.

- **200** `{ok:true,status}` after updating a nonterminal matching job.
- `{ok:true,ignored:true}` for an unknown job UUID.
- `{ok:true,duplicate:true}` when the job is already terminal.
- Success/failure sets terminal state and completion time; a nonterminal
  in-progress notification sets `sending`. Late callbacks never regress a
  terminal job.
- 401/404 callback auth behavior matches inbound; 422 indicates an invalid or
  missing UUID; 500 indicates a lookup/update failure.

## Authenticated common routes

| Method/path | Access | Success and behavior |
|---|---|---|
| `POST /auth/logout` | A + CSRF | `{ok:true}`; destroys the current session and expires the cookie |
| `GET /auth/me` | A | `Me`, including the current CSRF token |

## Org-user realm

All routes in this section require **U**. Admins receive 403 from this realm.

`FaxJob` responses contain
`{id,job_uuid,org_id,user_id,caller_number,callee_number,original_filename,status,pages,total_pages,attempts,result_text,last_error,submitted_at,completed_at,created_at,updated_at}`.
`InboxItem` contains inbound metadata plus `{number,number_name}`; sealed file
bytes and stored SHA-256 are not serialized.

| Method/path | Request/query | Success and important behavior |
|---|---|---|
| `GET /me/numbers` | — | Active assigned `{id,number,name,header}[]` |
| `GET /faxes` | Optional exact `status`; `limit=50`, max 200; `offset=0` | Own `FaxJob[]`, newest submitted first; no total envelope |
| `GET /faxes/{id:uint}` | Local job ID | Own `FaxJob`; 404 for missing or another user's job |
| `POST /faxes` | Multipart `caller_number`, `callee_number`, and either `prepared_id` or raw `file`; raw accepts PDF/TIF/TIFF | **201** stored queued `FaxJob`. 403 for unassigned caller/no numbers/inactive org; 410 for unknown/expired/non-owned prepared ID; 413 size; 429 send limit. Calls upstream `POST /fax/send` with org service credentials and `source=portal`; upstream 4xx is preserved |
| `POST /faxes/prepare` | Multipart `file`; optional `fit_mode=constrain/fill/stretch`, `cover_enabled`, `cover_to`, `cover_from`, `cover_subject`, `cover_comments`. PDF, TIFF, PNG, JPEG, DOCX, DOC | **201** `{id,filename,pages,cover,fit_mode,previews,expires_at}` with relative preview URLs. 404 if conversion disabled; 400 validation; 413 size/page cap; 429 prepare limit. Conversion/storage are portal-local |
| `GET /faxes/prepare/{id}/preview/{page:int}` | Prepared ID and 1-based page | PNG with `Cache-Control:no-store`; 400 out-of-range page; 404 missing preview; 410 unknown/expired/non-owned prepared ID |
| `DELETE /faxes/prepare/{id}` | Prepared ID | **204** empty; deletes owned document and previews; 410 unknown/expired/non-owned ID |
| `GET /inbox` | `limit=50`, max 200; `offset=0` | `InboxItem[]`, newest received first; only same-org faxes on currently assigned numbers; no total envelope |
| `GET /inbox/{id:uint}` | Inbound fax ID | `InboxItem`; 404 for wrong org, unassigned number, or unmatched `number_id` |
| `GET /inbox/{id:uint}/file` | Inbound fax ID | Decrypted PDF after visibility and integrity checks, inline `fax-{id}.pdf`, `nosniff`. **This is the only received-fax content route** |

If upstream accepted a send but the portal's local job insert failed, the send
route returns 500 with `job_uuid` so the accepted upstream job remains
traceable.

## Admin routes

Every route below requires **D**. `scope_source="portal"` on scoped backend
objects translates portal org/number IDs to gofaxserver IDs. Empty or
`"direct"` treats IDs as upstream IDs; global scope forces `type_id=0`.
Complex gateway/template and fax telemetry schemas are defined by gofaxserver,
not duplicated into portal storage.

### Portal users

These are portal-local login accounts, not gofaxserver `tenant_users`.
`UserRow` includes
`{id,username,email,role,org_id,org_name?,active,email_notify,totp_enabled,assigned_number_ids}`.

| Method/path | Request | Success and important behavior |
|---|---|---|
| `GET /users` | Optional `org_id` | `UserRow[]`, username sorted |
| `POST /users` | JSON `{username,email,password,role,org_id,email_notify}`; role defaults `user`, notifications true | **201** `UserRow`; 400 bad role/missing fields/user without org; 404 org; 409 duplicate/create failure. No upstream user is created |
| `PUT /users/{id:uint}` | Partial `{email,active,email_notify}` | Sparse update response; call `GET /users` for current org name, TOTP, and assignment state. Deactivation revokes sessions. Notify-relevant changes re-push each affected upstream number and roll back locally on 502 |
| `POST /users/{id:uint}/password` | JSON `{password}` | `{ok:true}` and revokes all user sessions; 400 if shorter than 10 characters |
| `POST /users/{id:uint}/totp/reset` | — | `{ok:true}`; clears secret/enrollment and revokes sessions/pending MFA tokens; idempotent if already unset |
| `DELETE /users/{id:uint}` | — | `{ok:true}`; deletes assignments, resyncs notify, revokes sessions; 400 self-deletion; 502 notify failure rolls back deletion |

### Organizations

`Org` JSON includes
`{id,name,gofax_tenant_id,svc_username,tenant_notify,totp_required,retention_days,active,created_at,updated_at}`.
Sealed service passwords are never returned.

| Method/path | Request/query | Success and important behavior |
|---|---|---|
| `GET /orgs/` | — | `Org[]` plus `user_count`, `number_count`, name sorted |
| `POST /orgs/` | JSON `{name}` | **201** `Org`. Creates a new upstream tenant and service user, verifies service auth, then seals/stores credentials. Later failures trigger best-effort tenant cleanup |
| `PUT /orgs/{id:uint}` | Partial `{name,active,tenant_notify,totp_required,retention_days}` | Updated `Org`; name/tenant notify call `PUT /admin/tenant/{gofax_tenant_id}`. Retention must be 0 or 1–3650 |
| `DELETE /orgs/{id:uint}` | Optional `purge=true` | Without purge, deactivated `Org`. With purge, `{purged:true}` after best-effort upstream deletion, local number/inbound/assignment deletion, user deactivation/session revocation, and org deletion. Endpoint/number deletion errors are ignored; only the final tenant-deletion error is recorded in audit detail, and it does not prevent the success response |
| `GET /orgs/{id:uint}/reconcile` | — | `{org_id,tenant_exists,tenant_notify_drift,svc_account_ok,svc_auth_ok,missing_upstream_numbers,missing_local_numbers,number_field_drift}`; read-only upstream comparison |
| `POST /orgs/{id:uint}/credentials/rotate` | — | `{ok:true,recreated_upstream_user}`; rotates password/API key, recreates a missing service user, verifies before local storage; secrets are not returned |
| `POST /orgs/{id:uint}/notify/resync` | — | `{results:[{number,notify,ok,error?}],failures}`; **502 with the same envelope** if any upstream number update fails |

Derived number notify combines active assigned users' `email_report`, always
present `portal->{svc_username}`, and normalized custom segments.

### Portal numbers and assignments

| Method/path | Request/query | Success and important behavior |
|---|---|---|
| `GET /numbers/` | Optional `org_id` | Local `Number[]` plus `org_name`, `assigned_count` |
| `POST /numbers/` | JSON `{org_id,number,name,header,inbound_enabled?,custom_notify}`; inbound defaults true | **201** local mirror after upstream `POST /admin/number`; if inbound, also creates a `portal` endpoint. 409 if the number already exists in the local portal mirror; upstream-only duplicates/add failures use the general 502 behavior |
| `PUT /numbers/{id:uint}` | Partial `{name,header,active,inbound_enabled,custom_notify}` | Updated `Number`; updates the upstream number and creates/removes its portal endpoint as needed |
| `DELETE /numbers/{id:uint}` | — | `{ok:true}` after best-effort portal-endpoint removal, successful upstream `DELETE /admin/number?number=...&tenant_id=...`, then local assignment/mirror removal. A 502 can leave the local number present after its inbound endpoint was removed; org reconciliation does not inspect that endpoint. If retaining the number, resolve the upstream failure and restore the endpoint explicitly (for example, toggle Inbox off/on) |
| `GET /numbers/{id:uint}/assignments` | — | `{user_ids:[...]}`; no number-existence check, normally empty for an unknown ID |
| `PUT /numbers/{id:uint}/assignments` | JSON `{user_ids:[...]}`; required, may be empty | `{number_id,user_ids,notify}`. Inactive, wrong-org, non-user, and unknown IDs are silently filtered. Upstream notify failure rolls back the local transaction |

### Endpoints

Endpoint fields are `{id,type,type_id,endpoint_type,endpoint,priority,bridge}`.
`endpoint` meaning depends on `endpoint_type`; see
[TENANTS.md](TENANTS.md#data-models).

| Method/path | Request/query | Success and upstream |
|---|---|---|
| `GET /endpoints/` | Optional upstream `type`, `type_id` | `Endpoint[]` from `GET /admin/endpoints` |
| `POST /endpoints/` | Endpoint plus `scope_source`; type tenant/number/global, kind gateway/webhook/email/portal | **201** created endpoint through `POST /admin/endpoint` after scope translation |
| `PUT /endpoints/{id:uint}` | Same body; path overrides ID | Submitted endpoint through `PUT /admin/endpoint/{id}`. Upstream 4xx other than 401/403 is preserved; 404 reports a stale endpoint |
| `DELETE /endpoints/{id:uint}` | `confirm=true` required only for a global endpoint | `{ok:true}` through `DELETE /admin/endpoint/{id}` |

### Gateway templates

Template fields include `{id,name,description,body,variables,created_at,updated_at}`.
`body` is upstream Go-template/XML and `variables` drives provisioning forms.
See [GATEWAYS.md](GATEWAYS.md).

| Method/path | Request | Success and upstream |
|---|---|---|
| `GET /gateway-templates/` | — | `GatewayTemplate[]` from `GET /admin/gateway/templates` |
| `POST /gateway-templates/` | `GatewayTemplate` JSON | **201** through `POST /admin/gateway/templates` |
| `PUT /gateway-templates/{id:uint}` | `GatewayTemplate`; path overrides ID | Submitted template through `PUT /admin/gateway/templates/{id}` |
| `DELETE /gateway-templates/{id:uint}` | — | `{ok:true}` through `DELETE /admin/gateway/templates/{id}` |

### Gateways

`GatewaySpec` includes
`{name,template_id,params,type,type_id,priority,bridge,endpoint_ip}` plus
portal-only `scope_source`. Required `params` keys depend on the selected
template. Overview is `{gateways:[...],unmanaged:[...]}` with config, file,
live-state, disk, and alias information.

| Method/path | Request/query | Success and upstream |
|---|---|---|
| `GET /gateways/` | — | `GatewayOverview` from `GET /admin/gateways` |
| `POST /gateways/` | `GatewaySpec` plus `scope_source` | **201** `GatewayStatus` through `POST /admin/gateway` after scope translation |
| `POST /gateways/adopt` | JSON `{file}` | **201** `GatewayStatus` through `POST /admin/gateways/adopt` |
| `POST /gateways/from-endpoint` | JSON `{endpoint_id,template_id,params}` | **201** `GatewayStatus` through `POST /admin/gateways/from-endpoint` |
| `DELETE /gateways/unmanaged/{name}` | **`confirm=true` required** | `{ok:true}` through matching upstream DELETE |
| `POST /gateways/{name}/endpoints` | JSON `{type_id,priority,bridge,scope_source}`; number scope only | **201** alias `Endpoint` through `POST /admin/gateway/{name}/endpoints` |
| `POST /gateways/{name}/repair` | — | `GatewayStatus` through `POST /admin/gateway/{name}/repair` |
| `PUT /gateways/{name}` | `GatewaySpec` plus `scope_source`; omitted scope fields preserved upstream | `GatewayStatus` through `PUT /admin/gateway/{name}` |
| `DELETE /gateways/{name}` | **`confirm=true` required** | `{ok:true}` through `DELETE /admin/gateway/{name}` |

### FreeSWITCH and security

| Method/path | Request/query | Success and upstream |
|---|---|---|
| `POST /freeswitch/rescan` | — | `{ok:true}` through `POST /admin/freeswitch/rescan` |
| `POST /freeswitch/profile/restart` | **`confirm=true` required** | `{ok:true}` through matching upstream route; confirmation is required because active calls may drop |
| `GET /security/status` | — | `SecurityMetrics` through `GET /admin/security/status` |
| `GET /security/blocked-ips` | Presence of `all` requests full history | `BlockedIP[]`; active only by default, through `GET /admin/security/blocked-ips` |
| `POST /security/blocked-ips` | JSON `{ip,reason,duration}`; reason/duration optional | `{ok:true}` through `POST /admin/security/blocked-ips`; empty duration denotes a permanent upstream ban |
| `DELETE /security/blocked-ips/{ip}` | Path IP | `{ok:true}` through `DELETE /admin/security/blocked-ips/{ip}` |

### Upstream pickers and direct tenants

These routes have no portal DB mirror. The tenant list includes all upstream
tenants, including those claimed by portal orgs. Mutating a portal-owned tenant
through these routes does not update portal mirrors and can create drift.

Shared DTOs:

- `Tenant`: `{id,name,notify,numbers}`.
- `TenantNumber`: `{id,tenant_id,number,name,header,notify}`.
- `TenantUser`: `{id,tenant_id,username,api_key}`.

| Method/path | Request/query | Success and upstream |
|---|---|---|
| `GET /upstream/tenants` | — | `Tenant[]` from `GET /admin/tenants` |
| `GET /upstream/numbers` | Optional `tenant_id` | `TenantNumber[]` from `GET /admin/numbers[?tenant_id=...]` |
| `GET /tenants/` | — | Same as upstream tenant picker |
| `POST /tenants/` | JSON `{name,notify}` | **201** `Tenant` through `POST /admin/tenant` |
| `PUT /tenants/{id:uint}` | JSON `{name,notify}` | `{ok:true}` through `PUT /admin/tenant/{id}` |
| `DELETE /tenants/{id:uint}` | **`confirm=true` required** | `{ok:true}` through `DELETE /admin/tenant/{id}` |
| `GET /tenants/{id:uint}/users` | Tenant ID | `TenantUser[]`, including API keys, through `GET /admin/users?tenant_id={id}` |
| `POST /tenants/{id:uint}/users` | JSON `{username,password?,api_key?}`; empty values generated | **201** `{user,password,api_key,generated}`. Plaintext password is returned once; `generated` refers to password generation |
| `PUT /tenant-users/{id:uint}` | JSON `{tenant_id,username,password,api_key}`; empty password keeps existing | `{ok:true}` through `PUT /admin/user/{id}`. Empty API key triggers a best-effort current-value lookup to avoid clearing it |
| `DELETE /tenant-users/{id:uint}` | — | `{ok:true}` through `DELETE /admin/user/{id}` |
| `POST /tenants/{id:uint}/numbers` | JSON `{number,name,header,notify}` | **201** `TenantNumber` through `POST /admin/number`; sanitization retains digits and `+`, then requires at least seven characters |
| `PUT /tenant-numbers/{id:uint}` | JSON `{tenant_id,number,name,header,notify}` | `{ok:true}` through `PUT /admin/number/{id}` |
| `DELETE /tenant-numbers/{id:uint}` | Required `tenant_id`, `number`, and **`confirm=true`** | `{ok:true}` through `DELETE /admin/number?number=...&tenant_id=...` |

### Dialplan

`DialplanRule` is `{id,position,pattern,replacement,enabled,description}`.
See [ARCHITECTURE.md](ARCHITECTURE.md#configuration) for source modes.

| Method/path | Request | Success and upstream |
|---|---|---|
| `GET /dialplan/` | — | `{source,rules:[DialplanRule...]}` through `GET /admin/dialplan` |
| `POST /dialplan/rules` | `DialplanRule` JSON | **201** created rule through `POST /admin/dialplan/rules`; upstream validates regex |
| `PUT /dialplan/rules/{id:uint}` | `DialplanRule`; path overrides ID | Submitted rule through `PUT /admin/dialplan/rules/{id}` |
| `DELETE /dialplan/rules/{id:uint}` | — | `{ok:true}` through `DELETE /admin/dialplan/rules/{id}` |
| `POST /dialplan/rules/reorder` | JSON array such as `[{"id":1,"position":0}]` | `{ok:true}` through `POST /admin/dialplan/rules/reorder` |

### Fax policies and pair states

`FaxPolicyRule` includes scope/source/destination/effect/call-type/origin,
enable/expiry, optional variable override, learning counters, notes, and
timestamps. See [TENANTS.md](TENANTS.md#t38-negotiation-strategy).

| Method/path | Request/query | Success and upstream |
|---|---|---|
| `GET /fax-policies/` | Optional `number`, `origin` | `{rules:[FaxPolicyRule...]}` through `GET /admin/fax-policies` |
| `POST /fax-policies/` | `FaxPolicyRule` JSON | **201** created rule through `POST /admin/fax-policies` |
| `PUT /fax-policies/{id:uint}` | `FaxPolicyRule`; path overrides ID | Submitted rule through `PUT /admin/fax-policies/{id}` |
| `DELETE /fax-policies/{id:uint}` | — | `{ok:true}` through `DELETE /admin/fax-policies/{id}` |
| `POST /fax-policies/{id:uint}/expire` | — | `{ok:true}` through `POST /admin/fax-policies/{id}/expire` |
| `GET /fax-policies/resolve` | `src`, `dst`, optional `type` of `softmodem` or `bridge` (default `softmodem`) | `{policy,applied_rules}` through `GET /admin/fax-policies/resolve` |
| `GET /fax-policies/pair-states` | Optional `number` | `{pair_states:[...]}` through `GET /admin/fax-policies/pair-states` |
| `DELETE /fax-policies/pair-states/{id:uint}` | — | `{ok:true}` through `DELETE /admin/fax-policies/pair-states/{id}` |

### Active faxes, jobs, results, inbound metadata, and audit

| Method/path | Request/query | Success and locality |
|---|---|---|
| `GET /faxes/active` | — | `{active,items}` from upstream `GET /admin/faxes`, enriched best-effort with source/destination tenant names |
| `GET /jobs` | Optional `org_id`, exact `status`; `limit=100`, max 500; `offset=0` | Local `FaxJob[]` plus `username`, `org_name`; no total envelope |
| `GET /jobs/{id:uint}/live` | Local job ID | `FaxStatusRow[]` through org service account `GET /fax/status?uuid={job_uuid}`; 404 local job; 502 upstream |
| `GET /fax-results` | Forwards `tenant_id,result_type,success,origin,number,job_uuid,from,to,limit,offset` | `{total,items}` grouped by UUID from `GET /admin/fax-results`, enriched with tenant and optional `portal_org`/`portal_user`. Upstream default limit 50/max 500; `origin=portal/non-portal`; times RFC3339 or `YYYY-MM-DD` |
| `GET /inbox` | Optional `org_id`, exact `uuid`, `number` substring across caller/callee; `limit=50`, max 200; `offset=0` | `{total,items:InboxItem[]}` from local metadata, including unmatched-number rows |
| `GET /inbox/{id:uint}/attempts` | Local inbound fax ID | Flat `FaxResultRow[]` from `GET /admin/fax-results?job_uuid={uuid}`; metadata only |
| `DELETE /inbox/{id:uint}` | — | `{ok:true}`; deletes stored inbound row/PDF and audits deletion. No server-side confirm parameter |
| `GET /audit` | Optional exact `action`; `limit=100`, max 500; `offset=0` | Local `AuditLog[]`, newest first; actor/action/target/detail/IP/time; no total envelope |

`result_type` values are `reception`, `bridge`, `transmission`, `delivery`,
`submission`, and `notify`. Fax-result `legs` and inbound attempts are decoded
into the portal's `fsclient.FaxResultRow` subset DTO, not the complete upstream
`FaxJobResult` representation. They expose call/job metadata, not stored
original documents or decrypted inbound PDFs.

### Branding administration

| Method/path | Request | Success and behavior |
|---|---|---|
| `PUT /branding` | Partial `{name,accent_color}`; name 1–80 chars, color `#rrggbb` or empty | Public branding descriptor `{name,accent_color,has_logo,has_favicon,v}` |
| `POST /branding/logo` | Multipart `file`, max 1 MiB; PNG/JPEG/GIF/WebP | `{ok:true,v}`; 400 missing/unsupported sniffed type; 413 too large. SVG is deliberately rejected |
| `DELETE /branding/logo` | — | `{ok:true}` |
| `POST /branding/favicon` | Multipart `file`, max 1 MiB; logo types plus ICO | `{ok:true,v}`; same validation pattern |
| `DELETE /branding/favicon` | — | `{ok:true}` |

## Destructive confirmation summary

`confirm=true` is required only for:

- `POST /admin/freeswitch/profile/restart`
- `DELETE /admin/tenants/{id}`
- `DELETE /admin/tenant-numbers/{id}` (also requires `tenant_id` and `number`)
- `DELETE /admin/endpoints/{id}` when deleting a global endpoint
- `DELETE /admin/gateways/unmanaged/{name}`
- `DELETE /admin/gateways/{name}`

Org destruction instead uses `DELETE /admin/orgs/{id}?purge=true`; ordinary org
DELETE only deactivates. Other DELETEs have no server-side confirmation flag,
although the SPA may prompt before calling them.

## Privacy boundary

Admin inbound APIs expose metadata, upstream attempts, and deletion only.
There is deliberately no `GET /admin/inbox/{id}/file`. Admins also fail the
user-realm middleware, so they cannot use the user content route. Unmatched
inbound faxes are visible as admin metadata but have no content-download path.
Prepared outbound documents and previews are similarly user-owned and
user-realm only.

## SPA and miscellaneous registrations

| Registration | Behavior |
|---|---|
| `GET /` | Redirects to `/portal` |
| `HandleDir /portal` | Serves the embedded SPA/static distribution with `index.html` fallback; explicit API routes win |
| API catch-all | GET/POST/PUT/PATCH/DELETE on unmatched `/portal/api/*` returns JSON 404 |
| Global 500 handler | Emits `{"error":"internal server error"}` when invoked |

## Related documentation

- [PORTAL.md](PORTAL.md) — Portal architecture, identity model, operations, and security
- [PORTAL_USAGE.md](PORTAL_USAGE.md) — Organization onboarding and daily portal usage
- [DIRECT_TENANTS.md](DIRECT_TENANTS.md) — Direct-integration tenant and gateway usage
- [API_REFERENCE.md](API_REFERENCE.md) — Core gofaxserver HTTP API
- [TENANTS.md](TENANTS.md) — Tenant, number, endpoint, and notification semantics
- [GATEWAYS.md](GATEWAYS.md) — Gateway templates and provisioning schemas
