#!/bin/bash
# rust-target-gc.sh — delete the Rust build caches under rust/*/target, keep
# the binaries.
#
# Cargo never deletes an artifact it has stopped using: each Cargo.lock change,
# feature set and profile adds another copy of the dependency tree under a new
# hash, and the old copies stay. rust/imzero2 builds into one target dir per
# build script (debug, ci, headless, headless-soft, browser, …), so this adds up
# to tens of gigabytes within weeks.
#
# In every cargo profile dir (any dir holding a .cargo-lock) this removes
# deps/, build/, incremental/, .fingerprint/ and examples/. What stays is the
# top level of the profile dir: the finished binaries and .wasm that hmi.sh,
# the airgap scripts and the trials run directly. The next build of each
# profile is a cold one.
#
# A profile dir is cleared under cargo's own lock on its .cargo-lock, so one a
# running build holds is skipped and reported, never pulled out from under it.
#
# Usage:
#   scripts/dev/rust-target-gc.sh               # clear every profile dir
#   scripts/dev/rust-target-gc.sh --dry-run     # list what would go, and its size
#   scripts/dev/rust-target-gc.sh --if-over 50  # only when the caches exceed 50 GB
set -euo pipefail
here=$(dirname "$(readlink -f "${BASH_SOURCE[0]}")")
root=$(cd "$here/../.." && pwd)

dry_run=0
if_over_gb=0
while (($#)); do
    case "$1" in
        --dry-run) dry_run=1 ;;
        --if-over)
            [[ ${2:-} =~ ^[0-9]+$ ]] || { echo "--if-over takes a whole number of GB" >&2; exit 2; }
            if_over_gb=$2
            shift
            ;;
        -h | --help) sed -n '2,/^set -euo/{/^set -euo/d;s/^# \{0,1\}//;p}' "$0"; exit 0 ;;
        *) echo "unknown argument: $1 (see --help)" >&2; exit 2 ;;
    esac
    shift
done

cache_names=(deps build incremental .fingerprint examples)

# Profile dirs: wherever cargo left a .cargo-lock. That covers
# target/<profile>, target/<dir>/<profile> and target/<dir>/<triple>/<profile>.
mapfile -t locks < <(find "$root"/rust/*/target -maxdepth 4 -name .cargo-lock 2>/dev/null | sort)
if ((${#locks[@]} == 0)); then
    echo "no cargo profile dirs under $root/rust/*/target"
    exit 0
fi

caches_of() {
    local dir=$1 name
    for name in "${cache_names[@]}"; do
        [[ -d $dir/$name ]] && printf '%s\n' "$dir/$name"
    done
    return 0
}

bytes_of() {
    (($#)) || { echo 0; return; }
    du -sb "$@" 2>/dev/null | awk '{s += $1} END {print s + 0}'
}

human() { numfmt --to=iec --suffix=B "$1"; }

all=()
for lock in "${locks[@]}"; do
    mapfile -t -O "${#all[@]}" all < <(caches_of "$(dirname "$lock")")
done
total=$(bytes_of "${all[@]}")

if ((if_over_gb > 0 && total < if_over_gb * 1000000000)); then
    echo "caches hold $(human "$total"), under the ${if_over_gb} GB threshold; nothing to do"
    exit 0
fi

freed=0
busy=0
for lock in "${locks[@]}"; do
    dir=$(dirname "$lock")
    mapfile -t caches < <(caches_of "$dir")
    ((${#caches[@]})) || continue
    size=$(bytes_of "${caches[@]}")
    rel=${dir#"$root"/}
    if ((dry_run)); then
        printf '%8s  %s\n' "$(human "$size")" "$rel"
        continue
    fi
    if flock --nonblock "$lock" rm -rf -- "${caches[@]}"; then
        printf '%8s  %s\n' "$(human "$size")" "$rel"
        freed=$((freed + size))
    else
        printf '%8s  %s  (skipped: a cargo build holds it)\n' "$(human "$size")" "$rel"
        busy=$((busy + 1))
    fi
done

if ((dry_run)); then
    echo "would free $(human "$total")"
else
    echo "freed $(human "$freed")"
    ((busy == 0)) || echo "$busy profile dir(s) skipped while in use; run again once those builds finish"
fi
