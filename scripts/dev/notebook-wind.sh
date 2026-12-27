#!/bin/bash
# notebook-wind.sh — compute the sample notebook `wind` again.
#
# `wind` reads the committed NOAA GFS 10 m wind forecast
# (public/thestack/imzero2/egui2/demo/gfsdemo/gfs-10m-wind-2026100700.grib2)
# out of a ClickHouse table `gfs_wind`, so it needs a server that holds those
# rows: this script starts a throwaway server, decodes the GRIB2 file into
# `gfs_wind` via `boxer grib vectorfield`, collects the notebook's results,
# checks them, and stops the server.
#
# Usage:
#   scripts/dev/notebook-wind.sh [HTTP_PORT] [TCP_PORT]
#
# The ports default to 18324 and 19210.
set -euo pipefail
here=$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")
root=$(cd "$here/../.." && pwd)
# shellcheck source=/dev/null
source "$here/go-build-env.sh"
http=${1:-18324}
tcp=${2:-19210}
samples="$root/public/semistructured/markdown/mdnotebook/samples"
grib="$root/public/thestack/imzero2/egui2/demo/gfsdemo/gfs-10m-wind-2026100700.grib2"
work=$(mktemp -d)
cd "$root"

cleanup() {
	scripts/ci/clickhouse_server.sh stop "$work/ch" >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap cleanup EXIT

go build -tags="$(cat ./tags)" -o "$work/boxer" ./public/app
# Use BOXER_CLICKHOUSE_LOCAL or an installed ClickHouse; otherwise fetch the pin.
mkdir -p "$work/ch"
if [ -n "${BOXER_CLICKHOUSE_LOCAL:-}" ] && [ -x "${BOXER_CLICKHOUSE_LOCAL}" ]; then
	ln -s "$BOXER_CLICKHOUSE_LOCAL" "$work/ch/clickhouse"
elif command -v clickhouse >/dev/null; then
	ln -s "$(command -v clickhouse)" "$work/ch/clickhouse"
else
	scripts/ci/clickhouse_server.sh install "$work/ch"
fi
scripts/ci/clickhouse_server.sh start "$work/ch" "$http" "$tcp" >"$work/server.log" 2>&1 </dev/null || {
	cat "$work/server.log" >&2
	exit 1
}
export CLICKHOUSE_URL="http://127.0.0.1:$http/" CLICKHOUSE_ENDPOINT="http://127.0.0.1:$http/"

"$work/ch/clickhouse" client --host 127.0.0.1 --port "$tcp" --user default --query \
	"CREATE TABLE gfs_wind (t DateTime64(3, 'UTC'), lat Float64, lon Float64, u Float32, v Float32) ENGINE = MergeTree ORDER BY (t, lat, lon)"
"$work/boxer" grib vectorfield "$grib" |
	"$work/ch/clickhouse" client --host 127.0.0.1 --port "$tcp" --user default --query \
		"INSERT INTO gfs_wind FORMAT TabSeparated"

# Collected aside, so that a query that fails leaves the sample as it was.
mkdir "$work/out"
cp "$samples/wind.md" "$work/out/"
"$work/boxer" markdown notebook collect "$work/out/wind.md"
"$work/boxer" markdown notebook check "$work/out/wind.md"
rm -rf "$samples/wind.blobs"
cp -r "$work/out/wind.blobs" "$samples/"
cp "$work/out/wind.md" "$samples/"
