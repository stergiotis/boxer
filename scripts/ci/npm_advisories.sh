#!/bin/bash
# Known advisories against the npm packages in the tracked package-lock.json
# files, from OSV.dev, which carries the GitHub advisories (ADR-0362).
#
#   npm_advisories.sh [package-lock.json ...]
#
# Lockfile paths are relative to the repository root; with none, every tracked
# package-lock.json is checked. Only package names and versions are sent.
#
# Exits non-zero on any advisory not listed in npm_advisories.accepted beside
# this script. An accepted advisory is listed with its reason and passes; an
# accepted entry that no longer matches anything is reported as stale so it can
# be removed. A scan that cannot finish fails: an unreachable OSV is not a
# clean result. Linked (workspace or file:) packages are not covered.
set -euo pipefail

here=$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")
cd "$here/../.."
accepted_file="$here/npm_advisories.accepted"

if [ $# -gt 0 ]; then
    locks=("$@")
else
    mapfile -t locks < <(git ls-files -- '*package-lock.json' ':!:**/node_modules/**')
fi
if [ ${#locks[@]} -eq 0 ]; then
    echo "npm_advisories: no package-lock.json found; refusing to report clean" >&2
    exit 1
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fetch() { # URL OUTFILE [curl args...]
    local url="$1" out="$2"
    shift 2
    curl -fsS --retry 3 --max-time 120 -A 'boxer-vuln-scan' -o "$out" "$@" "$url"
}

# "name<TAB>version<TAB>lockfile" for every installed registry package
# (lockfileVersion 2 and 3 carry the flat "packages" map).
for f in "${locks[@]}"; do
    jq -r --arg f "$f" '
        if (.lockfileVersion // 1) < 2 then error("\($f): lockfileVersion 1 is not supported") else . end
        | .packages | to_entries[]
        | select(.key != "" and (.value.link | not) and .value.version != null)
        | [(.key | sub(".*node_modules/"; "")), .value.version, $f] | @tsv
    ' "$f"
done | LC_ALL=C sort -u >"$tmp/pkgs"
cut -f1,2 "$tmp/pkgs" | LC_ALL=C sort -u >"$tmp/uniq"

# "name<TAB>version<TAB>advisory id" for every match.
: >"$tmp/hits"
split -l 500 "$tmp/uniq" "$tmp/chunk."
for c in "$tmp"/chunk.*; do
    jq -Rn '{queries: [inputs | split("\t") | {package: {name: .[0], ecosystem: "npm"}, version: .[1]}]}' <"$c" >"$c.q"
    fetch https://api.osv.dev/v1/querybatch "$c.r" -H 'Content-Type: application/json' --data "@$c.q"
    jq -r --slurpfile q "$c.q" '
        .results as $r
        | range(0; $r | length) as $i
        | if $r[$i].next_page_token then error("result truncated for \($q[0].queries[$i].package.name)") else . end
        | $q[0].queries[$i] as $k
        | ($r[$i].vulns // [])[]
        | [$k.package.name, $k.version, .id] | @tsv
    ' "$c.r" >>"$tmp/hits"
done

# Accepted advisories: "<id> <package> <reason...>", # comments and blank lines skipped.
: >"$tmp/accepted"
if [ -f "$accepted_file" ]; then
    awk '!/^[[:space:]]*(#|$)/ { id = $1; pkg = $2; $1 = $2 = ""; sub(/^ +/, ""); print id "\t" pkg "\t" $0 }' "$accepted_file" >"$tmp/accepted"
fi
: >"$tmp/used"

advisories=0
accepted=0
while IFS=$'\t' read -r name ver id; do
    f="$tmp/v-$id.json"
    [ -s "$f" ] || fetch "https://api.osv.dev/v1/vulns/$id" "$f"
    IFS=$'\t' read -r withdrawn severity fixed summary < <(jq -r --arg n "$name" '[
        (if .withdrawn then "withdrawn" else "-" end),
        (.database_specific.severity // "-"),
        ([.affected[]? | select(.package.name == $n) | .ranges[]?.events[]? | .fixed? // empty] | unique | join(",")
         | if . == "" then "none" else . end),
        ((.summary // "") | if . == "" then "-" else . end)
    ] | @tsv' "$f")
    [ "$withdrawn" != withdrawn ] || continue
    where=$(awk -F'\t' -v a="$name" -v b="$ver" '$1 == a && $2 == b { print $3 }' "$tmp/pkgs" | paste -sd, -)
    reason=$(awk -F'\t' -v i="$id" -v p="$name" '$1 == i && $2 == p { print $3; exit }' "$tmp/accepted")
    if [ -n "$reason" ]; then
        accepted=$((accepted + 1))
        printf '%s\t%s\n' "$id" "$name" >>"$tmp/used"
        printf 'accepted  %s %s  %s (%s)  fixed in: %s  [%s]  %s\n' "$name" "$ver" "$id" "$severity" "$fixed" "$where" "$reason"
    else
        advisories=$((advisories + 1))
        printf 'ADVISORY  %s %s  %s (%s)  fixed in: %s  [%s]  %s\n' "$name" "$ver" "$id" "$severity" "$fixed" "$where" "$summary"
    fi
done <"$tmp/hits"

while IFS=$'\t' read -r id pkg _; do
    grep -qxF "$id"$'\t'"$pkg" "$tmp/used" || printf 'stale     %s %s  accepted but no longer found; remove it from %s\n' "$pkg" "$id" "${accepted_file#"$PWD/"}"
done <"$tmp/accepted"

echo "npm_advisories: $(wc -l <"$tmp/uniq") package versions in ${#locks[@]} lockfile(s), $advisories advisories, $accepted accepted"
if [ "$advisories" -gt 0 ]; then
    echo "npm_advisories: move the package within its range (npm update), or pin it under \"overrides\" in package.json; list it in ${accepted_file#"$PWD/"} only with a reason" >&2
    exit 1
fi
