#!/bin/sh
# Build every file of a release. Publishes nothing.
set -eu
[ "$#" -eq 1 ] || { echo "Usage: packaging/release.sh output-directory" >&2; exit 2; }
root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
mkdir -p "$1"
out=$(CDPATH= cd -- "$1" && pwd)
cd "$root"
version=$(sed -n 's/^const version = "\(.*\)"$/\1/p' main.go)
date=$(git log -1 --format=%cI)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

for arch in amd64 arm64; do
    mkdir "$work/$arch"
    GOOS=linux GOARCH=$arch CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$work/$arch/beforeup" .
    cp LICENSE README.md "$work/$arch/"
    tar -C "$work/$arch" --sort=name --owner=0 --group=0 --numeric-owner --mtime="$date" -cf - beforeup LICENSE README.md | gzip -n9 >"$out/beforeup_${version}_linux_$arch.tar.gz"
    sh packaging/build-deb.sh "$arch" "$out"
done

mkdir "$work/windows"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$work/windows/beforeup.exe" .
cp LICENSE README.md "$work/windows/"
(cd "$work/windows" && python3 -m zipfile -c "$out/beforeup_${version}_windows_amd64.zip" beforeup.exe LICENSE README.md)
(cd "$out" && sha256sum beforeup_"$version"_* >SHA256SUMS && cat SHA256SUMS)
