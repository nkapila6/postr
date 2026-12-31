#!/bin/sh
# Install postr (the CLI and app) and postr-gui (the window) from the latest
# GitHub release.
#   curl -fsSL https://raw.githubusercontent.com/nkapila6/postr/main/install.sh | sh
# POSTR_VERSION=v0.0.1 picks a release, POSTR_INSTALL_DIR picks where it goes
# (default ~/.local/bin).
set -eu

repo="nkapila6/postr"
dir="${POSTR_INSTALL_DIR:-$HOME/.local/bin}"

case "$(uname -s)" in
Darwin) os=darwin ;;
Linux) os=linux ;;
*) echo "postr: no build for $(uname -s), try: go install github.com/$repo/cmd/postr@latest" >&2; exit 1 ;;
esac
case "$(uname -m)" in
arm64 | aarch64) arch=arm64 ;;
x86_64 | amd64) arch=amd64 ;;
*) echo "postr: no build for $(uname -m)" >&2; exit 1 ;;
esac

if [ -n "${POSTR_VERSION:-}" ]; then
	base="https://github.com/$repo/releases/download/$POSTR_VERSION"
else
	base="https://github.com/$repo/releases/latest/download"
fi
file="postr_${os}_${arch}.tar.gz"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

echo "downloading $file"
curl -fsSL "$base/$file" -o "$tmp/$file"
curl -fsSL "$base/checksums.txt" -o "$tmp/checksums.txt"

# check the download against the release's checksums
want="$(grep " $file\$" "$tmp/checksums.txt" | cut -d' ' -f1)"
if command -v sha256sum >/dev/null 2>&1; then
	got="$(sha256sum "$tmp/$file" | cut -d' ' -f1)"
else
	got="$(shasum -a 256 "$tmp/$file" | cut -d' ' -f1)"
fi
if [ -z "$want" ] || [ "$want" != "$got" ]; then
	echo "postr: checksum mismatch for $file, not installing" >&2
	exit 1
fi

tar -xzf "$tmp/$file" -C "$tmp"
mkdir -p "$dir"
install -m 755 "$tmp/postr" "$dir/postr"
echo "installed $("$dir/postr" --version) to $dir/postr"
# releases before v0.0.8 have no window
if [ -f "$tmp/postr-gui" ]; then
	install -m 755 "$tmp/postr-gui" "$dir/postr-gui"
	echo "installed postr-gui to $dir/postr-gui (open it with: postr gui)"
fi

case ":$PATH:" in
*":$dir:"*) ;;
*) echo "add $dir to your PATH to run it as postr" ;;
esac
