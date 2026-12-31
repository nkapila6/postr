#!/bin/sh
# Build the release archives: postr and postr-gui for macOS and Linux.
#   scripts/release.sh v0.0.8 [outdir]
# Writes postr_<os>_<arch>.tar.gz and checksums.txt. Run from a clean tree so
# the commit in the binaries is the tagged one.
set -eu

v="${1:?usage: scripts/release.sh vX.Y.Z [outdir]}"
out="${2:-dist}"
ld="-s -w -X main.version=${v#v}"

rm -rf "$out"
mkdir -p "$out"
for t in darwin/arm64 darwin/amd64 linux/amd64 linux/arm64; do
	os=${t%/*}
	arch=${t#*/}
	w="$out/$os-$arch"
	mkdir -p "$w"
	GOOS=$os GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "$ld" -o "$w/postr" ./cmd/postr
	GOOS=$os GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags "$ld" -o "$w/postr-gui" ./cmd/postr-gui
	cp README.md "$w/"
	tar -czf "$out/postr_${os}_${arch}.tar.gz" -C "$w" postr postr-gui README.md
	echo "built $os/$arch"
done
(cd "$out" && shasum -a 256 postr_*.tar.gz > checksums.txt)
cat "$out/checksums.txt"
