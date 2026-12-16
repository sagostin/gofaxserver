#!/usr/bin/env bash
#
# backup-common.sh — shared helpers for the gofaxserver backup scripts.
#
# Sourced by every backup-*.sh script; never executed directly.
#
# On-disk layout:
#   $BACKUP_STAGE_DIR/<run_id>/<component>/   in-progress artifacts (never snapshotted)
#   $BACKUP_LOCAL_DIR/<component>/            completed artifacts (borg / snapshot target)
#   $BACKUP_LOCAL_DIR/manifests/<run_id>.tsv  written last; marks a finished run
#
# Artifacts are built in staging, validated, optionally encrypted, checksummed,
# and only then renamed into the completed tree, so a snapshot tool watching
# $BACKUP_LOCAL_DIR never sees a partial or corrupt file.
#

BACKUP_COMMON_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SCRIPT_DIR="$BACKUP_COMMON_DIR"
PROJECT_ROOT="$(cd "$BACKUP_COMMON_DIR/.." && pwd)"

# ── Logging ─────────────────────────────────────────────────

log()  { printf '[%s] %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$*"; }
warn() { printf '[%s] WARNING: %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$*" >&2; }
die()  { printf '[%s] ERROR: %s\n' "$(date '+%Y-%m-%d %H:%M:%S')" "$*" >&2; exit 1; }

var_is_set() { eval "[[ -n \"\${${1}+x}\" ]]"; }

require_cmd() {
  local c
  for c in "$@"; do
    command -v "$c" >/dev/null 2>&1 || die "required command not found: $c"
  done
}

ensure_dir() {
  local dir="$1" mode="${2:-700}"
  mkdir -p "$dir"
  chmod "$mode" "$dir" 2>/dev/null || true
}

# ── Environment loading ─────────────────────────────────────

# load_env_file <path> — source a .env without clobbering values that were
# already present in the caller's environment (cron/systemd overrides win).
load_env_file() {
  local file="$1"
  [[ -f "$file" ]] || return 0

  local line key
  local -a keys=()
  while IFS= read -r line || [[ -n "$line" ]]; do
    [[ "$line" =~ ^[[:space:]]*(export[[:space:]]+)?([A-Za-z_][A-Za-z0-9_]*)= ]] || continue
    keys+=("${BASH_REMATCH[2]}")
  done < "$file"

  local -a saved_names=() saved_vals=()
  local i
  if [[ ${#keys[@]} -gt 0 ]]; then
    for key in "${keys[@]}"; do
      if var_is_set "$key"; then
        saved_names+=("$key")
        saved_vals+=("${!key}")
      fi
    done
  fi

  set -a
  # shellcheck disable=SC1090
  source "$file"
  set +a

  if [[ ${#saved_names[@]} -gt 0 ]]; then
    for i in "${!saved_names[@]}"; do
      printf -v "${saved_names[$i]}" '%s' "${saved_vals[$i]}"
      export "${saved_names[$i]}"
    done
  fi
}

# ── Configuration ───────────────────────────────────────────

validate_backup_config() {
  case "$BACKUP_MODE" in
    local|ftp|both) ;;
    *) die "BACKUP_MODE must be local, ftp or both (got '$BACKUP_MODE')" ;;
  esac

  case "$BACKUP_ENCRYPT" in
    none|gpg) ;;
    *) die "BACKUP_ENCRYPT must be none or gpg (got '$BACKUP_ENCRYPT')" ;;
  esac

  case "$BACKUP_GPG_MODE" in
    symmetric|recipient) ;;
    *) die "BACKUP_GPG_MODE must be symmetric or recipient (got '$BACKUP_GPG_MODE')" ;;
  esac
}

backup_init() {
  load_env_file "$PROJECT_ROOT/.env"

  BACKUP_MODE="${BACKUP_MODE:-}"
  if [[ -z "$BACKUP_MODE" ]]; then
    if [[ -n "${FTP_HOST:-}" && -n "${FTP_USER:-}" && -n "${FTP_PASS:-}" ]]; then
      BACKUP_MODE="both"
      BACKUP_MODE_LEGACY="true"
    else
      BACKUP_MODE="local"
    fi
  fi

  BACKUP_ENCRYPT="${BACKUP_ENCRYPT:-none}"
  BACKUP_GPG_MODE="${BACKUP_GPG_MODE:-symmetric}"
  BACKUP_LOCAL_DIR="${BACKUP_LOCAL_DIR:-$PROJECT_ROOT/backups}"
  BACKUP_MANIFEST="${BACKUP_MANIFEST:-true}"
  BACKUP_LOCK="${BACKUP_LOCK:-true}"
  BACKUP_KEEP_DAYS="${BACKUP_KEEP_DAYS:-}"

  validate_backup_config

  if [[ "${BACKUP_MODE_LEGACY:-false}" == "true" && "${BACKUP_ORCHESTRATED:-false}" != "true" ]]; then
    warn "FTP credentials are set and BACKUP_MODE is unset — uploading to FTP. Set BACKUP_MODE=local to keep backups on disk only."
  fi
}

# ── Path resolution ─────────────────────────────────────────

fs_id() {
  stat -c %d "$1" 2>/dev/null || stat -f %d "$1" 2>/dev/null
}

# resolve_backup_paths <component> [final_dir]
resolve_backup_paths() {
  local component="$1" arg="${2:-}"

  ensure_dir "$BACKUP_LOCAL_DIR" 700
  BACKUP_LOCAL_DIR="$(cd "$BACKUP_LOCAL_DIR" && pwd)"

  local final_dir="${arg:-$BACKUP_LOCAL_DIR/$component}"
  ensure_dir "$final_dir" 700
  FINAL_DIR="$(cd "$final_dir" && pwd)"
  COMPONENT="$component"

  if [[ -z "${BACKUP_ROOT:-}" ]]; then
    if [[ "$FINAL_DIR" == "$BACKUP_LOCAL_DIR" || "$FINAL_DIR" == "$BACKUP_LOCAL_DIR"/* ]]; then
      BACKUP_ROOT="$BACKUP_LOCAL_DIR"
    else
      BACKUP_ROOT="$(dirname "$FINAL_DIR")"
    fi
  fi
  ensure_dir "$BACKUP_ROOT" 700
  BACKUP_ROOT="$(cd "$BACKUP_ROOT" && pwd)"
  MANIFEST_DIR="$BACKUP_ROOT/manifests"

  RUN_ID="${BACKUP_RUN_ID:-$(date +%Y%m%d_%H%M%S)}"
  RUN_STARTED_ISO="${BACKUP_RUN_STARTED:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"

  local stage_root
  if [[ -n "${BACKUP_STAGE_DIR:-}" ]]; then
    stage_root="$BACKUP_STAGE_DIR"
  elif [[ "$FINAL_DIR" == "$BACKUP_LOCAL_DIR" || "$FINAL_DIR" == "$BACKUP_LOCAL_DIR"/* ]]; then
    stage_root="${BACKUP_LOCAL_DIR}.staging"
  else
    stage_root="$(dirname "$FINAL_DIR")/.$(basename "$FINAL_DIR").staging"
    warn "staging directory $stage_root sits beside $FINAL_DIR — make sure your snapshot tool excludes it"
  fi
  ensure_dir "$stage_root" 700
  STAGE_ROOT="$(cd "$stage_root" && pwd)"
  STAGE_DIR="$STAGE_ROOT/$RUN_ID/$component"
  ensure_dir "$STAGE_DIR" 700
  STAGE_MANIFEST="$STAGE_ROOT/$RUN_ID/manifest.tsv"

  if [[ "$STAGE_ROOT" == "$BACKUP_LOCAL_DIR" || "$STAGE_ROOT" == "$BACKUP_LOCAL_DIR"/* ]]; then
    if [[ "${BACKUP_ORCHESTRATED:-false}" != "true" ]]; then
      warn "staging directory $STAGE_ROOT is inside the completed backup root $BACKUP_LOCAL_DIR — your snapshot tool must exclude it or it will capture partial artifacts"
    fi
  fi

  local sdev fdev
  sdev="$(fs_id "$STAGE_DIR")"
  fdev="$(fs_id "$FINAL_DIR")"
  if [[ -n "$sdev" && -n "$fdev" && "$sdev" != "$fdev" ]]; then
    if [[ "${BACKUP_ALLOW_CROSS_DEVICE:-false}" == "true" ]]; then
      warn "staging ($STAGE_DIR) and completed ($FINAL_DIR) are on different filesystems — publishing copies instead of renaming and is not atomic"
    else
      die "staging ($STAGE_DIR) and completed ($FINAL_DIR) are on different filesystems; set BACKUP_STAGE_DIR to a path on the same filesystem as $FINAL_DIR, or BACKUP_ALLOW_CROSS_DEVICE=true to accept a non-atomic copy"
    fi
  fi
}

# ── Locking ─────────────────────────────────────────────────

acquire_run_lock() {
  [[ "${BACKUP_LOCK:-true}" == "true" ]] || return 0
  if [[ "${BACKUP_LOCK_HELD:-false}" == "true" || "${BACKUP_ORCHESTRATED:-false}" == "true" ]]; then
    return 0
  fi

  ensure_dir "$BACKUP_ROOT" 700

  if command -v flock >/dev/null 2>&1; then
    local lockfile="$BACKUP_ROOT/.backup.lock"
    exec 9>"$lockfile" || die "cannot open lock file $lockfile"
    if ! flock -n 9; then
      die "another backup run is in progress (lock: $lockfile)"
    fi
  else
    BACKUP_LOCK_DIR="$BACKUP_ROOT/.backup.lock.d"
    if ! mkdir "$BACKUP_LOCK_DIR" 2>/dev/null; then
      die "another backup run is in progress (lock: $BACKUP_LOCK_DIR — remove it if the previous run crashed)"
    fi
    trap 'rmdir "$BACKUP_LOCK_DIR" 2>/dev/null || true' EXIT
  fi

  BACKUP_LOCK_HELD="true"
  export BACKUP_LOCK_HELD
}

# ── Artifact helpers ────────────────────────────────────────

sha256_of() {
  local file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$file" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$file" | awk '{print $1}'
  else
    openssl dgst -sha256 "$file" | awk '{print $NF}'
  fi
}

file_size() {
  wc -c < "$1" | tr -d ' '
}

secure_delete() {
  local file="$1"
  [[ -e "$file" ]] || return 0
  if command -v shred >/dev/null 2>&1; then
    shred -u "$file" 2>/dev/null || rm -f "$file"
  else
    rm -f "$file"
  fi
}

gpg_encrypt_file() {
  local in="$1" out="$2"
  require_cmd gpg

  local -a args=(--batch --yes --quiet --no-tty --output "$out")
  if [[ "$BACKUP_GPG_MODE" == "recipient" ]]; then
    [[ -n "${BACKUP_GPG_RECIPIENT:-}" ]] || die "BACKUP_GPG_RECIPIENT is required when BACKUP_GPG_MODE=recipient"
    args+=(--encrypt --recipient "$BACKUP_GPG_RECIPIENT")
    if [[ -n "${BACKUP_GPG_KEYRING:-}" ]]; then
      args+=(--keyring "$BACKUP_GPG_KEYRING")
    fi
  else
    local pf="${BACKUP_GPG_PASSPHRASE_FILE:-}"
    [[ -n "$pf" ]] || die "BACKUP_GPG_PASSPHRASE_FILE is required when BACKUP_ENCRYPT=gpg"
    [[ -r "$pf" ]] || die "passphrase file is not readable: $pf"
    local perms
    perms="$(stat -c %a "$pf" 2>/dev/null || stat -f %Lp "$pf" 2>/dev/null || true)"
    if [[ -n "$perms" && "$perms" != "600" && "$perms" != "400" ]]; then
      warn "passphrase file $pf is mode $perms; 600 or 400 is recommended"
    fi
    args+=(--symmetric --cipher-algo AES256 --passphrase-file "$pf")
  fi

  gpg "${args[@]}" "$in" || die "gpg encryption failed for $in"
  [[ -s "$out" ]] || die "gpg produced an empty artifact for $in"
}

validate_artifact() {
  local file="$1" kind="$2"
  case "$kind" in
    gz)
      gzip -t "$file" 2>/dev/null || die "corrupt gzip stream: $file"
      ;;
    targz)
      gzip -t "$file" 2>/dev/null || die "corrupt gzip stream: $file"
      tar tzf "$file" >/dev/null 2>&1 || die "corrupt tar archive: $file"
      ;;
    json)
      if command -v jq >/dev/null 2>&1; then
        jq -e . "$file" >/dev/null 2>&1 || die "invalid JSON: $file"
      elif command -v python3 >/dev/null 2>&1; then
        python3 -c 'import json,sys; json.load(open(sys.argv[1]))' "$file" || die "invalid JSON: $file"
      fi
      ;;
    file)
      ;;
    *)
      die "unknown artifact kind: $kind"
      ;;
  esac
}

# finalize_artifact <component> <staged_file> <final_basename>
finalize_artifact() {
  local component="$1" staged="$2" name="$3"

  [[ -f "$staged" ]] || die "internal error: staged artifact missing: $staged"
  [[ -s "$staged" ]] || die "refusing to publish an empty artifact: $staged"

  local out="$staged" final_name="$name" encrypted="no"
  if [[ "$BACKUP_ENCRYPT" == "gpg" ]]; then
    gpg_encrypt_file "$staged" "${staged}.gpg"
    secure_delete "$staged"
    out="${staged}.gpg"
    final_name="${name}.gpg"
    encrypted="yes"
  fi

  local digest size
  digest="$(sha256_of "$out")"
  size="$(file_size "$out")"
  chmod 600 "$out" 2>/dev/null || true
  sync "$out" 2>/dev/null || true

  if [[ -e "$FINAL_DIR/$final_name" ]]; then
    local existing
    existing="$(sha256_of "$FINAL_DIR/$final_name")"
    if [[ "$existing" == "$digest" ]]; then
      log "already published (identical content): $FINAL_DIR/$final_name"
      secure_delete "$out"
      if [[ ! -f "$FINAL_DIR/${final_name}.sha256" ]]; then
        local sidecar="$STAGE_DIR/${final_name}.sha256"
        printf '%s  %s\n' "$digest" "$final_name" > "$sidecar"
        chmod 600 "$sidecar" 2>/dev/null || true
        mv -f "$sidecar" "$FINAL_DIR/${final_name}.sha256"
      fi
      manifest_append_artifact "$component" "$final_name" "$size" "$digest" "$encrypted"
      return 0
    fi
    die "refusing to overwrite $FINAL_DIR/$final_name with different content (run id collision — re-run the backup)"
  fi

  local sidecar="$STAGE_DIR/${final_name}.sha256"
  printf '%s  %s\n' "$digest" "$final_name" > "$sidecar"
  chmod 600 "$sidecar" 2>/dev/null || true

  mv -f "$out" "$FINAL_DIR/$final_name"
  mv -f "$sidecar" "$FINAL_DIR/${final_name}.sha256"

  manifest_append_artifact "$component" "$final_name" "$size" "$digest" "$encrypted"

  if [[ "$encrypted" == "yes" ]]; then
    log "published $FINAL_DIR/$final_name ($size bytes, encrypted)"
  else
    log "published $FINAL_DIR/$final_name ($size bytes)"
  fi
}

# ── Manifest ────────────────────────────────────────────────

manifest_append_artifact() {
  [[ "${BACKUP_MANIFEST:-true}" == "true" ]] || return 0
  local component="$1" name="$2" size="$3" digest="$4" encrypted="$5"
  ensure_dir "$(dirname "$STAGE_MANIFEST")" 700
  printf 'A\t%s\t%s\t%s\t%s\t%s\n' "$component" "$name" "$size" "$digest" "$encrypted" >> "$STAGE_MANIFEST"
  chmod 600 "$STAGE_MANIFEST" 2>/dev/null || true
}

manifest_append_status() {
  [[ "${BACKUP_MANIFEST:-true}" == "true" ]] || return 0
  local component="$1" status="$2" detail="${3:-}"
  ensure_dir "$(dirname "$STAGE_MANIFEST")" 700
  printf 'S\t%s\t%s\t%s\n' "$component" "$status" "$detail" >> "$STAGE_MANIFEST"
  chmod 600 "$STAGE_MANIFEST" 2>/dev/null || true
}

# manifest_publish <status> — the completion marker for a run.
manifest_publish() {
  [[ "${BACKUP_MANIFEST:-true}" == "true" ]] || return 0
  local status="$1"
  ensure_dir "$MANIFEST_DIR" 700

  local tmp="$STAGE_ROOT/$RUN_ID/manifest.published.tsv"
  {
    printf '# gofaxserver backup manifest v1\n'
    printf '# run_id\t%s\n' "$RUN_ID"
    printf '# host\t%s\n' "$(hostname 2>/dev/null || echo unknown)"
    printf '# started\t%s\n' "${RUN_STARTED_ISO:-unknown}"
    printf '# finished\t%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    printf '# mode\t%s\n' "$BACKUP_MODE"
    printf '# encrypt\t%s\n' "$BACKUP_ENCRYPT"
    printf '# status\t%s\n' "$status"
    if [[ -f "$STAGE_MANIFEST" ]]; then
      cat "$STAGE_MANIFEST"
    fi
  } > "$tmp"
  chmod 600 "$tmp" 2>/dev/null || true
  mv -f "$tmp" "$MANIFEST_DIR/$RUN_ID.tsv"
  log "manifest written: $MANIFEST_DIR/$RUN_ID.tsv ($status)"
}

stage_cleanup_run() {
  if [[ "${BACKUP_ORCHESTRATED:-false}" == "true" ]]; then
    return 0
  fi
  if [[ -n "${STAGE_ROOT:-}" && -n "${RUN_ID:-}" && -d "$STAGE_ROOT/$RUN_ID" ]]; then
    rm -rf "$STAGE_ROOT/$RUN_ID"
  fi
}

# finish_run <status> — standalone scripts publish their own manifest and
# clean staging; backup-all.sh does both for the whole run.
finish_run() {
  local status="${1:-complete}"
  if [[ "${BACKUP_ORCHESTRATED:-false}" != "true" ]]; then
    manifest_publish "$status"
    stage_cleanup_run
  fi
}

# ── Retention ───────────────────────────────────────────────

# Local copies are a landing zone for the snapshot tool (borg, rsync, ZFS),
# so they are short-lived by default. Long-term history belongs in the
# snapshot repository.
DEFAULT_KEEP_DAYS=7

# keep_days <component> — per-type key, else BACKUP_KEEP_DAYS, else 7.
# 0 disables pruning for that component.
keep_days() {
  local component="$1"
  local key=""

  case "$component" in
    db)                 key=BACKUP_KEEP_DAYS_DB ;;
    env)                key=BACKUP_KEEP_DAYS_ENV ;;
    freeswitch)         key=BACKUP_KEEP_DAYS_FS ;;
    gofaxserver-config) key=BACKUP_KEEP_DAYS_CONFIG ;;
    portal-db)          key=BACKUP_KEEP_DAYS_PORTAL_DB ;;
    portal-env)         key=BACKUP_KEEP_DAYS_PORTAL_ENV ;;
    portal-config)      key=BACKUP_KEEP_DAYS_PORTAL_CONFIG ;;
    manifests)          key=BACKUP_KEEP_DAYS_MANIFEST ;;
    staging)            key=BACKUP_STAGE_KEEP_DAYS ;;
    *)                  key="" ;;
  esac

  local value=""
  if [[ -n "$key" ]] && var_is_set "$key"; then
    value="${!key}"
  elif [[ "$component" != "staging" && -n "${BACKUP_KEEP_DAYS:-}" ]]; then
    value="$BACKUP_KEEP_DAYS"
  fi

  if [[ ! "$value" =~ ^[0-9]+$ ]]; then
    value="$DEFAULT_KEEP_DAYS"
  fi
  printf '%s\n' "$value"
}

prune_pattern_for() {
  case "$1" in
    db|portal-db)                  printf '*.sql.gz*\n' ;;
    env|portal-env)                printf '.env_*\n' ;;
    freeswitch)                    printf 'freeswitch_*.tar.gz*\n' ;;
    gofaxserver-config|portal-config) printf 'config_*.json*\n' ;;
    *) die "no prune pattern for component $1" ;;
  esac
}

prune_backups() {
  local component="$1"
  local pattern keep pruned
  pattern="$(prune_pattern_for "$component")"
  keep="$(keep_days "$component")"
  if [[ "$keep" == "0" ]]; then
    log "$component retention disabled (keep 0 days) — nothing pruned"
    return 0
  fi
  pruned="$(find "$FINAL_DIR" -maxdepth 1 -type f -name "$pattern" -mtime "+$keep" -print -delete 2>/dev/null | wc -l | tr -d ' ')"
  if [[ "${pruned:-0}" -gt 0 ]]; then
    log "pruned $pruned $component backup(s) older than $keep days"
  fi
}

prune_manifests() {
  [[ -d "${MANIFEST_DIR:-}" ]] || return 0
  local keep pruned
  keep="$(keep_days manifests)"
  if [[ "$keep" == "0" ]]; then
    return 0
  fi
  pruned="$(find "$MANIFEST_DIR" -maxdepth 1 -type f -name '*.tsv' -mtime "+$keep" -print -delete 2>/dev/null | wc -l | tr -d ' ')"
  if [[ "${pruned:-0}" -gt 0 ]]; then
    log "pruned $pruned manifest(s) older than $keep days"
  fi
}

prune_staging() {
  [[ -n "${STAGE_ROOT:-}" && -d "$STAGE_ROOT" ]] || return 0
  local keep
  keep="$(keep_days staging)"
  if [[ "$keep" == "0" ]]; then
    return 0
  fi
  find "$STAGE_ROOT" -mindepth 1 -maxdepth 1 -type d -mtime "+$keep" -exec rm -rf {} + 2>/dev/null || true
}
