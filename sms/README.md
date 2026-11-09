# SMS Service and Portal — Design Only

> **Status: documentation and design exploration only.**
> This directory does not contain an SMS server, SMS portal, provider driver,
> routing implementation, database migration, or runnable deployment. Nothing
> here should be interpreted as an existing API or supported feature.

This is the future home for an SMS adaptation influenced by the working fax
portal in [`../portal/`](../portal/). The fax implementation is the reference
for separating human portal accounts from routing/service credentials. The SMS
version is expected to differ in an important way: **organizations may need to
attach to SMS routing tenants that already exist**, rather than always creating
new tenants.

## Read first

- [Architecture and tenant-attachment design](docs/ARCHITECTURE.md)
- [Verified fax portal architecture](../docs/PORTAL.md)
- [Verified fax portal API and callbacks](../docs/PORTAL_API_REFERENCE.md)
- [Current fax tenant and routing model](../docs/TENANTS.md)

## Intended documentation boundary

The fax documents describe behavior that exists today. This SMS directory
records proposals, comparisons, and unresolved implementation decisions. Any
future SMS implementation must update these documents with its actual API,
configuration, schemas, and operational behavior before being described as
supported.

## Current contents

```text
sms/
  README.md                 # Status, scope, and documentation entry point
  docs/
    ARCHITECTURE.md         # Proposed SMS control plane and core integration
```

Implementation directories are intentionally not scaffolded yet. The routing
API, tenant-attachment lifecycle, provider model, message/delivery-receipt
schemas, and org-role requirements need to be settled before a runnable layout
is useful.
