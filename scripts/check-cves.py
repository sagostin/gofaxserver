#!/usr/bin/env python3
"""Check the source pins in the FreeSWITCH image against known vulnerabilities.

Image scanners only see Debian packages, so they miss FreeSWITCH, sofia-sip and
spandsp, which are compiled from pinned commits. This looks each pin up in:

  - OSV (https://osv.dev), by commit
  - the project's own GitHub security advisories, by version

Exit status: 0 = clean, 1 = vulnerable, 2 = the check itself failed.
Accepted findings go in .github/cve-ignore.txt. Standard library only.
"""
import datetime
import json
import os
import re
import subprocess
import sys
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
IGNORE = ROOT / ".github/cve-ignore.txt"
PINS = [  # name, GitHub repo, file, pattern capturing the commit
    ("FreeSWITCH", "signalwire/freeswitch", "examples/freeswitch/Dockerfile", r"^ARG FS_COMMIT=([0-9a-f]{40})$"),
    ("sofia-sip", "freeswitch/sofia-sip", "examples/freeswitch/Dockerfile", r"^ARG SOFIA_COMMIT=([0-9a-f]{40})$"),
    ("spandsp", "freeswitch/spandsp", "packaging/spandsp/build-deb.sh", r"^SPANDSP_COMMIT=\$\{SPANDSP_COMMIT:-([0-9a-f]{40})\}"),
]


def fetch(url, body=None):
    headers = {"User-Agent": "cve-check", "Accept": "application/json"}
    token = os.environ.get("GITHUB_TOKEN")
    if token and url.startswith("https://api.github.com/"):
        headers["Authorization"] = f"Bearer {token}"
    data = json.dumps(body).encode() if body is not None else None
    with urllib.request.urlopen(urllib.request.Request(url, data, headers), timeout=30) as r:
        return json.load(r)


def parse(version):
    return tuple(int(n) for n in version.split("."))


def release_tags(repo):
    """{version tuple: commit} for every vX.Y.Z tag."""
    out = subprocess.run(["git", "ls-remote", "--tags", f"https://github.com/{repo}"],
                         check=True, capture_output=True, text=True, timeout=60).stdout
    tags = {}
    for line in out.splitlines():
        # An annotated tag is followed by a ^{} line holding the real commit.
        m = re.fullmatch(r"([0-9a-f]{40})\trefs/tags/v(\d+\.\d+\.\d+)(?:\^\{\})?", line)
        if m:
            tags[parse(m[2])] = m[1]
    return tags


def affected(version, spec):
    """Is version inside a range such as '<= 1.11.1' or '>= 1.10.0, < 1.11.2'?

    Anything unreadable counts as affected, so it gets looked at."""
    ops = {"<": version.__lt__, "<=": version.__le__, ">": version.__gt__,
           ">=": version.__ge__, "=": version.__eq__, "": version.__eq__}
    parts = [p.strip() for p in (spec or "").split(",")]
    for part in parts:
        m = re.fullmatch(r"(<=|>=|<|>|=|)\s*v?(\d+\.\d+\.\d+)", part)
        if not m:
            return True
        if not ops[m[1]](parse(m[2])):
            return False
    return True


def osv(commit):
    found, page = {}, None
    while True:
        body = {"commit": commit, **({"page_token": page} if page else {})}
        reply = fetch("https://api.osv.dev/v1/query", body)
        for v in reply.get("vulns", []):
            if not v.get("withdrawn"):
                cve = next((i for i in [v["id"], *v.get("aliases", [])] if i.startswith("CVE-")), v["id"])
                found[cve] = (v.get("summary") or v.get("details", "").split("\n")[0], f"https://osv.dev/vulnerability/{v['id']}")
        page = reply.get("next_page_token")
        if not page:
            return found


def advisories(repo, version):
    found, page = {}, 1
    while True:
        batch = fetch(f"https://api.github.com/repos/{repo}/security-advisories?state=published&per_page=100&page={page}")
        for a in batch:
            if any(affected(version, v.get("vulnerable_version_range")) for v in a["vulnerabilities"] or [{}]):
                found[a["cve_id"] or a["ghsa_id"]] = (f"[{a['severity']}] {a['summary']}", a["html_url"])
        if len(batch) < 100:
            return found
        page += 1


def ignored():
    """{id: reason}; entries past their date no longer count."""
    out = {}
    for n, line in enumerate(IGNORE.read_text().splitlines() if IGNORE.exists() else [], 1):
        if not line.strip() or line.startswith("#"):
            continue
        m = re.fullmatch(r"(\S+)\s+until=(\d{4}-\d\d-\d\d)\s+(\S.*)", line)
        if not m:
            raise ValueError(f"{IGNORE.name}:{n}: expected 'ID until=YYYY-MM-DD reason'")
        if datetime.date.fromisoformat(m[2]) >= datetime.date.today():
            out[m[1]] = f"{m[3]} (until {m[2]})"
    return out


def main():
    accepted, vulnerable, lines = ignored(), False, []
    for name, repo, file, pattern in PINS:
        m = re.search(pattern, (ROOT / file).read_text(), re.M)
        if not m:
            raise ValueError(f"no {name} commit found in {file}")
        commit, tags = m[1], release_tags(repo)
        version = max((v for v, c in tags.items() if c == commit), default=None)
        if version is None:
            raise ValueError(f"{name} pin {commit} is not a release tag, so advisories can't be matched")
        text, latest = ".".join(map(str, version)), max(tags)
        lines.append(f"### {name} {text}")
        if latest > version:
            lines.append(f"- Newer release available: {'.'.join(map(str, latest))}")
        found = {**osv(commit), **advisories(repo, version)}
        for cve, (summary, url) in sorted(found.items()):
            if cve in accepted:
                lines.append(f"- Accepted: {cve} — {accepted[cve]}")
            else:
                vulnerable = True
                lines.append(f"- **VULNERABLE: {cve}** {summary} — {url}")
        if not found:
            lines.append("- No known vulnerabilities")
        lines.append("")
    report = "\n".join(lines)
    print(report)
    if os.environ.get("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as f:
            f.write(report + "\n")
    return int(vulnerable)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as e:  # never let a broken check look like a clean one
        print(f"check failed: {type(e).__name__}: {e}", file=sys.stderr)
        sys.exit(2)
