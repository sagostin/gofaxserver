#!/usr/bin/env bash
#
# verify-backup.sh — Check a completed backup set before you rely on it.
#
# Usage:  ./scripts/verify-backup.sh [options] [backup_root]
#
# Verifies every published artifact (non-empty, checksum sidecar matches,
# container parses), reports the manifests written by backup-all.sh, and
# flags a backup root that has gone stale.
#
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/backup-common.sh
source "$SCRIPT_DIR/backup-common.sh"

usage() {
  cat <<'EOF'
Usage: verify-backup.sh [options] [backup_root]

Options:
  --run <run_id>          Only check artifacts belonging to this run
  --max-age-hours <n>     Warn when the newest artifact is older than n hours (default 26)
  --decrypt-test          Decrypt-test encrypted artifacts (default when a key/passphrase is available)
  --no-decrypt-test       Skip decrypt testing
  --strict                Treat warnings as failures
  --quiet                 Only print problems and the summary
  -h, --help              Show this help
EOF
}

RUN_FILTER=""
MAX_AGE_HOURS=26
QUIET="false"
STRICT="false"
DECRYPT_TEST="auto"
POSITIONAL=()

while [[ $# -gt 0 ]]; do
  case "$1" in
    --run)              RUN_FILTER="${2:?--run requires a run id}"; shift ;;
    --max-age-hours)    MAX_AGE_HOURS="${2:?--max-age-hours requires a number}"; shift ;;
    --decrypt-test)     DECRYPT_TEST="true" ;;
    --no-decrypt-test)  DECRYPT_TEST="false" ;;
    --strict)           STRICT="true" ;;
    --quiet)            QUIET="true" ;;
    -h|--help)          usage; exit 0 ;;
    -*)                 die "unknown option: $1 (try --help)" ;;
    *)                  POSITIONAL+=("$1") ;;
  esac
  shift
done

backup_init

ROOT="${BACKUP_LOCAL_DIR}"
if [[ ${#POSITIONAL[@]} -gt 0 ]]; then
  ROOT="${POSITIONAL[0]}"
fi
[[ -d "$ROOT" ]] || die "backup root not found: $ROOT"
ROOT="$(cd "$ROOT" && pwd)"

COMPONENTS=(db env freeswitch gofaxserver-config portal-db portal-env portal-config)

PROBLEMS=0
WARNINGS=0
CHECKED=0

report_ok()   { if [[ "$QUIET" != "true" ]]; then printf '  OK    %s\n' "$*"; fi; }
report_fail() { printf '  FAIL  %s\n' "$*" >&2; PROBLEMS=$((PROBLEMS + 1)); }
report_warn() { printf '  WARN  %s\n' "$*" >&2; WARNINGS=$((WARNINGS + 1)); }

file_mtime() {
  stat -c %Y "$1" 2>/dev/null || stat -f %m "$1" 2>/dev/null || echo 0
}

human_size() {
  local bytes="$1"
  awk -v b="$bytes" 'BEGIN {
    if (b >= 1048576) printf "%.1fM", b / 1048576;
    else if (b >= 1024) printf "%.1fK", b / 1024;
    else printf "%dB", b;
  }'
}

json_ok() {
  local file="$1"
  if command -v jq >/dev/null 2>&1; then
    jq -e . "$file" >/dev/null 2>&1
  elif command -v python3 >/dev/null 2>&1; then
    python3 -c 'import json,sys; json.load(open(sys.argv[1]))' "$file" >/dev/null 2>&1
  else
    return 0
  fi
}

can_decrypt_test() {
  command -v gpg >/dev/null 2>&1 || return 1
  if [[ "$BACKUP_GPG_MODE" == "recipient" ]]; then
    [[ -n "${BACKUP_GPG_RECIPIENT:-}" ]] || return 1
    gpg --list-secret-keys "$BACKUP_GPG_RECIPIENT" >/dev/null 2>&1 || return 1
    return 0
  fi
  [[ -n "${BACKUP_GPG_PASSPHRASE_FILE:-}" && -r "${BACKUP_GPG_PASSPHRASE_FILE}" ]]
}

decrypt_ok() {
  local file="$1"
  if [[ "$BACKUP_GPG_MODE" == "recipient" ]]; then
    gpg --batch --quiet --no-tty --decrypt "$file" >/dev/null 2>&1
  else
    gpg --batch --quiet --no-tty --passphrase-file "${BACKUP_GPG_PASSPHRASE_FILE:-}" --decrypt "$file" >/dev/null 2>&1
  fi
}

echo "== verify-backup =="
echo "root: $ROOT"
if [[ -n "$RUN_FILTER" ]]; then
  echo "run:  $RUN_FILTER"
else
  echo "run:  (all)"
fi
echo ""

NEWEST_MTIME=0
NOW="$(date +%s)"

for COMPONENT in "${COMPONENTS[@]}"; do
  DIR="$ROOT/$COMPONENT"
  if [[ ! -d "$DIR" ]]; then
    if [[ "$QUIET" != "true" ]]; then
      echo "$COMPONENT: (not present)"
    fi
    continue
  fi

  if [[ "$QUIET" != "true" ]]; then
    echo "$COMPONENT:"
  fi

  FOUND=0
  while IFS= read -r -d '' FILE; do
    BASE="$(basename "$FILE")"

    case "$BASE" in
      *.sha256) continue ;;
      *.partial)
        report_fail "$COMPONENT/$BASE — stray staging artifact in the completed tree"
        continue
        ;;
    esac

    if [[ -n "$RUN_FILTER" && "$BASE" != *"$RUN_FILTER"* ]]; then
      continue
    fi

    FOUND=1
    CHECKED=$((CHECKED + 1))

    SIZE="$(wc -c < "$FILE" | tr -d ' ')"
    if [[ "$SIZE" -eq 0 ]]; then
      report_fail "$COMPONENT/$BASE — empty file"
      continue
    fi

    MTIME="$(file_mtime "$FILE")"
    if [[ "$MTIME" -gt "$NEWEST_MTIME" ]]; then
      NEWEST_MTIME="$MTIME"
    fi

    SIDECAR="$FILE.sha256"
    if [[ ! -f "$SIDECAR" ]]; then
      report_fail "$COMPONENT/$BASE — missing checksum sidecar"
      continue
    fi

    EXPECTED="$(awk '{print $1}' "$SIDECAR")"
    ACTUAL="$(sha256_of "$FILE")"
    if [[ "$EXPECTED" != "$ACTUAL" ]]; then
      report_fail "$COMPONENT/$BASE — checksum mismatch (expected $EXPECTED, got $ACTUAL)"
      continue
    fi

    STATUS="checksum ok"

    case "$BASE" in
      *.sql.gz|*.tar.gz)
        if gzip -t "$FILE" 2>/dev/null; then
          STATUS="$STATUS, gzip ok"
        else
          report_fail "$COMPONENT/$BASE — corrupt gzip stream"
          continue
        fi
        ;;
      *.json)
        if json_ok "$FILE"; then
          STATUS="$STATUS, json ok"
        else
          report_fail "$COMPONENT/$BASE — invalid JSON"
          continue
        fi
        ;;
    esac

    case "$BASE" in
      *.gpg)
        if [[ "$DECRYPT_TEST" == "false" ]]; then
          STATUS="$STATUS, encrypted (not decrypt-tested)"
        elif can_decrypt_test; then
          if decrypt_ok "$FILE"; then
            STATUS="$STATUS, decrypt ok"
          else
            report_fail "$COMPONENT/$BASE — decryption failed"
            continue
          fi
        elif [[ "$DECRYPT_TEST" == "true" ]]; then
          report_fail "$COMPONENT/$BASE — decrypt test requested but no key/passphrase is available"
          continue
        else
          STATUS="$STATUS, encrypted (not decrypt-tested)"
        fi
        ;;
    esac

    report_ok "$COMPONENT/$BASE — $(human_size "$SIZE"), $STATUS"
  done < <(find "$DIR" -maxdepth 1 -type f -print0 2>/dev/null)

  if [[ "$FOUND" -eq 0 && "$QUIET" != "true" ]]; then
    echo "  (no artifacts$( [[ -n "$RUN_FILTER" ]] && printf ' for run %s' "$RUN_FILTER" ))"
  fi
done

# ── Manifests ───────────────────────────────────────────────
MANIFEST_DIR="$ROOT/manifests"
LATEST_COMPLETE=""
LATEST_COMPLETE_MTIME=0

if [[ -d "$MANIFEST_DIR" ]]; then
  echo ""
  echo "manifests:"
  while IFS= read -r -d '' MANIFEST; do
    BASE="$(basename "$MANIFEST")"
    RUN="${BASE%.tsv}"

    if [[ -n "$RUN_FILTER" && "$RUN" != "$RUN_FILTER" ]]; then
      continue
    fi

    STATUS="$(awk -F'\t' '$1 == "# status" { print $2 }' "$MANIFEST")"
    FINISHED="$(awk -F'\t' '$1 == "# finished" { print $2 }' "$MANIFEST")"
    ARTIFACTS="$(awk -F'\t' '$1 == "A"' "$MANIFEST" | wc -l | tr -d ' ')"
    SKIPPED="$(awk -F'\t' '$1 == "S" && $3 == "skip"' "$MANIFEST" | wc -l | tr -d ' ')"
    FAILED_ROWS="$(awk -F'\t' '$1 == "S" && $3 == "failed"' "$MANIFEST" | wc -l | tr -d ' ')"

    if [[ "$QUIET" != "true" || "$STATUS" != "complete" || "$FAILED_ROWS" -gt 0 ]]; then
      printf '  %s  status=%s artifacts=%s skipped=%s failed=%s finished=%s\n' \
        "$RUN" "${STATUS:-unknown}" "$ARTIFACTS" "$SKIPPED" "$FAILED_ROWS" "${FINISHED:-unknown}"
    fi

    if [[ "$STATUS" != "complete" ]]; then
      report_warn "run $RUN is marked ${STATUS:-unknown}"
    fi
    if [[ "$FAILED_ROWS" -gt 0 ]]; then
      report_warn "run $RUN recorded $FAILED_ROWS failed component(s)"
    fi

    while IFS=$'\t' read -r KIND COMPONENT NAME SIZE DIGEST ENCRYPTED; do
      [[ "$KIND" == "A" ]] || continue
      [[ -n "$NAME" ]] || continue
      if [[ ! -f "$ROOT/$COMPONENT/$NAME" ]]; then
        report_fail "manifest $RUN references a missing artifact: $COMPONENT/$NAME"
      fi
    done < "$MANIFEST"

    if [[ "$STATUS" == "complete" ]]; then
      MTIME="$(file_mtime "$MANIFEST")"
      if [[ "$MTIME" -gt "$LATEST_COMPLETE_MTIME" ]]; then
        LATEST_COMPLETE_MTIME="$MTIME"
        LATEST_COMPLETE="$RUN"
      fi
    fi
  done < <(find "$MANIFEST_DIR" -maxdepth 1 -type f -name '*.tsv' -print0 2>/dev/null)

  if [[ -n "$LATEST_COMPLETE" && "$QUIET" != "true" ]]; then
    AGE_HOURS=$(( (NOW - LATEST_COMPLETE_MTIME) / 3600 ))
    echo "  latest complete run: $LATEST_COMPLETE (${AGE_HOURS}h ago)"
  fi
fi

# ── Staleness ───────────────────────────────────────────────
if [[ "$NEWEST_MTIME" -gt 0 ]]; then
  AGE_HOURS=$(( (NOW - NEWEST_MTIME) / 3600 ))
  if [[ "$AGE_HOURS" -gt "$MAX_AGE_HOURS" ]]; then
    report_warn "newest artifact is ${AGE_HOURS}h old (threshold: ${MAX_AGE_HOURS}h) — is the backup job still running?"
  fi
fi

# ── Summary ─────────────────────────────────────────────────
echo ""
if [[ "$PROBLEMS" -gt 0 ]]; then
  echo "verify-backup: $CHECKED artifact(s) checked, $PROBLEMS problem(s), $WARNINGS warning(s)"
  exit 1
fi
if [[ "$STRICT" == "true" && "$WARNINGS" -gt 0 ]]; then
  echo "verify-backup: $CHECKED artifact(s) checked, 0 problems, $WARNINGS warning(s) (--strict)"
  exit 1
fi
echo "verify-backup: $CHECKED artifact(s) checked, 0 problems, $WARNINGS warning(s)"
