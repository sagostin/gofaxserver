#!/usr/bin/env bash
#
# backup-portal-db.sh — Dump the Fax Portal PostgreSQL database.
#
# Usage:  ./scripts/backup-portal-db.sh [backup_dir]
#
# Reads PORTAL_DB_* from portal/.env when present, or from the environment.
# The dump is staged, validated and checksummed before it is published into
# the completed backup directory. See scripts/backup-common.sh and BACKUP.md.
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/backup-common.sh
source "$SCRIPT_DIR/backup-common.sh"

backup_init

PORTAL_DIR="${PORTAL_DIR:-$PROJECT_ROOT/portal}"
PORTAL_ENV_FILE="${PORTAL_ENV_FILE:-$PORTAL_DIR/.env}"
load_env_file "$PORTAL_ENV_FILE"

resolve_backup_paths portal-db "${1:-}"
acquire_run_lock

require_cmd pg_dump gzip

DB_NAME="${PORTAL_DB_NAME:-gofaxportal}"
DB_USER="${PORTAL_DB_USER:-gofaxportal}"
DB_HOST="${PORTAL_DB_HOST:-127.0.0.1}"
DB_PORT="${PORTAL_DB_PORT:-5433}"

[[ -n "${PORTAL_DB_PASSWORD:-}" ]] || die "PORTAL_DB_PASSWORD is not set (checked $PORTAL_ENV_FILE and the environment)"

NAME="${DB_NAME}_${RUN_ID}.sql.gz"
STAGED="$STAGE_DIR/.${NAME}.partial"

# ── Dump ────────────────────────────────────────────────────
log "dumping Fax Portal PostgreSQL database '${DB_NAME}' ..."

if ! PGPASSWORD="$PORTAL_DB_PASSWORD" pg_dump \
      -h "$DB_HOST" \
      -p "$DB_PORT" \
      -U "$DB_USER" \
      -d "$DB_NAME" \
      --no-owner \
      --no-privileges \
      --clean \
      --if-exists \
      --format=plain \
      | gzip -c > "$STAGED"; then
  rm -f "$STAGED"
  die "pg_dump failed for database '${DB_NAME}'"
fi

validate_artifact "$STAGED" gz
finalize_artifact portal-db "$STAGED" "$NAME"
prune_backups portal-db

manifest_append_status portal-db ok
finish_run complete
log "done."
