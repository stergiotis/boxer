#!/bin/sh
# Unpack the Apalache release quint runs, where quint looks for it.
#
#   sh <path>/install-apalache.sh     (from a spec directory, after npm ci)
#
# quint (through 0.35.0) unpacks its own download with node-tar 7. The
# lockfiles override tar to 8, which fixes the node-tar advisories and which
# that code cannot use. quint downloads nothing when the release is already
# there. Does nothing on a second run.
set -eu

version=0.62.4
sha256=8ac8488422c30d552735bae11b92a2d014d8e02e8608702acc08f9a2d8a9abb2

wanted=$(node -p 'require("@informalsystems/quint/dist/src/apalache.js").DEFAULT_APALACHE_VERSION_TAG')
if [ "$wanted" != "$version" ]; then
    echo "install-apalache: quint runs Apalache $wanted, this script pins $version; update version and sha256" >&2
    exit 1
fi

dist="${QUINT_HOME:-$HOME/.quint}/apalache-dist-$version"
[ ! -x "$dist/apalache/bin/apalache-mc" ] || exit 0

mkdir -p "$dist"
tmp=$(mktemp -d "$dist/unpack.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
curl -fsSL --retry 3 -o "$tmp/apalache.tgz" \
    "https://github.com/apalache-mc/apalache/releases/download/v$version/apalache.tgz"
echo "$sha256  $tmp/apalache.tgz" | sha256sum -c - >&2
tar -xzf "$tmp/apalache.tgz" -C "$tmp"
rm -rf "$dist/apalache"
mv "$tmp/apalache" "$dist/apalache"
