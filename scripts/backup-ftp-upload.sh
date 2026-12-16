#!/usr/bin/env bash
#
# backup-ftp-upload.sh — Upload a completed backup directory's contents to FTP.
#
# Usage:  ./scripts/backup-ftp-upload.sh <local_backup_dir> [remote_subdir]
#
# Reads FTP_HOST, FTP_USER, FTP_PASS, FTP_PORT, FTP_REMOTE_DIR and FTP_TLS
# from .env (or the environment). Credentials are handed to curl through a
# 0600 config file, never on the command line.
#
# Only completed artifacts are uploaded: backup-all.sh publishes into the
# backup root before it uploads, and staging never lives under that root.
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/backup-common.sh
source "$SCRIPT_DIR/backup-common.sh"

backup_init

LOCAL_DIR="${1:?Usage: backup-ftp-upload.sh <local_backup_dir> [remote_subdir]}"
REMOTE_SUBDIR="${2:-}"

# ── Validate FTP config ────────────────────────────────────
if [[ -z "${FTP_HOST:-}" || -z "${FTP_USER:-}" || -z "${FTP_PASS:-}" ]]; then
  echo "SKIP: FTP upload not configured (set FTP_HOST, FTP_USER, FTP_PASS in .env)" >&2
  exit 0
fi

[[ -d "$LOCAL_DIR" ]] || die "local directory not found: $LOCAL_DIR"

require_cmd curl

FTP_TLS="${FTP_TLS:-false}"
case "$FTP_TLS" in
  false|explicit|implicit) ;;
  true) FTP_TLS="explicit" ;;
  *) die "FTP_TLS must be false, explicit or implicit (got '$FTP_TLS')" ;;
esac

SCHEME="ftp"
DEFAULT_PORT=21
if [[ "$FTP_TLS" == "implicit" ]]; then
  SCHEME="ftps"
  DEFAULT_PORT=990
fi

FTP_PORT="${FTP_PORT:-$DEFAULT_PORT}"
FTP_REMOTE_DIR="${FTP_REMOTE_DIR:-/backups}"
FTP_CONNECT_TIMEOUT="${FTP_CONNECT_TIMEOUT:-30}"

REMOTE_PATH="$FTP_REMOTE_DIR"
if [[ -n "$REMOTE_SUBDIR" ]]; then
  REMOTE_PATH="${FTP_REMOTE_DIR%/}/${REMOTE_SUBDIR}"
fi

# ── Credentials off the command line ───────────────────────
CURL_CFG_DIR="$(mktemp -d)"
chmod 700 "$CURL_CFG_DIR"
CURL_CFG="$CURL_CFG_DIR/curl.conf"
trap 'rm -rf "$CURL_CFG_DIR"' EXIT

escape_curl() {
  printf '%s' "$1" | sed -e 's/\\/\\\\/g' -e 's/"/\\"/g'
}

printf 'user = "%s:%s"\n' "$(escape_curl "$FTP_USER")" "$(escape_curl "$FTP_PASS")" > "$CURL_CFG"
chmod 600 "$CURL_CFG"

CURL_ARGS=(--silent --show-error --config "$CURL_CFG" --ftp-create-dirs --connect-timeout "$FTP_CONNECT_TIMEOUT")
if [[ "$FTP_TLS" == "explicit" ]]; then
  CURL_ARGS+=(--ssl-reqd)
fi

# ── Upload ─────────────────────────────────────────────────
log "uploading $LOCAL_DIR to ${SCHEME}://${FTP_HOST}:${FTP_PORT}${REMOTE_PATH}/ ..."

UPLOADED=0
FAILED=0

# Include hidden .env snapshots and handle empty directories cleanly.
shopt -s nullglob dotglob
for FILE in "$LOCAL_DIR"/*; do
  [[ -f "$FILE" ]] || continue

  BASENAME="$(basename "$FILE")"
  REMOTE_URL="${SCHEME}://${FTP_HOST}:${FTP_PORT}${REMOTE_PATH}/${BASENAME}"

  if curl "${CURL_ARGS[@]}" --upload-file "$FILE" "$REMOTE_URL"; then
    echo "  ✓ $BASENAME"
    UPLOADED=$((UPLOADED + 1))
  else
    echo "  ✗ $BASENAME (upload failed)" >&2
    FAILED=$((FAILED + 1))
  fi
done
shopt -u nullglob dotglob

log "FTP upload complete: $UPLOADED uploaded, $FAILED failed."

if [[ "$FAILED" -gt 0 ]]; then
  exit 1
fi
