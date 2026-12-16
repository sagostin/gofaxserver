#!/usr/bin/env bash
#
# backup-env.sh — Snapshot the gofaxserver root .env file.
#
# Usage:  ./scripts/backup-env.sh [backup_dir]
#
# The snapshot is staged and checksummed before it is published into the
# completed backup directory. See scripts/backup-common.sh and BACKUP.md.
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/backup-common.sh
source "$SCRIPT_DIR/backup-common.sh"

backup_init
resolve_backup_paths env "${1:-}"
acquire_run_lock

ENV_FILE="$PROJECT_ROOT/.env"
[[ -f "$ENV_FILE" ]] || die ".env not found at $ENV_FILE"

NAME=".env_${RUN_ID}"
STAGED="$STAGE_DIR/${NAME}.partial"

# ── Copy ────────────────────────────────────────────────────
cp "$ENV_FILE" "$STAGED"
chmod 600 "$STAGED"

validate_artifact "$STAGED" file
finalize_artifact env "$STAGED" "$NAME"
prune_backups env

manifest_append_status env ok
finish_run complete
log "done."
