#!/usr/bin/env bash
#
# backup-all.sh — Run every applicable backup, publish a completed set, then
# optionally upload it and verify it.
#
# Usage:  sudo ./scripts/backup-all.sh [options] [backup_root]
#
# Artifacts are staged outside the completed backup root and only renamed into
# it once they are complete, validated and checksummed — so a snapshot tool
# (borg, rsync, ZFS) watching the backup root never captures a partial file.
#
# FTP upload is opt-in: set BACKUP_MODE=ftp or both. The default is local.
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/backup-common.sh
source "$SCRIPT_DIR/backup-common.sh"

usage() {
  cat <<'EOF'
Usage: backup-all.sh [options] [backup_root]

Options:
  --local-only, --no-ftp   Never upload to FTP (same as BACKUP_MODE=local)
  --ftp                    Upload to FTP when credentials are configured
  --dir <path>             Completed backup root (default: BACKUP_LOCAL_DIR)
  --stage-dir <path>       Staging root (default: <backup_root>.staging)
  --encrypt <none|gpg>     Override BACKUP_ENCRYPT
  --keep-days <n>          Override BACKUP_KEEP_DAYS
  --no-verify              Skip the post-run verify pass
  --no-lock                Disable the run lock
  -h, --help               Show this help
EOF
}

OPT_DIR=""
OPT_STAGE=""
OPT_ENCRYPT=""
OPT_MODE=""
OPT_KEEP=""
OPT_VERIFY=""
OPT_LOCK=""
POSITIONAL=()

while [[ $# -gt 0 ]]; do
  case "$1" in
    --local-only|--no-ftp) OPT_MODE="local" ;;
    --ftp)                 OPT_MODE="both" ;;
    --dir)                 OPT_DIR="${2:?--dir requires a path}"; shift ;;
    --stage-dir)           OPT_STAGE="${2:?--stage-dir requires a path}"; shift ;;
    --encrypt)             OPT_ENCRYPT="${2:?--encrypt requires none|gpg}"; shift ;;
    --keep-days)           OPT_KEEP="${2:?--keep-days requires a number}"; shift ;;
    --no-verify)           OPT_VERIFY="false" ;;
    --no-lock)             OPT_LOCK="false" ;;
    -h|--help)             usage; exit 0 ;;
    -*)                    die "unknown option: $1 (try --help)" ;;
    *)                     POSITIONAL+=("$1") ;;
  esac
  shift
done

backup_init

if [[ ${#POSITIONAL[@]} -gt 0 ]]; then
  BACKUP_LOCAL_DIR="${POSITIONAL[0]}"
fi
if [[ -n "$OPT_DIR" ]]; then
  BACKUP_LOCAL_DIR="$OPT_DIR"
fi
if [[ -n "$OPT_STAGE" ]]; then
  BACKUP_STAGE_DIR="$OPT_STAGE"
fi
if [[ -n "$OPT_MODE" ]]; then
  BACKUP_MODE="$OPT_MODE"
fi
if [[ -n "$OPT_ENCRYPT" ]]; then
  BACKUP_ENCRYPT="$OPT_ENCRYPT"
fi
if [[ -n "$OPT_KEEP" ]]; then
  BACKUP_KEEP_DAYS="$OPT_KEEP"
fi
if [[ -n "$OPT_LOCK" ]]; then
  BACKUP_LOCK="$OPT_LOCK"
fi
BACKUP_VERIFY_AFTER="${OPT_VERIFY:-${BACKUP_VERIFY_AFTER:-true}}"

validate_backup_config

BACKUP_RUN_ID="$(date +%Y%m%d_%H%M%S)"
BACKUP_RUN_STARTED="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
export BACKUP_RUN_ID BACKUP_RUN_STARTED

resolve_backup_paths db "$BACKUP_LOCAL_DIR/db"

# Children reload .env but must not undo CLI overrides, so export the
# effective configuration (load_env_file never clobbers exported values).
export BACKUP_ROOT BACKUP_LOCAL_DIR STAGE_ROOT STAGE_MANIFEST RUN_ID RUN_STARTED_ISO
export BACKUP_MODE BACKUP_ENCRYPT BACKUP_GPG_MODE BACKUP_MANIFEST BACKUP_LOCK
if [[ -n "${BACKUP_STAGE_DIR:-}" ]]; then
  export BACKUP_STAGE_DIR
fi
if [[ -n "${BACKUP_KEEP_DAYS:-}" ]]; then
  export BACKUP_KEEP_DAYS
fi

acquire_run_lock

export BACKUP_ORCHESTRATED=true

echo "============================================"
echo "  GoFaxServer — Full Backup"
echo "  $(date)"
echo "  run:    $RUN_ID"
echo "  mode:   $BACKUP_MODE (encrypt: $BACKUP_ENCRYPT)"
echo "  stage:  $STAGE_ROOT"
echo "  output: $BACKUP_ROOT"
echo "============================================"
echo ""

FAILED=0
declare -a FAILED_COMPONENTS=()

run_component() {
  local label="$1" component="$2" script="$3" reason="$4"
  echo "── $label ──"
  if [[ -n "$reason" ]]; then
    echo "SKIP: $reason"
    manifest_append_status "$component" skip "$reason"
    echo ""
    return 0
  fi
  if "$SCRIPT_DIR/$script" "$BACKUP_LOCAL_DIR/$component"; then
    echo ""
  else
    echo "WARNING: $component backup failed!" >&2
    manifest_append_status "$component" failed "see log"
    FAILED=$((FAILED + 1))
    FAILED_COMPONENTS+=("$component")
    echo ""
  fi
}

PORTAL_DIR="${PORTAL_DIR:-$PROJECT_ROOT/portal}"
PORTAL_ENV_FILE="${PORTAL_ENV_FILE:-$PORTAL_DIR/.env}"
PORTAL_CONFIG="${PORTAL_CONFIG:-$PORTAL_DIR/config.json}"

PORTAL_PRESENT="false"
if [[ -f "$PORTAL_ENV_FILE" || -f "$PORTAL_CONFIG" ]]; then
  PORTAL_PRESENT="true"
fi

run_component "[1/7] PostgreSQL database" db backup-db.sh ""
run_component "[2/7] Environment file (.env)" env backup-env.sh ""
run_component "[3/7] FreeSWITCH configs" freeswitch backup-freeswitch.sh ""
run_component "[4/7] GoFaxServer config" gofaxserver-config backup-gofaxserver-config.sh ""

if [[ "$PORTAL_PRESENT" != "true" ]]; then
  run_component "[5/7] Fax Portal database" portal-db backup-portal-db.sh "Fax Portal runtime config not found"
else
  run_component "[5/7] Fax Portal database" portal-db backup-portal-db.sh ""
fi

if [[ ! -f "$PORTAL_ENV_FILE" ]]; then
  run_component "[6/7] Fax Portal environment (.env)" portal-env backup-portal-env.sh "Fax Portal .env not found at $PORTAL_ENV_FILE"
else
  run_component "[6/7] Fax Portal environment (.env)" portal-env backup-portal-env.sh ""
fi

if [[ ! -f "$PORTAL_CONFIG" ]]; then
  run_component "[7/7] Fax Portal config" portal-config backup-portal-config.sh "Optional Fax Portal config not found at $PORTAL_CONFIG"
else
  run_component "[7/7] Fax Portal config" portal-config backup-portal-config.sh ""
fi

# ── Retention ───────────────────────────────────────────────
prune_manifests
prune_staging

# ── Manifest (completion marker) ────────────────────────────
if [[ "$FAILED" -gt 0 ]]; then
  manifest_publish partial
else
  manifest_publish complete
fi

# ── Verify ──────────────────────────────────────────────────
VERIFY_FAILED=0
if [[ "$BACKUP_VERIFY_AFTER" == "true" ]]; then
  echo "── [verify] Checking the published backup set ──"
  if "$SCRIPT_DIR/verify-backup.sh" --quiet --run "$RUN_ID" "$BACKUP_ROOT"; then
    :
  else
    echo "WARNING: verification reported problems with the published set!" >&2
    VERIFY_FAILED=1
  fi
  echo ""
fi

# ── FTP upload (opt-in) ─────────────────────────────────────
FTP_FAILED=0
if [[ "$BACKUP_MODE" == "ftp" || "$BACKUP_MODE" == "both" ]]; then
  echo "── [FTP] Uploading backups ──"
  if [[ -z "${FTP_HOST:-}" || -z "${FTP_USER:-}" || -z "${FTP_PASS:-}" ]]; then
    echo "SKIP: BACKUP_MODE=$BACKUP_MODE but FTP_HOST/FTP_USER/FTP_PASS are not all set." >&2
  else
    for SUBDIR in db env freeswitch gofaxserver-config portal-db portal-env portal-config manifests; do
      DIR="$BACKUP_ROOT/$SUBDIR"
      [[ -d "$DIR" ]] || continue
      if "$SCRIPT_DIR/backup-ftp-upload.sh" "$DIR" "$SUBDIR"; then
        :
      else
        echo "WARNING: FTP upload of $SUBDIR failed!" >&2
        FTP_FAILED=$((FTP_FAILED + 1))
      fi
    done
  fi
  echo ""
else
  echo "── [FTP] Skipped (BACKUP_MODE=$BACKUP_MODE) ──"
  echo ""
fi

# ── Staging cleanup ─────────────────────────────────────────
# On failure the staging tree is kept for diagnosis; prune_staging() removes
# it once it ages past BACKUP_STAGE_KEEP_DAYS.
if [[ "$FAILED" -eq 0 && -d "$STAGE_ROOT/$RUN_ID" ]]; then
  rm -rf "$STAGE_ROOT/$RUN_ID"
fi

echo "============================================"
if [[ "$FAILED" -gt 0 || "$VERIFY_FAILED" -gt 0 || "$FTP_FAILED" -gt 0 ]]; then
  echo "  Completed with problems:"
  if [[ "$FAILED" -gt 0 ]]; then
    echo "    backup failures: ${FAILED_COMPONENTS[*]}"
  fi
  if [[ "$VERIFY_FAILED" -gt 0 ]]; then
    echo "    verification:    failed"
  fi
  if [[ "$FTP_FAILED" -gt 0 ]]; then
    echo "    FTP uploads:     $FTP_FAILED subdirectory upload(s) failed"
  fi
  echo "============================================"
  exit 1
fi
echo "  All backups completed successfully."
echo "============================================"
