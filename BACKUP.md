# GoFaxServer — Backup & Restore Guide

## Overview

The `scripts/` directory contains the backup tooling:

| Script | Purpose |
|---|---|
| `backup-common.sh` | Shared library sourced by every script (config, staging/publish, gpg, manifests, retention, locking) |
| `backup-db.sh` | Dump the gofaxserver PostgreSQL database (gzipped) |
| `backup-env.sh` | Snapshot the gofaxserver root `.env` file |
| `backup-freeswitch.sh` | Archive FreeSWITCH configuration and generated gateways |
| `backup-gofaxserver-config.sh` | Snapshot gofaxserver `config.json` |
| `backup-portal-db.sh` | Dump the portal PostgreSQL database (gzipped) |
| `backup-portal-env.sh` | Snapshot `portal/.env` |
| `backup-portal-config.sh` | Snapshot optional `portal/config.json` |
| `backup-ftp-upload.sh` | Opt-in upload of a completed backup directory to FTP |
| `backup-all.sh` | Runs all applicable backups, publishes the set, verifies it, optionally uploads |
| `verify-backup.sh` | Checksum / format / manifest verification of a completed backup set |

**Backups are local-first. FTP is never required** — the default mode writes
only to disk, which is what a borg (or rsync/ZFS) agent should consume.

### Staging → completed

Artifacts are never written directly into the backup root:

```
$BACKUP_STAGE_DIR/<run_id>/<component>/    in-progress work (never snapshotted)
        │  validate → optional gpg → sha256 → atomic rename
        ▼
$BACKUP_LOCAL_DIR/<component>/<artifact>    completed, snapshot this
$BACKUP_LOCAL_DIR/<component>/<artifact>.sha256
$BACKUP_LOCAL_DIR/manifests/<run_id>.tsv   written last = run finished
```

Consequences worth relying on:

- A snapshot tool watching `$BACKUP_LOCAL_DIR` never sees a half-written or
  corrupt file — a partially written artifact stays in staging.
- Every published artifact has a `.sha256` sidecar, and the run manifest
  records every artifact with its size and digest.
- The manifest is written **last**. If a run dies mid-way, no manifest (or a
  `status=partial` one) exists, so an incomplete set is never mistaken for a
  good one.
- Staging and the completed root must be on the same filesystem so publishing
  is an atomic `rename(2)`. The scripts refuse to run otherwise.

The gofaxserver database dump covers all gofaxserver tables, including
`gateway_templates`, `gateway_configs`, and `dialplan_rules`. Rendered gateway
XML is covered by the FreeSWITCH archive. When `portal/.env` or
`portal/config.json` exists, `backup-all.sh` also backs up the separate portal
database and runtime configuration. The portal DB includes orgs, users, job
history, audit logs, branding (including logo/favicon images), and
AES-256-GCM-sealed inbound faxes. Fax-only installations skip the portal steps.

> **All-container installs (Path A):** the backup scripts prefer
> `/etc/freeswitch` and `/etc/gofaxserver/config.json`, then fall back to
> `volumes/freeswitch/` and `config.json`. The FreeSWITCH archive also includes
> `volumes/gateways/` when present. Explicit `FS_CONFIG_DIR` and
> `GOFAXSERVER_CONFIG` overrides take precedence. The pristine templates in
> `examples/freeswitch/` are in git and need no backup.

> **Do not back up `faxing.temp_dir`** (default `/var/lib/gofaxserver/tmp`).
> It holds transient store-and-forward fax content — sensitive and
> self-cleaning (per-job deletion + a periodic janitor). Excluding it keeps
> backups smaller and avoids retaining fax content beyond its intended
> lifetime.

---

## 1. Configuration

All backup settings live in the project-root `.env` (see `sample.env`).
Values already present in the environment (cron, systemd, `VAR=... ./script`)
**win** over `.env`; portal scripts layer `portal/.env` on top of the root
`.env`. Every script loads these — the old behaviour where only the database
scripts read `.env` is gone.

```env
# ── Destination ────────────────────────────────────────────
# Defaults: completed backups in <project>/backups, staging in
# <project>/backups.staging. Set these only to move them elsewhere.
#BACKUP_LOCAL_DIR=/var/backups/gofaxserver
#BACKUP_STAGE_DIR=/var/backups/gofaxserver.staging
BACKUP_MODE=local                       # local | ftp | both

# ── Retention (days) ───────────────────────────────────────
# Local copies are a landing zone for borg/rsync/ZFS; default 7 days.
# 0 disables pruning for that component.
BACKUP_KEEP_DAYS=7
#BACKUP_KEEP_DAYS_DB=7
#BACKUP_KEEP_DAYS_ENV=7
#BACKUP_KEEP_DAYS_FS=7
#BACKUP_KEEP_DAYS_CONFIG=7
#BACKUP_KEEP_DAYS_PORTAL_DB=7
#BACKUP_KEEP_DAYS_PORTAL_ENV=7
#BACKUP_KEEP_DAYS_PORTAL_CONFIG=7
#BACKUP_KEEP_DAYS_MANIFEST=7
#BACKUP_STAGE_KEEP_DAYS=7

# ── Encryption (optional, default off) ──────────────────────
BACKUP_ENCRYPT=none                     # none | gpg
BACKUP_GPG_MODE=symmetric               # symmetric | recipient
BACKUP_GPG_PASSPHRASE_FILE=/etc/gofaxserver/backup-passphrase
BACKUP_GPG_RECIPIENT=backup@example.com
BACKUP_GPG_KEYRING=

# ── Behaviour ───────────────────────────────────────────────
BACKUP_MANIFEST=true
BACKUP_LOCK=true
BACKUP_VERIFY_AFTER=true
BACKUP_ALLOW_CROSS_DEVICE=false

# ── FTP (only used when BACKUP_MODE is ftp or both) ─────────
FTP_HOST=ftp.example.com
FTP_USER=backupuser
FTP_PASS=backuppassword
FTP_PORT=21
FTP_REMOTE_DIR=/backups
FTP_TLS=false                           # false | explicit | implicit
FTP_CONNECT_TIMEOUT=30
```

### Keys and defaults

| Key | Default | Meaning |
|---|---|---|
| `BACKUP_MODE` | `local` | `local` never uploads, `ftp` uploads only, `both` keeps locally **and** uploads |
| `BACKUP_LOCAL_DIR` | `<project>/backups` | Completed backups — the directory your snapshot tool should watch |
| `BACKUP_STAGE_DIR` | `<BACKUP_LOCAL_DIR>.staging` | In-progress work; must be on the same filesystem as the completed root |
| `BACKUP_KEEP_DAYS` | `7` | Global retention for local copies; `0` disables pruning |
| `BACKUP_KEEP_DAYS_DB` / `_ENV` / `_FS` / `_CONFIG` | `BACKUP_KEEP_DAYS` | Per-component retention |
| `BACKUP_KEEP_DAYS_PORTAL_DB` / `_PORTAL_ENV` / `_PORTAL_CONFIG` | `BACKUP_KEEP_DAYS` | Per-component retention (portal) |
| `BACKUP_KEEP_DAYS_MANIFEST` | `BACKUP_KEEP_DAYS` | Manifest retention |
| `BACKUP_STAGE_KEEP_DAYS` | `7` | How long abandoned staging runs are kept |
| `BACKUP_ENCRYPT` | `none` | `gpg` encrypts every artifact before it is published |
| `BACKUP_GPG_MODE` | `symmetric` | `symmetric` (passphrase file) or `recipient` (public key) |
| `BACKUP_GPG_PASSPHRASE_FILE` | — | Required for symmetric mode; use mode `600`/`400` |
| `BACKUP_GPG_RECIPIENT` | — | Required for recipient mode |
| `BACKUP_MANIFEST` | `true` | Write `manifests/<run_id>.tsv` as the completion marker |
| `BACKUP_LOCK` | `true` | Refuse to start when another run holds the lock |
| `BACKUP_VERIFY_AFTER` | `true` | Run `verify-backup.sh` at the end of `backup-all.sh` |
| `BACKUP_ALLOW_CROSS_DEVICE` | `false` | Permit a non-atomic copy when staging is on another filesystem |
| `FTP_TLS` | `false` | `explicit` = AUTH TLS, `implicit` = `ftps://` (port 990) |

> **Retention model:** local copies are a *landing zone* for borg/rsync/ZFS,
> not the archive — so everything defaults to **7 days** and long-term history
> lives in the snapshot repository. Every component can be overridden
> individually (`BACKUP_KEEP_DAYS_ENV=90` to keep `.env` snapshots longer, for
> example), and `0` disables pruning for that component.
>
> **Upgrading from the old scripts:** retention defaults changed from 30/90
> days to 7, and `BACKUP_KEEP_DAYS` now really does apply to every component
> (previously only the database scripts read `.env`). Set the per-type keys if
> you want the old windows back.

### Which env vars are read by which script

| Script | Reads |
|--------|-------|
| `backup-db.sh` | `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_HOST`, `POSTGRES_PORT`, `BACKUP_*` |
| `backup-env.sh` | `BACKUP_*` |
| `backup-freeswitch.sh` | `FS_CONFIG_DIR`, `BACKUP_*` |
| `backup-gofaxserver-config.sh` | `GOFAXSERVER_CONFIG`, `BACKUP_*` |
| `backup-portal-db.sh` | `PORTAL_DB_NAME`, `PORTAL_DB_USER`, `PORTAL_DB_PASSWORD`, `PORTAL_DB_HOST`, `PORTAL_DB_PORT`, `PORTAL_DIR`, `PORTAL_ENV_FILE`, `BACKUP_*` |
| `backup-portal-env.sh` | `PORTAL_DIR`, `PORTAL_ENV_FILE`, `BACKUP_*` |
| `backup-portal-config.sh` | `PORTAL_DIR`, `PORTAL_ENV_FILE`, `PORTAL_CONFIG`, `BACKUP_*` |
| `backup-ftp-upload.sh` | `FTP_HOST`, `FTP_USER`, `FTP_PASS`, `FTP_PORT`, `FTP_REMOTE_DIR`, `FTP_TLS`, `FTP_CONNECT_TIMEOUT` |
| `backup-all.sh` | All of the above (chained); portal steps are conditional |
| `verify-backup.sh` | `BACKUP_*`, `BACKUP_GPG_*` (for decrypt testing) |

---

## 2. Local-only backups (the default)

`BACKUP_MODE=local` keeps everything on disk and never opens a network
connection:

```bash
sudo ./scripts/backup-all.sh
```

```
  mode:   local (encrypt: none)
  stage:  /var/backups/gofaxserver.staging
  output: /var/backups/gofaxserver
...
── [FTP] Skipped (BACKUP_MODE=local) ──
```

One-off overrides:

```bash
sudo ./scripts/backup-all.sh --local-only /mnt/backup/gofaxserver
sudo ./scripts/backup-all.sh --dir /mnt/backup/gofaxserver --stage-dir /mnt/backup/gofaxserver.staging
```

> **Upgrading:** if `BACKUP_MODE` is unset and `FTP_HOST`/`FTP_USER`/`FTP_PASS`
> are all present, the scripts still upload (old behaviour) and print a
> warning. Set `BACKUP_MODE=local` explicitly to stop uploading — an
> unreachable FTP server otherwise fails the whole run.

### Enabling FTP anyway

```env
BACKUP_MODE=both          # keep locally and upload
FTP_TLS=explicit          # do not ship backups over cleartext FTP
```

`backup-ftp-upload.sh` uploads **completed** artifacts only (staging is never
uploaded) and passes credentials to curl through a `0600` config file rather
than on the command line, so they do not appear in `ps` output.

> **Cleartext warning:** the backups contain database passwords, `web.api_key`,
> `psk`, SMTP/Loki credentials, `PORTAL_ENCRYPTION_KEY`,
> `PORTAL_SESSION_SECRET` and sealed fax PDFs. Plain FTP moves all of that in
> the clear. Use `FTP_TLS`, or enable `BACKUP_ENCRYPT=gpg`, or do not upload at
> all.

---

## 3. Optional encryption

Encryption is **off by default** — borg (or any snapshot tool with its own
encryption) already protects the repository, and double encryption only makes
recovery harder.

Turn it on when artifacts leave the host (FTP, rsync to a NAS, tape):

```env
BACKUP_ENCRYPT=gpg
BACKUP_GPG_MODE=symmetric
BACKUP_GPG_PASSPHRASE_FILE=/etc/gofaxserver/backup-passphrase
```

```bash
openssl rand -base64 32 > /etc/gofaxserver/backup-passphrase
chmod 600 /etc/gofaxserver/backup-passphrase
```

Or with a public key (no secret on the backup host):

```env
BACKUP_ENCRYPT=gpg
BACKUP_GPG_MODE=recipient
BACKUP_GPG_RECIPIENT=backup@example.com
```

Behaviour:

- Artifacts are encrypted **in staging**, before publication, and the
  plaintext is deleted (shredded when `shred` is available). Plaintext never
  lands in the completed backup root.
- Published names gain a `.gpg` suffix; the `.sha256` sidecar covers the
  encrypted file.
- If encryption fails, the artifact fails. The scripts never silently fall
  back to plaintext.
- The passphrase file must be readable by the backup user; `600` or `400` is
  recommended (a warning is printed otherwise).

Decrypting during a restore:

```bash
gpg --batch --passphrase-file /etc/gofaxserver/backup-passphrase \
    --decrypt fax_20261216_030000.sql.gz.gpg | gunzip | psql -U fax -d fax
```

---

## 4. Running Backups Manually

### Full backup

```bash
sudo ./scripts/backup-all.sh
```

Portal steps run automatically when `portal/.env` or `portal/config.json`
exists; fax-only installations skip them.

Options:

```
--local-only, --no-ftp   Never upload to FTP (same as BACKUP_MODE=local)
--ftp                    Upload to FTP when credentials are configured
--dir <path>             Completed backup root (default: BACKUP_LOCAL_DIR)
--stage-dir <path>       Staging root (default: <backup_root>.staging)
--encrypt <none|gpg>     Override BACKUP_ENCRYPT
--keep-days <n>          Override BACKUP_KEEP_DAYS
--no-verify              Skip the post-run verify pass
--no-lock                Disable the run lock
```

### Individual backups

Each script still accepts an optional destination directory and publishes its
own manifest:

```bash
./scripts/backup-db.sh                       # gofaxserver database only
./scripts/backup-env.sh                      # gofaxserver root .env only
sudo ./scripts/backup-freeswitch.sh          # FreeSWITCH + generated gateways
sudo ./scripts/backup-gofaxserver-config.sh  # gofaxserver config only
./scripts/backup-portal-db.sh                # portal database only
./scripts/backup-portal-env.sh               # portal .env only
./scripts/backup-portal-config.sh            # optional portal config only
./scripts/backup-db.sh /mnt/nfs/backups/db   # custom destination
```

### Standalone FTP upload

```bash
./scripts/backup-ftp-upload.sh ./backups/db db
```

---

## 5. Automating

### Cron — daily full backup at 3:00 AM

```bash
sudo crontab -e
```

```cron
0 3 * * * cd /opt/gofaxserver && ./scripts/backup-all.sh >> /var/log/gofax-backup.log 2>&1
```

Overlapping runs are refused by the run lock (`$BACKUP_LOCAL_DIR/.backup.lock`,
or `.backup.lock.d` when `flock` is unavailable). A lock left behind by a
crashed run must be removed manually.

### Cron — database-only every 6 hours

```cron
0 */6 * * * cd /opt/gofaxserver && ./scripts/backup-db.sh >> /var/log/gofax-backup-db.log 2>&1
```

### Verify cron is working

```bash
tail -50 /var/log/gofax-backup.log
ls -lhR ./backups/
./scripts/verify-backup.sh
```

---

## 6. Backing up with borg

Point borg at the **completed** root only. Staging lives beside it and is
never part of the archive, so borg can never capture a partial artifact.

```bash
# One-time repo setup (encryption is borg's job — leave BACKUP_ENCRYPT=none)
borg init --encryption=repokey /mnt/backup/borg-gofaxserver
export BORG_PASSPHRASE_FILE=/etc/gofaxserver/borg-passphrase
```

```cron
# 03:00 — produce a completed set, then snapshot it
0 3 * * * cd /opt/gofaxserver && ./scripts/backup-all.sh >> /var/log/gofax-backup.log 2>&1 && \
          BORG_PASSPHRASE_FILE=/etc/gofaxserver/borg-passphrase \
          borg create --stats --compression zstd \
            /mnt/backup/borg-gofaxserver::'{hostname}-{now:%Y-%m-%d_%H:%M}' \
            /var/backups/gofaxserver >> /var/log/gofax-borg.log 2>&1

# 03:30 — prune and verify the repository
30 3 * * * BORG_PASSPHRASE_FILE=/etc/gofaxserver/borg-passphrase \
           borg prune --keep-daily=7 --keep-weekly=4 --keep-monthly=6 \
             /mnt/backup/borg-gofaxserver >> /var/log/gofax-borg.log 2>&1
```

Notes:

- `backup-all.sh` exits non-zero when a component fails or verification finds
  a problem, so `&& borg create` skips snapshotting a bad set.
- borg also covers the `.sha256` sidecars and `manifests/`, which makes the
  archive self-verifying.
- Keep `BACKUP_KEEP_DAYS*` short (borg is the long-term store); the local
  root is a landing zone, not an archive.

Restoring from borg:

```bash
BORG_PASSPHRASE_FILE=/etc/gofaxserver/borg-passphrase \
  borg extract /mnt/backup/borg-gofaxserver::gofax-2026-12-16_03:00 \
  --destination /mnt/restore/gofaxserver

./scripts/verify-backup.sh /mnt/restore/gofaxserver/var/backups/gofaxserver
# then follow the recovery runbook below
```

---

## 7. Retention

Old backups are pruned every time a component runs. **Local copies default to
7 days** — the completed root is a landing zone for borg/rsync/ZFS, and the
snapshot repository is the archive. Set `BACKUP_KEEP_DAYS` for a different
global window, a per-type key for one component, or `0` to disable pruning.

| Type | Default retention | Override |
|---|---|---|
| GoFaxServer database (`.sql.gz`) | 7 days | `BACKUP_KEEP_DAYS_DB` |
| GoFaxServer `.env` snapshots | 7 days | `BACKUP_KEEP_DAYS_ENV` |
| FreeSWITCH (`.tar.gz`) | 7 days | `BACKUP_KEEP_DAYS_FS` |
| GoFaxServer config (`config.json`) | 7 days | `BACKUP_KEEP_DAYS_CONFIG` |
| Portal database (`.sql.gz`) | 7 days | `BACKUP_KEEP_DAYS_PORTAL_DB` |
| Portal `.env` snapshots | 7 days | `BACKUP_KEEP_DAYS_PORTAL_ENV` |
| Portal config (`config.json`) | 7 days | `BACKUP_KEEP_DAYS_PORTAL_CONFIG` |
| Manifests | 7 days | `BACKUP_KEEP_DAYS_MANIFEST` |
| Abandoned staging runs | 7 days | `BACKUP_STAGE_KEEP_DAYS` |

Pruning matches encrypted artifacts and their sidecars too
(`*.sql.gz*`, `.env_*`, `freeswitch_*.tar.gz*`, `config_*.json*`).

Keeping secrets longer than the rest is a common choice:

```env
BACKUP_KEEP_DAYS=7
BACKUP_KEEP_DAYS_ENV=90
BACKUP_KEEP_DAYS_PORTAL_ENV=90
```

---

## 8. Verifying a backup set

Never restore a set you have not checked:

```bash
./scripts/verify-backup.sh                       # whole backup root
./scripts/verify-backup.sh --run 20261216_030000 # one run
./scripts/verify-backup.sh --strict --quiet      # warnings are failures
```

It checks, per artifact: non-empty, `.sha256` sidecar present and matching,
container parses (`gzip -t` for dumps and tarballs, JSON parse for configs),
encrypted artifacts decrypt when a passphrase/key is available, manifests are
`complete`, manifest rows point at files that exist, and the newest artifact is
not older than `--max-age-hours` (default 26). Exit status is non-zero on any
problem.

---

## 9. Recovery runbook

Work through this in order. The order matters: secrets first, then databases,
then FreeSWITCH, then start the services.

### Step 0 — Pick and verify the set

```bash
ls -1 /var/backups/gofaxserver/manifests/        # newest complete run wins
./scripts/verify-backup.sh --run 20261216_030000 /var/backups/gofaxserver
```

Do not continue if verification reports problems. If artifacts are encrypted,
decrypt them into a scratch directory first (section 3), or decrypt inline in
the commands below.

### Step 1 — Stop the writers

```bash
sudo systemctl stop gofaxserver gofaxportal freeswitch
# all-container installs:
docker compose stop
```

### Step 2 — Restore secrets and configuration

Restore the environment **before** the databases — the portal database cannot
be used without the matching `PORTAL_ENCRYPTION_KEY`.

```bash
cp /var/backups/gofaxserver/env/.env_20261216_030000 /opt/gofaxserver/.env
chmod 600 /opt/gofaxserver/.env

cp /var/backups/gofaxserver/portal-env/.env_20261216_030000 /opt/gofaxserver/portal/.env
chmod 600 /opt/gofaxserver/portal/.env

# Path B (host service)
sudo cp /var/backups/gofaxserver/gofaxserver-config/config_20261216_030000.json /etc/gofaxserver/config.json
sudo chmod 600 /etc/gofaxserver/config.json
# Path A (container mount)
cp /var/backups/gofaxserver/gofaxserver-config/config_20261216_030000.json /opt/gofaxserver/config.json
chmod 600 /opt/gofaxserver/config.json

# only if the installation uses portal/config.json
cp /var/backups/gofaxserver/portal-config/config_20261216_030000.json /opt/gofaxserver/portal/config.json
chmod 600 /opt/gofaxserver/portal/config.json
```

### Step 3 — Restore the gofaxserver database

```bash
set -a; source /opt/gofaxserver/.env; set +a

gunzip -c /var/backups/gofaxserver/db/fax_20261216_030000.sql.gz | \
  PGPASSWORD="$POSTGRES_PASSWORD" psql \
    -h "${POSTGRES_HOST:-localhost}" -p "${POSTGRES_PORT:-5432}" \
    -U "${POSTGRES_USER:-fax}" -d "${POSTGRES_DB:-fax}"
```

Dumps are taken with `--clean --if-exists`, so restoring over an existing
database works. For a fresh database:

```bash
PGPASSWORD="$POSTGRES_PASSWORD" createdb \
  -h "${POSTGRES_HOST:-localhost}" -p "${POSTGRES_PORT:-5432}" \
  -U "${POSTGRES_USER:-fax}" "$POSTGRES_DB"
```

Docker Compose:

```bash
gunzip -c /var/backups/gofaxserver/db/fax_20261216_030000.sql.gz | \
  docker exec -i postgres psql -U fax -d fax
```

### Step 4 — Restore the portal database

```bash
set -a; source /opt/gofaxserver/portal/.env; set +a

gunzip -c /var/backups/gofaxserver/portal-db/gofaxportal_20261216_030000.sql.gz | \
  PGPASSWORD="$PORTAL_DB_PASSWORD" psql \
    -h "${PORTAL_DB_HOST:-127.0.0.1}" -p "${PORTAL_DB_PORT:-5433}" \
    -U "${PORTAL_DB_USER:-gofaxportal}" -d "${PORTAL_DB_NAME:-gofaxportal}"
```

> **Critical:** the portal DB stores per-organization gofaxserver
> service-account passwords **and received fax PDFs** sealed with AES-256-GCM
> using keys derived from the portal's `encryption_key`
> (`PORTAL_ENCRYPTION_KEY`). A restored database without the matching key makes
> those credentials and stored faxes permanently undecryptable. Always restore
> the matching `portal/.env` (and `portal/config.json`, if used) together with
> the database. Schema auto-migrates on portal start, so restoring into an empty
> database is supported.

### Step 5 — Restore FreeSWITCH configuration

```bash
tar tzf /var/backups/gofaxserver/freeswitch/freeswitch_20261216_030000.tar.gz   # preview

# Path B (host service)
sudo tar xzf /var/backups/gofaxserver/freeswitch/freeswitch_20261216_030000.tar.gz -C /etc/

# Path A (project volumes; archive holds freeswitch/ and, when present, gateways/)
tar xzf /var/backups/gofaxserver/freeswitch/freeswitch_20261216_030000.tar.gz -C /opt/gofaxserver/volumes/
```

### Step 6 — Start the services

```bash
sudo systemctl start freeswitch gofaxserver gofaxportal
# all-container installs:
docker compose up -d
```

### Step 7 — Verify the recovery

- `curl -fsS http://127.0.0.1:8080/health` (gofaxserver) and the portal health
  endpoint respond.
- Log in to the portal; users, orgs and branding are present.
- Open an **existing** received fax — if it renders, the encryption key and the
  database match. If it fails to decrypt, the wrong `portal/.env` was restored.
- Gateways register against FreeSWITCH (`sofia status` or the admin Gateways
  view).
- Send and receive a test fax end to end.

### Step 8 — Restore drills

Run the runbook against a scratch host at least quarterly. A backup that has
never been restored is a hypothesis, not a backup.

---

## 10. Quick Reference

| Task | Command |
|---|---|
| Full backup (local only) | `sudo ./scripts/backup-all.sh --local-only` |
| Full backup | `sudo ./scripts/backup-all.sh` |
| GoFaxServer DB only | `./scripts/backup-db.sh` |
| Portal DB only | `./scripts/backup-portal-db.sh` |
| Verify a backup set | `./scripts/verify-backup.sh` |
| Restore GoFaxServer DB | `gunzip -c backup.sql.gz \| psql -U fax -d fax` |
| Restore GoFaxServer DB (Docker) | `gunzip -c backup.sql.gz \| docker exec -i postgres psql -U fax -d fax` |
| Restore GoFaxServer `.env` | `cp ./backups/env/.env_TIMESTAMP ./.env` |
| Restore portal `.env` | `cp ./backups/portal-env/.env_TIMESTAMP ./portal/.env` |
| Restore FreeSWITCH (Path B) | `sudo tar xzf backup.tar.gz -C /etc/` |
| Restore FreeSWITCH (Path A) | `tar xzf backup.tar.gz -C ./volumes/` |
| Restore GoFaxServer config | See step 2 for Path A/B destinations |
| Restore portal DB/config | See steps 2 and 4 |
| Decrypt an artifact | `gpg --batch --passphrase-file F --decrypt file.gpg` |
| Check backups | `ls -lhR ./backups/` |

---

## 11. Troubleshooting

| Symptom | Cause / fix |
|---|---|
| `staging ... and completed ... are on different filesystems` | Set `BACKUP_STAGE_DIR` to a path on the same filesystem as `BACKUP_LOCAL_DIR`, or accept a non-atomic copy with `BACKUP_ALLOW_CROSS_DEVICE=true` |
| `another backup run is in progress` | A run is active, or a crashed run left `.backup.lock.d` behind — remove it |
| `refusing to overwrite ... (run id collision)` | Two runs landed in the same second; re-run the backup |
| `FTP upload not configured` | `BACKUP_MODE` is `ftp`/`both` but `FTP_HOST`/`FTP_USER`/`FTP_PASS` are not all set |
| Verification reports a checksum mismatch | The artifact was modified or truncated after publication — do not restore it; re-run the backup |
| Manifest says `status=partial` | A component failed during that run; the artifacts that did publish are valid, the set is not complete |
| `.env` retention suddenly shorter | Local copies now default to 7 days — set `BACKUP_KEEP_DAYS_ENV` / `BACKUP_KEEP_DAYS_PORTAL_ENV` (or `BACKUP_KEEP_DAYS`) to keep them longer |
| Local copies disappear and you expected history | The completed root is a landing zone for borg/rsync/ZFS; keep history in the snapshot repo, or raise `BACKUP_KEEP_DAYS` |
| Nothing is ever pruned | A retention key is set to `0`, which disables pruning for that component |
| Staging warning: "inside the completed backup root" | `BACKUP_STAGE_DIR` points inside `BACKUP_LOCAL_DIR` — your snapshot tool must exclude it (`--exclude`) or it will capture partial artifacts |
