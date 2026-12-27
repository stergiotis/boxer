#!/bin/bash
# notebook-decisions.sh — compute the sample notebook `decisions` again.
#
# The other samples make their own rows and are computed again by the
# integration lane of package mdnotebook. This one reads the repository's
# decision records out of boxer.facts, so it needs a server that holds them:
# the script starts a throwaway one, ingests doc/adr, collects the notebook's
# results and stops the server. The text is edited by hand; the results, the
# figures in the prose and the front matter's `records` are written here.
#
# Usage:
#   scripts/dev/notebook-decisions.sh [HTTP_PORT] [TCP_PORT]
#
# The ports default to 18323 and 19209.
set -euo pipefail
here=$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")
root=$(cd "$here/../.." && pwd)
# shellcheck source=/dev/null
source "$here/go-build-env.sh"
http=${1:-18323}
tcp=${2:-19209}
samples="$root/public/semistructured/markdown/mdnotebook/samples"
work=$(mktemp -d)
cd "$root"

cleanup() {
	scripts/ci/clickhouse_server.sh stop "$work/ch" >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap cleanup EXIT

go build -tags="$(cat ./tags)" -o "$work/boxer" ./public/app
# An installed ClickHouse is used; without one the pinned build is fetched.
mkdir -p "$work/ch"
if command -v clickhouse >/dev/null; then
	ln -s "$(command -v clickhouse)" "$work/ch/clickhouse"
else
	scripts/ci/clickhouse_server.sh install "$work/ch"
fi
scripts/ci/clickhouse_server.sh start "$work/ch" "$http" "$tcp" >"$work/server.log" 2>&1 </dev/null || {
	cat "$work/server.log" >&2
	exit 1
}
export CLICKHOUSE_URL="http://127.0.0.1:$http/" CLICKHOUSE_ENDPOINT="http://127.0.0.1:$http/"
# What a host's first run leaves on a server: the facts table with its id
# tables, and the functions the queries expand into.
"$work/boxer" keelsonddl --with-id-tables |
	"$work/ch/clickhouse" client --host 127.0.0.1 --port "$tcp" --user default --multiquery
"$work/boxer" leeway sqlsurface install --url "$CLICKHOUSE_URL" --user default >"$work/surface.log" 2>&1 || {
	cat "$work/surface.log" >&2
	exit 1
}
"$work/boxer" markdown ingest doc/adr

# Collected aside, so that a query that fails leaves the sample as it was.
mkdir "$work/out"
cp "$samples/decisions.md" "$work/out/"
"$work/boxer" markdown notebook collect "$work/out/decisions.md"
"$work/boxer" markdown notebook check "$work/out/decisions.md"
rm -rf "$samples/decisions.blobs"
cp -r "$work/out/decisions.blobs" "$samples/"
cp "$work/out/decisions.md" "$samples/"
