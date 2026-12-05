#!/usr/bin/env bash
# Install, inspect or remove the cactusTrade watcher (R95) on Docker Desktop.
#   deploy/watcher/watcher.sh install | status | logs | summary | stop | uninstall
# Secrets (the owner creates them; never in the repository):
#   ~/.config/cactustrade-watcher/claude_token   `claude setup-token` output (Claude Code OAuth token)
#   ~/.config/cactustrade-watcher/github_token   a GitHub fine-grained token: this repository, Contents read/write
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
export REPO="$(cd "$HERE/../.." && pwd)"
export WATCHER_SECRETS="${WATCHER_SECRETS:-$HOME/.config/cactustrade-watcher}"
export GIT_AUTHOR_NAME="$(git -C "$REPO" config user.name || echo cactustrade-watcher)"
export GIT_AUTHOR_EMAIL="$(git -C "$REPO" config user.email || echo watcher@localhost)"
dc() { docker compose -f "$HERE/compose.yml" "$@"; }

case "${1:-}" in
  install)
    mkdir -p "$REPO/.watcher" "$WATCHER_SECRETS"; chmod 700 "$WATCHER_SECRETS"
    for s in claude_token github_token; do
      if [[ ! -s "$WATCHER_SECRETS/$s" ]]; then
        echo "missing $WATCHER_SECRETS/$s — create it first (see the header of this script)"; exit 1
      fi
      chmod 600 "$WATCHER_SECRETS/$s"
    done
    dc up -d --build
    dc ps ;;
  status) dc ps; [[ -f "$REPO/.watcher/runs.log" ]] && tail -5 "$REPO/.watcher/runs.log" || true ;;
  logs) dc logs --tail 100 -f ;;
  summary) ls -1t "$REPO/.watcher/summaries"/*.md 2>/dev/null | head -1 | xargs -r cat ;;
  stop) dc stop ;;
  uninstall) dc down ;;
  *) sed -n 2,7p "$0"; exit 2 ;;
esac
