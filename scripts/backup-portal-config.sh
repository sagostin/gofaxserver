#!/usr/bin/env bash
#
# backup-portal-config.sh — Snapshot the optional Fax Portal config.json.
#
# Usage:  ./scripts/backup-portal-config.sh [backup_dir]
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/backup-common.sh
source "$SCRIPT_DIR/backup-common.sh"

backup_init

PORTAL_DIR="${PORTAL_DIR:-$PROJECT_ROOT/portal}"
PORTAL_ENV_FILE="${PORTAL_ENV_FILE:-$PORTAL_DIR/.env}"
load_env_file "$PORTAL_ENV_FILE"

resolve_backup_paths portal-config "${1:-}"
acquire_run_lock

CONFIG_FILE="${PORTAL_CONFIG:-$PORTAL_DIR/config.json}"
[[ -f "$CONFIG_FILE" ]] || die "Fax Portal config not found at $CONFIG_FILE"

NAME="config_${RUN_ID}.json"
STAGED="$STAGE_DIR/.${NAME}.partial"

# ── Copy ────────────────────────────────────────────────────
cp "$CONFIG_FILE" "$STAGED"
chmod 600 "$STAGED"

validate_artifact "$STAGED" json
finalize_artifact portal-config "$STAGED" "$NAME"
prune_backups portal-config

manifest_append_status portal-config ok
finish_run complete
log "done."
