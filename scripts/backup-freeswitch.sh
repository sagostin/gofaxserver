#!/usr/bin/env bash
#
# backup-freeswitch.sh — Archive the FreeSWITCH config to a timestamped tarball.
#
# Usage:  sudo ./scripts/backup-freeswitch.sh [backup_dir]
#
# Prefers /etc/freeswitch (host-service installs) and falls back to
# volumes/freeswitch (all-container installs); volumes/gateways is included
# automatically for the project layout. Override with FS_CONFIG_DIR.
# May need root/sudo to read /etc/freeswitch on host-service installs.
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/backup-common.sh
source "$SCRIPT_DIR/backup-common.sh"

backup_init
resolve_backup_paths freeswitch "${1:-}"
acquire_run_lock

require_cmd tar gzip

FS_CONFIG_DIR="${FS_CONFIG_DIR:-/etc/freeswitch}"
if [[ ! -d "$FS_CONFIG_DIR" && "$FS_CONFIG_DIR" == "/etc/freeswitch" && -d "$PROJECT_ROOT/volumes/freeswitch" ]]; then
  FS_CONFIG_DIR="$PROJECT_ROOT/volumes/freeswitch"
fi

[[ -d "$FS_CONFIG_DIR" ]] || die "FreeSWITCH config directory not found at $FS_CONFIG_DIR"

NAME="freeswitch_${RUN_ID}.tar.gz"
STAGED="$STAGE_DIR/.${NAME}.partial"

# ── Archive ─────────────────────────────────────────────────
log "archiving $FS_CONFIG_DIR ..."

TAR_ARGS=(-C "$(dirname "$FS_CONFIG_DIR")" "$(basename "$FS_CONFIG_DIR")")
if [[ "$FS_CONFIG_DIR" == "$PROJECT_ROOT/volumes/freeswitch" && -d "$PROJECT_ROOT/volumes/gateways" ]]; then
  log "including $PROJECT_ROOT/volumes/gateways"
  TAR_ARGS+=(-C "$PROJECT_ROOT/volumes" gateways)
fi

tar czf "$STAGED" "${TAR_ARGS[@]}"

validate_artifact "$STAGED" targz
finalize_artifact freeswitch "$STAGED" "$NAME"
prune_backups freeswitch

manifest_append_status freeswitch ok
finish_run complete
log "done."
