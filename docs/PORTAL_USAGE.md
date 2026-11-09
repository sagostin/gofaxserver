# Portal Usage Guide: Organizations, Users, and Numbers

This guide explains how to set up and use a **portal organization**. It is for:

- **Global admins** who create organizations, users, and numbers.
- **Organization users** who send faxes, track their jobs, and receive inbound
  faxes through the web portal.

For system architecture and every API field, see [PORTAL.md](PORTAL.md) and
[PORTAL_API_REFERENCE.md](PORTAL_API_REFERENCE.md). If the customer will use an
external application or PBX integration without portal user accounts, use
[DIRECT_TENANTS.md](DIRECT_TENANTS.md) instead.

## 1. What a portal organization is for

A portal organization gives one customer a self-contained place for human users
to send and receive faxes. Behind the scenes, the portal connects that
organization to the gofaxserver routing system.

| Piece | Purpose |
|---|---|
| **Organization** | Groups a customer's portal users, numbers, settings, jobs, and inbound faxes |
| **Org user** | A human login belonging to one organization; used for the portal web UI |
| **Number** | A fax number registered to the organization's gofaxserver tenant and mirrored in the portal |
| **Number assignment** | Grants a user permission to send from and receive through that number |
| **Service account** | A generated `svc_*` machine account the portal uses to call gofaxserver; it is not a human login |
| **Global admin** | Provisions and manages organizations; not automatically a fax user |

Creating an organization always creates a **new** gofaxserver tenant and a new
service account. An existing direct tenant cannot currently be adopted as a
portal organization.

### Portal org or direct tenant?

| Choose a portal org when… | Choose a direct tenant when… |
|---|---|
| People need a browser login | Only an external application or PBX needs access |
| Users need assigned caller IDs and a shared inbound inbox | The integration supplies its own credentials and destination handling |
| You want org-level 2FA, web sessions, and per-user access control | You only need tenant-user Basic Auth and routing endpoints |
| You want the portal to track user jobs and encrypted inbound PDFs | You do not want portal user accounts or a portal inbox |

The two models can coexist on the same gofaxserver installation.

## 2. Before you start

The global admin should confirm:

- gofaxserver, FreeSWITCH, the portal, and both databases are running.
- The portal is reachable at `https://<host>/portal` (or the local HTTP URL for
  testing).
- The admin has a global portal admin login.
- Numbers are available in the same normalized format used by the dialplan.
- An upstream route exists for outbound calls, and any customer PBX route has
  been planned.
- SMTP is configured if receipt emails are required.
- For portal inbox delivery, gofaxserver `portal.url` points at the portal and
  the callback API key is configured where required.

See [INSTALLATION.md](INSTALLATION.md) for deployment and
[PORTAL.md](PORTAL.md#configuration) for callback and portal configuration.

## 3. Admin: create and configure the organization

### Step 1: Create the organization

1. Sign in as a global admin.
2. Open **Admin → Orgs**.
3. Enter the customer name, for example `Acme Corp`.
4. Select **Create org**.

The portal then:

1. Creates a new gofaxserver tenant.
2. Generates a `svc_*` service username and random credentials.
3. Verifies the service account with gofaxserver.
4. Stores the tenant link and encrypted service credentials in the portal DB.

The service account stays behind the scenes. Do not give it to the customer or
edit it through the direct-tenant screens.

### Step 2: Choose organization settings

Open **Admin → Orgs → Manage → Settings** for inbound retention. Use the org's
actions menu for 2FA, tenant notify, credential rotation, reconciliation, and
other lifecycle actions.

| Setting/action | Purpose |
|---|---|
| **Require 2FA** | Requires the org's users to enroll and use an authenticator for new logins |
| **Retention days** | Days to keep inbound faxes and their encrypted PDFs. Default `30`; valid nonzero range `1–3650`; `0` keeps them indefinitely |
| **Tenant notify** | Optional notification rules applied to every number in the org |
| **Rotate credentials** | Replaces the service-account password/API key, verifies the new password, and updates the sealed portal copy |
| **Re-sync notify** | Rebuilds number-level notify rules from assignments, receipt settings, the portal callback, and custom rules |
| **Reconcile** | Read-only comparison of the portal mirror with live gofaxserver tenant, service account, numbers, and notify state |
| **Deactivate** | Blocks org-user login and user-realm access while preserving the tenant and routes |

Job and result metadata is not removed by inbound retention. Prepared outbound
documents have a separate, shorter converter TTL.

## 4. Admin: create organization users

Open **Admin → Orgs → Manage → Users** and select **Create user** after filling
in the form.

| Field | Purpose |
|---|---|
| **Username** | The user's portal login. Must be unique across the whole portal, not only within this org |
| **Email (for receipts)** | Destination for fax completion reports when receipts are enabled |
| **Password** | Initial portal password. Use at least 10 characters and a unique, strong value |
| **Fax receipt emails** | Includes this user in completion-report delivery for assigned numbers when the other requirements are met |

These users:

- Belong to one org.
- Exist only in the portal database.
- Do not become gofaxserver `tenant_users`.
- Cannot manage the org or other users.
- Can send only from assigned active numbers and see only their own submitted
  jobs plus inbox items for assigned numbers.

To receive completion-report emails, a user must be active, have an email
address, be assigned to the number, and have receipt emails enabled.

## 5. Admin: add and assign numbers

### Step 1: Add a number

Open **Org → Numbers** and create each required number.

| Field | Purpose |
|---|---|
| **Number** | Caller ID and destination number. Store it in the dialplan-normalized form used by gofaxserver |
| **Name** | Friendly display name and caller-ID name |
| **Header** | Fax header printed on transmitted pages |
| **Custom notify** | Optional extra notification destinations preserved when the portal rebuilds assignment-derived rules |

New numbers have **Inbox enabled by default**. The portal creates:

- A gofaxserver `tenant_number` under the org's tenant.
- A local portal number mirror.
- A number-scoped `portal` endpoint so received faxes can be delivered to the
  portal inbox.

If the number should be outbound-only, use its Inbox toggle after creation to
disable portal delivery. Disabling Inbox does not remove the number or its
outbound assignment capability.

### Step 2: Assign the number to users

1. Under **Org → Numbers**, open the number's assignment action.
2. Select the active org users who may use it.
3. Save the assignments.

The same assignment controls three things:

| Result | Behavior |
|---|---|
| **Send permission** | The number appears in the user's active caller-ID choices and is accepted by the send API |
| **Inbox visibility** | The user can list and open inbound faxes matched to that number |
| **Receipt recipients** | Eligible assigned users are added to the number's `email_report` destination list |

The portal also adds `portal-><org service username>` to the number's notify
rules so gofaxserver can push final job status back to the portal.

Removing an assignment removes all three permissions. Inbox visibility is based
on the user's **current** assignments when the inbox is queried.

### Optional: add custom notifications

Number-level custom rules are combined with the derived assignment and portal
status rules. Tenant-level rules are merged separately by gofaxserver. Number
and tenant rules do not replace one another. If an applicable `email_full`
rule covers the same address as an assignment-derived `email_report` rule, the
duplicate report-only message is suppressed; that address receives the report
as part of the full-fax email instead. `email_full_failure` does not suppress
report-only mail because it only applies to failed jobs.

See [TENANTS.md](TENANTS.md#notification-configuration) for supported email and
webhook formats. Do not edit portal-owned notify fields directly upstream;
use **Re-sync notify** and **Reconcile** to detect and repair drift.

### Optional: connect a customer PBX

A portal org can also use a PBX or carrier gateway. Provision it under
**Admin → Configure → Gateways** with **scope source = portal**, selecting the
org or one of its numbers. Gateway provisioning and number-scoped aliases are
described in [GATEWAYS.md](GATEWAYS.md#api-driven-provisioning-portal).

Be careful with endpoint scope: a number's endpoints shadow the tenant's
endpoints as a group. Different endpoint types can deliver concurrently. See
[TENANTS.md](TENANTS.md#endpoint-resolution--delivery-semantics).

## 6. Admin: verify the organization

Use this checklist before handing the account to the customer:

1. **Reconcile** the org and confirm:
   - `tenant_exists=true`
   - `svc_account_ok=true`
   - `svc_auth_ok=true`
   - no missing number or notify-drift entries
2. Confirm each expected user is active and has the intended number
   assignments.
3. If 2FA is required, complete a test login and authenticator enrollment.
4. Send a small test PDF and watch **My Faxes** progress from `queued` to
   `sending` to a final outcome.
5. Confirm the assigned user's completion report arrives if receipts are
   enabled.
6. Send an inbound fax to the org number and confirm it appears in the assigned
   user's **Inbox**.
7. As an admin, inspect **All Jobs** or **Inbound Faxes** for call metadata.

Admins can inspect inbound metadata and upstream attempts but cannot download
the received PDF. Only an eligible org user can open it.

## 7. Org user: log in and enroll in 2FA

1. Open `https://<host>/portal`.
2. Enter the username and password supplied by the admin.
3. If the org requires 2FA:
   - **Not enrolled:** scan the displayed QR code with an authenticator app, or
     enter the base32 secret manually, then submit the current six-digit code.
   - **Already enrolled:** submit the current six-digit code.
4. After login, use **Send Fax**, **My Faxes**, and **Inbox**.

The pending 2FA token expires after 10 minutes. If it expires, return to the
password login. If you lose the authenticator, ask a global admin to use
**Admin → Orgs → Manage → Users → Reset 2FA**. That revokes your sessions and
lets you enroll again when the org still requires 2FA.

## 8. Org user: prepare and send a fax

1. Open **Send Fax**.
2. Choose one of your assigned **From** numbers.
3. Enter the destination fax number.
4. Select a document:
   - PDF or TIFF
   - PNG or JPEG
   - DOCX or DOC
5. For images, choose a fit mode:
   - **Constrain:** preserve aspect ratio and letterbox.
   - **Fill:** cover the page and crop overflow.
   - **Stretch:** fit exactly, allowing distortion.
6. Optionally enable a cover page and enter To, From, Subject, and Comments.
7. Select **Prepare preview**.
8. Review the generated black-and-white fax preview and page count.
9. Select **Send** when satisfied, or discard the prepared document and start
   over.

Preparation converts the input to a normalized PDF in the portal. Prepared
content is encrypted at rest, belongs only to the preparing user, and is deleted
on send/discard or after its TTL. The final submission still uses the
gofaxserver `/fax/send` pipeline with the org's hidden service account.

After submission, the page displays a job UUID. The destination field and
prepared upload are cleared so another fax can be started.

## 9. Org user: track jobs and receive faxes

### My Faxes

**My Faxes** auto-refreshes and shows your own submissions:

| Status | Meaning |
|---|---|
| `queued` | Accepted upstream; no active attempt observed yet |
| `sending` | Active or attempted transmission is in progress |
| `success` | Final outcome succeeded |
| `failed` | Final outcome failed, or the job timed out without an upstream result |

The table also shows document, caller/destination, transferred and total pages,
attempts, and result text. Final status normally arrives by callback; the
portal's poller reconciles missed callbacks and intermediate state.

### Inbox

**Inbox** auto-refreshes with faxes received on your assigned numbers. It shows
sender, receiving number, pages, size, and receive time. Select **View PDF** to
open the decrypted document in a new tab.

A **partial** badge means the call ended abnormally after one or more pages were
received. The inbox displays the received-page count alongside that badge.

### Receipt emails

Completion reports are sent by gofaxserver after all attempts conclude, whether
the job succeeded or failed. The `email_report` message contains a PDF report
of the job and its attempts, not the original fax document. Full-fax email
formats are separate notification options.

## 10. Common admin maintenance

| Task | Location and effect |
|---|---|
| Change a user's email | **Org → Users → Edit email**; updates derived receipt rules |
| Turn receipt emails off/on | **Org → Users → Receipts off/on**; portal access is unchanged |
| Reset a user's password | **Org → Users → Reset password**; revokes that user's sessions |
| Reset a user's 2FA | **Org → Users → Reset 2FA**; clears the secret and revokes sessions/pending MFA tokens |
| Deactivate a user | **Org → Users → Deactivate**; blocks login and revokes sessions |
| Delete a user | **Org → Users → Delete**; removes assignments and updates affected notify rules |
| Disable number inbox delivery | **Org → Numbers → Inbox toggle**; removes the portal endpoint |
| Change retention | **Org → Settings**; applies to inbound faxes and their PDFs, not job metadata |
| Deactivate the org | **Orgs → Deactivate**; blocks all org-user realm access but leaves routes intact |
| Purge the org | **Orgs → Purge**; destructive best-effort deletion of upstream tenant/numbers and local org data |

Purge is not an atomic cross-database operation and should not be treated as a
simple disable. Back up first and review [PORTAL.md](PORTAL.md#organization-and-tenant-lifecycle)
before using it.

## 11. Troubleshooting

| Symptom | What to check |
|---|---|
| User has no From numbers | Confirm the number is active and currently assigned, then reload the portal or sign out/in to refresh the number list stored in the login session |
| Send says caller is not assigned | Select the exact normalized number from the user's assignments; do not type a different format |
| User cannot log in | Check user active state, org active state, password, and required 2FA enrollment |
| User lost their authenticator | Use **Org → Users → Reset 2FA**, then log in and enroll again |
| Receipt email is missing | Check SMTP, user active state, email address, assignment, and receipt toggle; inspect upstream notify results |
| Inbound fax is missing from a user's Inbox | Confirm Inbox is enabled, the callee matches the mirrored number, and the user is currently assigned to it |
| Admin cannot open an inbound PDF | This is intentional; admins have metadata-only access. Use an eligible org-user account |
| Job has no final state | Wait for the poller, inspect the upstream job UUID, and check gofaxserver/FreeSWITCH health |
| Reconcile reports drift | Stop out-of-band edits, then use credential rotation or notify resync as appropriate; investigate missing numbers/tenant separately |
| Org service authentication fails | Use **Rotate credentials**, then run **Reconcile** again |

## 12. Related guides

- [DIRECT_TENANTS.md](DIRECT_TENANTS.md) — External API users and non-portal tenant routing
- [PORTAL.md](PORTAL.md) — Portal architecture, security, configuration, and lifecycle details
- [PORTAL_API_REFERENCE.md](PORTAL_API_REFERENCE.md) — Complete portal HTTP API
- [TENANTS.md](TENANTS.md) — Endpoint scope, routing, and notification semantics
- [GATEWAYS.md](GATEWAYS.md) — PBX/carrier gateway provisioning
