#!/usr/bin/env bash
# Renders the docs site's screenshots from your real postr setup, headless:
# the tour (five tabs) and every theme, each in light and dark, as webp.
#
#   scripts/shots/render.sh [OUT]     OUT defaults to ../postr-docs/public/shots
#
# Needs tmux and uv. Uses your logins and data read-only; the Queue shot runs
# on a scratch copy of the queue with one old post marked held. SHOT_CWD is
# the folder the app opens in (default: your home), THEMES picks themes.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
out=${1:-$root/../postr-docs/public/shots}
themes=${THEMES:-default catppuccin gruvbox nord mono nkapila}
export SHOT_CWD=${SHOT_CWD:-$HOME}
for t in tmux uv go; do command -v $t >/dev/null || { echo "needs $t" >&2; exit 1; }; done

tmp=$(mktemp -d)
trap 'tmux -L postrshot kill-server 2>/dev/null || true; rm -rf "$tmp"' EXIT
mkdir -p "$out/tour" "$out/themes"

# no commit in the header: the shots show the release, not a dirty tree
ver=$(git -C "$root" describe --tags --abbrev=0 2>/dev/null || echo dev)
(cd "$root" && go build -buildvcs=false -ldflags "-X main.version=$ver" -o "$tmp/postr" ./cmd/postr)

# a copy of the queue with the oldest posted job held as a duplicate, which
# sorts last in the Queue tab (G jumps to it); tokens stay behind
cfg=${POSTR_HOME:-$HOME/.config/postr}
mkdir -p "$tmp/held"
for f in queue.json settings.json history.jsonl paused.json; do
  [ -f "$cfg/$f" ] && cp "$cfg/$f" "$tmp/held/"
done
uv run -q python -I - "$tmp/held/queue.json" <<'PY'
import json, sys
p = sys.argv[1]
jobs = json.load(open(p))
done = sorted((j for j in jobs if j.get("status") == "done"), key=lambda j: j.get("at", ""))
if done:
    j = done[0]
    j["status"], j["duplicate"], j["results"] = "failed", True, {}
    j["errors"] = {j["spec"]["targets"][0]: "held as a duplicate: the same caption is already live on this account"}
json.dump(jobs, open(p, "w"), indent=2)
PY

shot() { # name mode theme [keys...]
  local name=$1 mode=$2 theme=$3; shift 3
  [ -n "$only" ] && [ "$only" != "$name" ] && return 0
  local bg='#161618' fg='#EBEBEC'
  [ "$mode" = light ] && bg='#FAF8F8' fg='#2B2B2B'
  SHOT_BG=$bg SHOT_FG=$fg POSTR_THEME=$theme uv run -q "$here/tuishot.py" "$tmp/postr" 158 42 "$tmp/shot.png" "$@" >/dev/null
  uv run -q --with pillow python -I -c 'import sys; from PIL import Image; Image.open(sys.argv[1]).save(sys.argv[2], "WEBP", quality=88, method=6)' \
    "$tmp/shot.png" "$out/$name-$mode.webp"
  echo "$out/$name-$mode.webp"
}

only=${ONLY:-}  # e.g. ONLY=tour/queue renders just that one
for mode in light dark; do
  shot tour/home "$mode" nkapila
  shot tour/settings "$mode" nkapila 7
  shot tour/lanes "$mode" nkapila L
  shot tour/calendar "$mode" nkapila c
  POSTR_HOME=$tmp/held shot tour/queue "$mode" nkapila 5 G
  for t in $themes; do shot "themes/$t" "$mode" "$t"; done
done
