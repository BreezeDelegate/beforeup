#!/bin/sh
# Install the latest BeforeUp release for Linux.
# BEFOREUP_VERSION=0.5.0 picks a version, BEFOREUP_DIR=/usr/local/bin a folder.
set -eu
repo=https://github.com/BreezeDelegate/beforeup
dir=${BEFOREUP_DIR:-$HOME/.local/bin}
fail() { echo "beforeup: $1" >&2; exit 1; }

[ "$(uname -s)" = Linux ] || fail "this script is for Linux. For Windows, see $repo/releases/latest"
case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) fail "no download for $(uname -m). Try: go install github.com/BreezeDelegate/beforeup@latest" ;;
esac
if command -v curl >/dev/null 2>&1; then
    get() { curl -fsSL "$1"; }
    latest() { curl -fsSLI -o /dev/null -w '%{url_effective}' "$repo/releases/latest"; }
elif command -v wget >/dev/null 2>&1; then
    get() { wget -qO- "$1"; }
    latest() { wget -qO- "https://api.github.com/repos/BreezeDelegate/beforeup/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p'; }
else
    fail "curl or wget is required"
fi

version=${BEFOREUP_VERSION:-$(latest)}
version=${version##*/}
version=${version#v}
[ -n "$version" ] || fail "could not find the latest version"
url=${BEFOREUP_URL:-$repo/releases/download/v$version}
file=beforeup_${version}_linux_$arch.tar.gz

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
get "$url/$file" >"$work/$file" || fail "could not download $file"
get "$url/SHA256SUMS" >"$work/SHA256SUMS" || fail "could not download the checksums"
(cd "$work" && grep "  $file\$" SHA256SUMS | sha256sum -c - >/dev/null 2>&1) || fail "the checksum of $file is wrong, nothing was installed"
tar -xzf "$work/$file" -C "$work" beforeup
mkdir -p "$dir"
cp "$work/beforeup" "$dir/.beforeup.new"
chmod 755 "$dir/.beforeup.new"
mv "$dir/.beforeup.new" "$dir/beforeup"
echo "BeforeUp $("$dir/beforeup" version) installed in $dir"
case ":$PATH:" in *":$dir:"*) ;; *) echo "Add $dir to your PATH to run it from anywhere." ;; esac
