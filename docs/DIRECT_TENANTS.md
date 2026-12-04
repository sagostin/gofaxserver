# Direct-Integration Tenant Guide: API Users, Gateways, and Endpoints

This guide is for customers whose **external systems use gofaxserver directly**
instead of using portal organization accounts. It covers the UI-first workflow
for creating a direct tenant, issuing API credentials, adding numbers, and
connecting PBX/carrier gateways and delivery endpoints.

“Direct” or “non-portal” describes the customer's runtime access model. A global
admin can still perform all provisioning through the portal's admin UI.

For human browser users, assigned caller IDs, and an encrypted portal inbox, use
[PORTAL_USAGE.md](PORTAL_USAGE.md) instead.

## 1. What a direct tenant is for

Use a direct tenant when an MFP, script, fax server, PBX-adjacent application,
or other integration needs to:

- Submit faxes to gofaxserver with tenant-user Basic Auth.
- Query job status with the same machine credentials.
- Send and receive through PBX or carrier gateways.
- Deliver received faxes to gateway or webhook endpoints.
- Use existing/imported gofaxserver tenants without creating portal users.

A direct tenant does **not** gain:

- A portal organization or browser login.
- Portal org users, sessions, CSRF, or org-enforced TOTP.
- A portal inbox or per-user number assignments.
- A generated portal `svc_*` service account.

Direct tenants and portal orgs share the same gofaxserver router, queue,
gateways, and result history.

## 2. How the pieces fit together

```text
Global admin
     │ portal admin UI: Tenants / Gateways / Endpoints
     ▼
gofaxserver configuration
     │ tenants + tenant users + numbers + endpoints
     │
     ├───────────────► FreeSWITCH gateways ◄──► PBX / carrier
     │
     ├───────────────► Webhook delivery endpoints
     │
     ▼
External application ── Basic tenant-user credentials ──► /fax/send, /fax/status
```

| Component | Purpose |
|---|---|
| **Tenant** | Customer boundary for numbers, API users, routing, and results |
| **Tenant user** | Machine username/password used by the external application |
| **Tenant number** | Number owned by the tenant; used for caller-ID validation and destination routing |
| **FreeSWITCH gateway** | SIP connection to a customer PBX or upstream carrier |
| **Endpoint** | gofaxserver routing row connecting a tenant, number, or global scope to a destination |
| **Gateway alias** | Number-scoped endpoint that reuses an already-provisioned gateway |
| **Notify rule** | Completion-notification destination, separate from the routing endpoint |
| **Direct scope source** | Tells the portal that the selected ID is a gofaxserver tenant/number ID, not a portal org ID |

A FreeSWITCH gateway and a gofaxserver endpoint are related but not identical.
The gateway handles SIP connectivity; the endpoint tells gofaxserver when and
how to route jobs to that gateway. Automated provisioning creates both.

## 3. Prerequisites

Before onboarding, confirm:

- gofaxserver, FreeSWITCH, and the admin portal are running.
- You have a global portal admin login.
- The customer tenant name, API username, and fax numbers are known.
- The PBX/carrier realm (IP or hostname), source IP, and registration details
  are known where applicable.
- The required upstream carrier route exists for outbound calls.
- Number normalization matches the active dialplan.
- SMTP or webhook receivers are configured if required.

For automated gateway provisioning, also confirm:

- gofaxserver has `freeswitch.gateway_config_dir` set.
- FreeSWITCH includes that directory from the Sofia `fax` profile.
- gofaxserver and FreeSWITCH can read the directory at the same path, and
  gofaxserver can write rendered files.

| Deployment | Shared gateway directory |
|---|---|
| Path A, all containers | `<repo>/volumes/gateways` |
| Path B, FreeSWITCH on host | `/etc/freeswitch/gateways` |

If automated provisioning is unavailable, follow the manual XML alternative in
[GATEWAYS.md](GATEWAYS.md#creating-a-new-gateway), then create the endpoint as
shown below.

## 4. Create the direct tenant

1. Open **Admin → Tenants**.
2. Enter a descriptive **Name**, such as `Acme PBX`.
3. Optionally enter tenant-level **Notify** rules. These can also be added or
   edited later.
4. Select **Create tenant**.
5. Note the gofaxserver **tenant ID** in the table. Direct gateway and endpoint
   scopes use this ID.

The portal proxies these changes directly to gofaxserver. It does not create a
portal org, local user mirror, or portal inbox.

A tenant marked **portal org** belongs to a portal organization. Avoid editing
its service account or portal-managed fields through the direct-tenant flow;
that can create drift.

## 5. Create external API credentials

Open **Admin → Tenants → Manage → Auth Users** for the direct tenant.

| Field | Purpose |
|---|---|
| **Username** | Machine identity included in the external system's Basic Auth credentials |
| **Password** | Password for `/fax/send`, `/fax/status`, and `/tenant/user/authenticate`; leave blank to generate a random value |
| **API key** | Additional tenant-user credential field stored and displayed by gofaxserver; leave blank to generate one |

Select **Add user**, then immediately save the returned credentials.
The plaintext password is returned only in the creation response. Reset it if
it was not recorded. API keys remain visible in the direct-tenant admin UI.

**Important:** the current `/fax/*` middleware authenticates with the tenant
**username and password**. The `tenant_users.api_key` field is not an accepted
alternative password or bearer token for those routes.

These credentials are independent of portal user accounts and do not use a
portal session, CSRF token, or TOTP challenge.

## 6. Add tenant numbers

Open the tenant's number management area and add each number.

| Field | Purpose |
|---|---|
| **Number** | Caller ID and/or inbound DID. Use the active dialplan's normalized form |
| **Name** | Friendly name and caller-ID name used by gofaxserver |
| **Header** | Fax header printed on transmitted pages |
| **Notify** | Optional number-level completion-notification destinations |

The external application can submit with `caller_number` only when that exact
number belongs to the authenticated user's tenant. gofaxserver performs this
check independently of the admin UI.

Number-level notify rules are **merged with** tenant-level rules and
deduplicated by `type->destination`; they do not replace the tenant rules.

## 7. Provision a PBX or carrier gateway

Open **Admin → Configure → Gateways** and complete the provisioning form.

### Gateway settings

| Setting | Purpose |
|---|---|
| **Template** | Select `pbx` for a customer PBX or `sbc` for an upstream carrier/SBC |
| **Name** | Gateway/XML identifier. Letters, digits, and underscores are allowed; use a consistent name such as `pbx_acme` |
| **Realm** | PBX or carrier IP address/hostname used by FreeSWITCH |
| **Register and credentials** | Enable and supply username/password only when the peer requires SIP registration |
| **Endpoint IP** | Optional ACL address override. If empty, provisioning uses the realm as the endpoint's IP/hostname portion |
| **Scope source** | Select **direct** for a direct tenant |
| **Scope** | Choose tenant-wide, number-specific, or global routing |
| **Type ID/target** | Select the direct tenant or tenant number. Global scope uses ID `0` |
| **Priority** | Lower values are preferred within the same endpoint type |
| **Bridge** | Enables T.38/G.711 transcoding behavior for the linked endpoint |

Submit the form to provision. gofaxserver then:

1. Renders the selected template with the supplied parameters.
2. Writes the gateway XML into `gateway_config_dir`.
3. Runs `reloadxml` and `sofia profile fax rescan`.
4. Creates and links the managed gofaxserver endpoint.
5. Displays live gateway state and registration information where available.

The resulting gateway endpoint value is normally
`<gateway-name>:<realm-or-endpoint_ip>`. The portion after the colon is used by
the inbound source-IP ACL.

### Tenant versus global gateway scope

- Use **tenant** when the gateway serves every number for that customer, unless
  a number has its own endpoints.
- Use **number** when only one DID should use the route. Number aliases are
  usually the easiest way to reuse an existing gateway.
- Use **global** for an upstream carrier shared as a fallback across tenants.
  Global scope has `type_id=0`; it is not a substitute for assigning a customer
  PBX to that customer.

### Managed endpoints

An endpoint created by gateway provisioning is managed through the gateway
workflow. Use **Gateways → Edit/update** for realm or provisioning changes;
do not try to edit or delete the linked endpoint as a manual endpoint.

If a managed XML file disappears, use **Re-render** (the repair action). XML
files found without a DB record appear as unmanaged and can be adopted or
deleted explicitly. See
[GATEWAYS.md](GATEWAYS.md#sync-between-the-database-and-disk).

## 8. Add endpoints and number aliases

Open **Admin → Configure → Endpoints** for additional routing rows, or use
**Gateways → Assign to number…** to alias an existing gateway to a number.

### Endpoint fields

| Field | Purpose |
|---|---|
| **Scope source** | Select **direct** so IDs refer to gofaxserver tenant/number rows |
| **Type** | `tenant`, `number`, or `global` scope |
| **Type ID/target** | Tenant ID, tenant-number database ID, or `0` for global. The UI resolves the appropriate target |
| **Endpoint type** | `gateway`, `webhook`, `email`, or `portal` |
| **Endpoint** | Gateway `name:IP-or-hostname`, webhook URL, or `;`/`,`-separated email addresses |
| **Priority** | Preference/failover order, compared ACROSS endpoint types (lower = preferred) |
| **Bridge** | Whether this gateway endpoint uses bridge/transcoding behavior |

`endpoint_type=email` delivers the fax by email (results report PDF **plus** the
full fax PDF) as a first-class delivery endpoint. Because priorities are
compared across endpoint types, an email endpoint can act as a failover step:

| Endpoints | Behaviour |
|---|---|
| `gateway@0`, `gateway@1`, `email@2` | Email fires only after both gateways rejected |
| `email@0`, `email@1` | Primary, then secondary on failure |
| `email@0`, `email@0` | Both fire |

Every endpoint at a priority level is attempted; the ladder escalates only when
the whole level failed. Email endpoint delivery is deliberately single-attempt
(no retry) — SMTP cannot distinguish a pre-`DATA` connection failure from a
post-`DATA` timeout, so retrying risks sending a duplicate fax.

Each attempt is recorded as a `delivery` leg with `endpoint_type=email` and the
endpoint's ID, so it appears in the portal job trace alongside call legs.

Notify rules (`email_report`, `email_full`, `email_full_failure`) remain the
"always notify at the end" mechanism and are independent of email endpoints.

### Endpoint-first: create the endpoint, then provision it from Gateways

Use this workflow when the routing endpoint already exists, or when you prefer
to define its scope and priority before creating the FreeSWITCH gateway. It is
especially useful for imported databases, manually created endpoints, and
endpoints retained after an earlier gateway deprovision.

1. Open **Admin → Configure → Endpoints** and create the routing row with:
   - **Scope source = direct**.
   - The intended tenant or number target.
   - **Endpoint type = gateway**.
   - An endpoint value such as `pbx_acme:192.0.2.20`. The prefix becomes the
     gateway name and the address supplies the default realm/ACL address.
   - The desired priority and bridge setting.
2. Save the endpoint. At this point the routing row exists, but there is no
   managing `GatewayConfig`: this action alone does not render gateway XML or
   load a new FreeSWITCH gateway.
3. Open **Admin → Configure → Gateways** and find the row under **Unmanaged
   gateway endpoints**. Aliases and endpoints already managed by a gateway are
   not listed as candidates.
4. Select **Provision…** for that endpoint.
5. Choose the PBX or SBC template and review its parameters. The realm defaults
   from the existing endpoint's address; add registration credentials or other
   template-specific values as required.
6. Submit the form. gofaxserver renders and loads the XML, then links the
   **existing** endpoint to the new managed gateway. It does not create a
   second routing endpoint; the existing scope, priority, and bridge settings
   remain attached to that row.

The three provisioning directions are therefore:

| Workflow | Starting point | Result |
|---|---|---|
| **Gateway-first** | **Configure → Gateways → provision form** | Creates both the gateway and a new linked endpoint |
| **Endpoint-first** | **Configure → Endpoints**, then **Gateways → Provision…** | Creates the gateway and links it to the existing endpoint |
| **Number alias** | Existing managed gateway, then **Assign to number…** | Adds another number-scoped endpoint that reuses the gateway |

If the XML already exists on disk but the endpoint does not, use the unmanaged
file **Adopt** workflow instead, then create or link the routing endpoint
separately.

A gateway alias is number-scoped only. It reuses the provisioned gateway's XML,
ACL entry, and dial target without creating another gateway. Alias endpoints
can be removed or adjusted separately, while their gateway-derived value
tracks gateway updates.

### Endpoint scope and delivery rules

1. If a number has any valid number-scoped endpoints, those endpoints shadow
   the tenant-scoped endpoints as a group.
2. If the number has no valid number-scoped endpoints, tenant endpoints apply.
3. If neither scope yields an endpoint, gofaxserver can use the global upstream
   fallback group.

Delivery behavior:

- Different endpoint types run concurrently. A number can therefore deliver to
  a gateway and a webhook in parallel when both are configured at the same
  scope.
- Endpoints of the same type provide ordered failover, not same-type broadcast.
- Lower priority values are tried first.
- `priority=666` excludes an endpoint from inbound delivery, while retaining
  its outbound bridge-source use where applicable.
- `priority=999` is reserved for the implicit upstream fallback group.

### Relay versus bridge

Use **relay** when the peers can handle compatible fax media and you want normal
store-and-forward delivery options. Use **bridge** when T.38/G.711 transcoding is
required between peers.

For an inbound call that is actually bridged, FreeSWITCH connects the call legs
before local `rxfax` produces a file. Consequently:

- No local received TIFF is produced for portal/webhook delivery or full-fax
  email notifications.
- Portal/webhook delivery and file-bearing email notifications cannot be added
  to that same bridged call.
- Notification destinations are suppressed for bridged jobs, although call
  results are still stored and tracked.

Keep `bridge=false` when receive-and-forward delivery to file-based endpoints is
required.

## 9. Use the direct API from the external system

The examples below assume:

- Tenant user: `acme_api`
- Password: `<password>`
- Tenant number: `5551234567`
- Destination: `5559876543`
- Portal/Caddy hostname: `fax.example.com`

Use HTTPS whenever credentials cross an untrusted network. Basic Auth is only
base64 encoding, not encryption.

### Send a fax

```bash
curl --user 'acme_api:<password>' \
  -F 'file=@/path/to/document.pdf' \
  -F 'caller_number=5551234567' \
  -F 'callee_number=5559876543' \
  https://fax.example.com/fax/send
```

PDF, TIF, and TIFF are accepted by the core `/fax/send` route. The response
contains a `job_uuid`; store it for status queries and support correlation.
The optional `source` form field can identify the submitting integration. If it
is omitted, the intake source defaults to `user`; do not mark direct jobs as
`portal`.

### Query status

```bash
curl --user 'acme_api:<password>' \
  'https://fax.example.com/fax/status?uuid=<job_uuid>'
```

Use the same tenant-user credentials. The response contains the job's result
rows and attempt metadata. Submission rows describe intake lifecycle, and
notify rows describe notification delivery; neither should be treated as a call
attempt or final fax outcome.

### Verify credentials

```bash
curl --user 'acme_api:<password>' \
  -X POST https://fax.example.com/tenant/user/authenticate
```

A successful response returns `user_id`, `tenant_id`, and the stored `api_key`.
Continue using the original username/password for `/fax/*` calls.

See [API_REFERENCE.md](API_REFERENCE.md#tenant-user-endpoints) for request and
response details.

## 10. Configure completion notifications

Routing endpoints and notify rules serve different purposes:

- **Endpoints** determine where calls and received fax content are routed.
- **Notify rules** determine which reports or completion events are emitted
  after a queued job concludes.

Common notify types include:

| Type | Purpose |
|---|---|
| `email_report->ops@example.com` | PDF completion report without the original fax |
| `email_full->archive@example.com` | Report plus the original fax attachment |
| `email_full_failure->alerts@example.com` | Report plus original fax when `all_attempts_failed=true` |
| `webhook->https://example.com/fax-complete` | JSON completion webhook with report/fax data |
| `webhook_form->https://example.com/fax-complete` | Multipart form webhook with first-page PDF |

Multiple email recipients for one type are separated with `;`. Separate
`type->destination` entries with commas. Tenant and number rules are merged and
deduplicated. Bridged jobs suppress notification destinations as described
above. Zero-page failed receptions also suppress delivery and notification
because there is no usable content; partial receptions with at least one page
can still be delivered and notified.

See [TENANTS.md](TENANTS.md#notification-configuration) for direction,
partial-reception, and payload semantics.

## 11. Verify the integration

Complete both directions where applicable:

1. **Gateway health**
   - Check **Configure → Gateways** for live state and `exists_on_disk=true`.
   - For registration-enabled peers, confirm registration succeeds.
2. **Outbound API submission**
   - Send a small PDF using the direct tenant credentials.
   - Confirm the response returns a UUID and the caller number passes tenant
     ownership validation.
3. **Outbound transmission**
   - Watch **Admin → Active Faxes** and **All Jobs**.
   - Confirm the expected source/destination tenant, gateway, attempts, and
     final result.
4. **Inbound routing**
   - Send a fax to the tenant DID.
   - Confirm it arrives through the expected gateway or webhook
     endpoint.
5. **Notifications**
   - Confirm expected reports or webhooks and inspect their `notify` result
     rows when troubleshooting.
6. **Result origin**
   - In **All Jobs**, direct submissions can be distinguished from portal
     submissions with the `origin=non-portal` filter.
7. **Configuration health**
   - Recheck the direct tenant's live users/numbers and the gateway list after
     any out-of-band change. Direct tenants have no portal-org Reconcile button
     because they are not mirrored in the portal DB.

## 12. Common maintenance

| Task | Recommended action |
|---|---|
| Reset an API password | **Tenants → Manage → Auth Users → Reset password**, then update the external system |
| Remove an API integration | Delete its direct tenant user after confirming no other system shares it |
| Change gateway realm or registration settings | Update through **Configure → Gateways**, not the managed endpoint row |
| Route one DID through an existing gateway | Use **Gateways → Assign to number…** with direct scope |
| Add a second destination type | Add the new endpoint at the same number or tenant scope so different types can run concurrently |
| Add same-type failover | Add another endpoint of the same type with the next priority value |
| Provision an existing gateway endpoint | Create/select it under **Endpoints**, then use **Gateways → Provision…** to render/link the gateway without duplicating the routing row |
| Repair a missing managed XML file | Use **Gateways → Re-render** (the repair action) |
| Adopt an existing unmanaged XML file | Use **Gateways → Adopt**, assign a template and required realm/credentials, then create or link a routing endpoint separately. Adoption does not create an endpoint or set its scope; if an endpoint already exists, use **Provision…** instead |
| Deprovision a gateway | Review aliases first. The linked endpoint is retained as unmanaged/dangling; reprovision or delete it explicitly |

## 13. Troubleshooting

| Symptom | What to check |
|---|---|
| `/fax/send` returns authentication failure | Use the direct tenant username/password, not a portal login or the API key field |
| Caller number is rejected | Confirm the exact normalized number belongs to the same tenant as the API user |
| Gateway is `not-loaded` | Confirm FreeSWITCH includes `gateway_config_dir`, the XML exists, and the profile was rescanned |
| Inbound call receives ACL 401 | Check the actual source IP against the endpoint's exact IP or currently resolved hostname; review NAT and DNS |
| Number ignores the tenant gateway | A number-scoped endpoint shadows the entire tenant scope. Add the required number alias or move endpoints to the intended scope |
| Only one same-type destination receives the fax | Same-type endpoints are failover, not broadcast. Use a different endpoint type for parallel delivery |
| No webhook file or full-fax email after a bridged call | Bridging happens before local reception and produces no file; use `bridge=false` for receive-and-forward |
| No completion notifications | Check tenant/number notify rules, bridge state, whether a failed reception transferred zero pages, SMTP/webhook health, and notify result rows |
| Managed endpoint cannot be edited | Make changes through the owning gateway workflow |
| Gateway deprovision was refused | Remove or reassign its number aliases first |
| Registration works but calls fail | Check endpoint scope, priority, global fallback, dialplan normalization, and transmission results |
| SIP signaling works but media fails | Check the advertised `sofia_ip`, NAT, firewall, and the deployment's SIP/RTP ranges |

## 14. Related guides

- [PORTAL_USAGE.md](PORTAL_USAGE.md) — Portal organizations and human fax users
- [SETUP.md](SETUP.md) — Manual/API-based direct-tenant onboarding alternative
- [GATEWAYS.md](GATEWAYS.md) — Gateway XML, templates, provisioning, ACLs, and drift repair
- [TENANTS.md](TENANTS.md) — Endpoint resolution, delivery, and notification semantics
- [API_REFERENCE.md](API_REFERENCE.md) — Core gofaxserver API reference
- [PORTAL_API_REFERENCE.md](PORTAL_API_REFERENCE.md) — Admin APIs used by the portal UI
