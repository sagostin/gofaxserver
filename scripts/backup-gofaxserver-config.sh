#!/usr/bin/env bash
#
# backup-gofaxserver-config.sh — Snapshot the gofaxserver config.json.
#
# Usage:  sudo ./scripts/backup-gofaxserver-config.sh [backup_dir]
#
# Prefers /etc/gofaxserver/config.json and falls back to ./config.json.
# Override with GOFAXSERVER_CONFIG.
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/backup-common.sh
source "$SCRIPT_DIR/backup-common.sh"

backup_init
resolve_backup_paths gofaxserver-config "${1:-}"
acquire_run_lock

GOFAXSERVER_CONFIG="${GOFAXSERVER_CONFIG:-/etc/gofaxserver/config.json}"
if [[ ! -f "$GOFAXSERVER_CONFIG" && "$GOFAXSERVER_CONFIG" == "/etc/gofaxserver/config.json" && -f "$PROJECT_ROOT/config.json" ]]; then
  GOFAXSERVER_CONFIG="$PROJECT_ROOT/config.json"
fi

[[ -f "$GOFAXSERVER_CONFIG" ]] || die "gofaxserver config not found at $GOFAXSERVER_CONFIG"

NAME="config_${RUN_ID}.json"
STAGED="$STAGE_DIR/.${NAME}.partial"

# ── Copy ────────────────────────────────────────────────────
cp "$GOFAXSERVER_CONFIG" "$STAGED"
chmod 600 "$STAGED"

validate_artifact "$STAGED" json
finalize_artifact gofaxserver-config "$STAGED" "$NAME"
prune_backups gofaxserver-config

manifest_append_status gofaxserver-config ok
finish_run complete
log "done."
