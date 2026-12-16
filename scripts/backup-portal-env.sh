#!/usr/bin/env bash
#
# backup-portal-env.sh — Snapshot the Fax Portal .env file.
#
# Usage:  ./scripts/backup-portal-env.sh [backup_dir]
#
# This file carries PORTAL_ENCRYPTION_KEY and PORTAL_SESSION_SECRET; a portal
# database restored without it is undecryptable. See BACKUP.md.
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/backup-common.sh
source "$SCRIPT_DIR/backup-common.sh"

backup_init

PORTAL_DIR="${PORTAL_DIR:-$PROJECT_ROOT/portal}"
PORTAL_ENV_FILE="${PORTAL_ENV_FILE:-$PORTAL_DIR/.env}"
load_env_file "$PORTAL_ENV_FILE"

resolve_backup_paths portal-env "${1:-}"
acquire_run_lock

[[ -f "$PORTAL_ENV_FILE" ]] || die "Fax Portal .env not found at $PORTAL_ENV_FILE"

NAME=".env_${RUN_ID}"
STAGED="$STAGE_DIR/${NAME}.partial"

# ── Copy ────────────────────────────────────────────────────
cp "$PORTAL_ENV_FILE" "$STAGED"
chmod 600 "$STAGED"

validate_artifact "$STAGED" file
finalize_artifact portal-env "$STAGED" "$NAME"
prune_backups portal-env

manifest_append_status portal-env ok
finish_run complete
log "done."
