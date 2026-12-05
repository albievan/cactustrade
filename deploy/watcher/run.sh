#!/usr/bin/env bash
# The watcher's loop: one Claude Code pass every WATCH_INTERVAL_S seconds (default 3600).
# State (heartbeat, a log per pass, the 6-hourly summaries) lives in /state, which is the
# repository's .watcher/ folder on the host (git-ignored).
set -uo pipefail
STATE=/state
INTERVAL="${WATCH_INTERVAL_S:-3600}"

if [[ "${1:-}" == health ]]; then
  # Healthy while a pass started within the interval plus an hour.
  [[ -f $STATE/heartbeat ]] || exit 1
  age=$(( $(date -u +%s) - $(cat "$STATE/heartbeat") ))
  (( age < INTERVAL + 3600 ))
  exit
fi

: "${REPO:?REPO, the host path of the repository, is required}"
mkdir -p "$STATE/runs" "$STATE/summaries"
[[ -s /run/secrets/claude_token ]] || { echo "missing secret claude_token"; exit 1; }
export CLAUDE_CODE_OAUTH_TOKEN="$(cat /run/secrets/claude_token)"
git config --global --add safe.directory "$REPO"
git config --global user.name "${GIT_AUTHOR_NAME:-cactustrade-watcher}"
git config --global user.email "${GIT_AUTHOR_EMAIL:-watcher@localhost}"
if [[ -s /run/secrets/github_token ]]; then
  git config --global credential.helper \
    '!f() { echo username=x-access-token; echo "password=$(cat /run/secrets/github_token)"; }; f'
fi
cd "$REPO" || exit 1
# web/node_modules is a Linux volume here (the host's holds macOS binaries).
[[ -f web/node_modules/.modules.yaml ]] || pnpm -C web install --frozen-lockfile

while true; do
  date -u +%s >"$STATE/heartbeat"
  ts=$(date -u +%Y%m%dT%H%M%SZ)
  echo "$ts pass started"
  timeout 55m claude -p "$(cat /watcher/prompt.md)" \
    --settings /watcher/settings.json --permission-mode acceptEdits \
    --output-format text >"$STATE/runs/$ts.log" 2>&1
  rc=$?
  echo "$ts exit=$rc" | tee -a "$STATE/runs.log"
  ls -1t "$STATE/runs" | tail -n +200 | sed "s#^#$STATE/runs/#" | xargs -r rm -f
  sleep "$INTERVAL"
done
