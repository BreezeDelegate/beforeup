#!/bin/sh
# Build a native Debian package without publishing or installing anything.
set -eu
if [ "$#" -ne 2 ]; then
    echo "Usage: packaging/build-deb.sh amd64|arm64 output-directory" >&2
    exit 2
fi
arch=$1
case "$arch" in
    amd64|arm64) ;;
    *) echo "Unsupported architecture: $arch" >&2; exit 2 ;;
esac
out=$2
command -v go >/dev/null 2>&1 || { echo "Go is required to build BeforeUp" >&2; exit 2; }
command -v dpkg-deb >/dev/null 2>&1 || { echo "dpkg-deb is required" >&2; exit 2; }
root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
mkdir -p "$out"
out=$(CDPATH= cd -- "$out" && pwd)
umask 022
work=$(mktemp -d "$out/.beforeup-deb.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT HUP INT TERM
mkdir -p "$work/package/DEBIAN" "$work/package/usr/bin" "$work/package/usr/share/doc/beforeup"
(cd "$root" && GOOS=linux GOARCH="$arch" CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$work/package/usr/bin/beforeup" .)
version=$(sed -n 's/^const version = "\([^" ]*\)".*$/\1/p' "$root/main.go")
[ -n "$version" ] || { echo "Cannot read version from main.go" >&2; exit 2; }
debversion=$version
case "$debversion" in
    *[!0-9a-zA-Z.~+:-]*|'') echo "Invalid Debian package version" >&2; exit 2;;
esac
cat > "$work/package/DEBIAN/control" <<EOF
Package: beforeup
Version: $debversion
Section: utils
Priority: optional
Architecture: $arch
Maintainer: BreezeDelegate
Homepage: https://github.com/BreezeDelegate/beforeup
Description: Show what docker compose up will do before you run it
 BeforeUp lists the containers that would be created or recreated, the
 reasons, the data that would be lost and what would make up fail.
 It only reads. Docker Compose 2.20 or newer is required.
EOF
install -m 644 "$root/README.md" "$work/package/usr/share/doc/beforeup/README"
install -m 644 "$root/LICENSE" "$work/package/usr/share/doc/beforeup/copyright"
dpkg-deb --root-owner-group --build "$work/package" "$out/beforeup_${debversion}_${arch}.deb" >/dev/null
printf '%s\n' "$out/beforeup_${debversion}_${arch}.deb"
