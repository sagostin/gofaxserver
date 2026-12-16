#!/usr/bin/env bash
#
# backup-db.sh — Dump the gofaxserver PostgreSQL database.
#
# Usage:  ./scripts/backup-db.sh [backup_dir]
#
# Credentials come from .env in the project root (or the environment).
# The dump is staged, validated and checksummed before it is published into
# the completed backup directory. See scripts/backup-common.sh and BACKUP.md.
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/backup-common.sh
source "$SCRIPT_DIR/backup-common.sh"

backup_init
resolve_backup_paths db "${1:-}"
acquire_run_lock

require_cmd pg_dump gzip

DB_NAME="${POSTGRES_DB:-fax}"
DB_USER="${POSTGRES_USER:-fax}"
DB_HOST="${POSTGRES_HOST:-localhost}"
DB_PORT="${POSTGRES_PORT:-5432}"

[[ -n "${POSTGRES_PASSWORD:-}" ]] || die "POSTGRES_PASSWORD is not set (checked $PROJECT_ROOT/.env and the environment)"

NAME="${DB_NAME}_${RUN_ID}.sql.gz"
STAGED="$STAGE_DIR/.${NAME}.partial"

# ── Dump ────────────────────────────────────────────────────
log "dumping PostgreSQL database '${DB_NAME}' ..."

if ! PGPASSWORD="$POSTGRES_PASSWORD" pg_dump \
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
finalize_artifact db "$STAGED" "$NAME"
prune_backups db

manifest_append_status db ok
finish_run complete
log "done."
