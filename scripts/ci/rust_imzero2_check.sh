#!/bin/bash
# Build-and-test gate for rust/imzero2 (ADR-0205 §Verification plan, M4).
#
# rust/imzero2 has had no automated gate. That is not a policy — it is a hole
# that has broken the tree twice, both times through dependency bumps that
# merged green:
#
#   - 2026-08-10: three Dependabot PRs (rand, png, wgpu) merged and sat broken
#     until a local `cargo build` found them;
#   - 2026-08-19: an eframe 0.36 PR floated egui to 0.36 in a LOCK-ONLY commit
#     with nothing in the manifest diff to review — 84 type errors.
#
# Both are exactly what a `cargo check` across the feature matrix catches, and
# neither needs a GPU. That is this script's first job.
#
# Its second is the CPU rasterizer. `headless_soft` (ADR-0205) carries the only
# first-party rendering code in the crate, plus a vendored rasterizer, and its
# tests assert properties no other lane can see: that the incremental blit
# agrees with the full one, that a resize drops the frame-buffer priming, and
# that a texture mutated in place still repaints. They need no GPU, no display
# and no ClickHouse.
#
# What this deliberately does NOT run:
#
#   - `--all-features`. It enables desktop and both pixel hosts at once, which
#     resolves (see headless.rs `Raster`) but builds far more than any shipped
#     configuration.
#   - anything needing a GPU, a display, or a network.
#
# Graceful skip when cargo or the pinned toolchain is absent, matching
# h3_wasm_parity.sh and watermark_test.sh: prints a 'skipped' line and exits 0,
# so contributors without the Rust toolchain still see green and CI is the
# enforcer.

set -e
set -o pipefail

here=$(dirname "$(readlink -f "$BASH_SOURCE")")
crate="$here/../../rust/imzero2"

if ! command -v cargo >/dev/null 2>&1; then
    echo "skipped: cargo not on PATH"
    exit 0
fi
if ! (cd "$crate" && cargo --version >/dev/null 2>&1); then
    echo "skipped: pinned toolchain for rust/imzero2 unavailable"
    exit 0
fi

cd "$crate"

# Each step is captured and echoed only when it fails — the same shape lint.sh
# uses for its own steps.
run_step() {
    local label="$1"
    shift
    local out
    if out=$("$@" 2>&1); then
        echo "$label"
    else
        echo "$label -- FAILED"
        echo "$out"
        return 1
    fi
}

# One target dir for every invocation below, so the feature sets share
# dependency artifacts instead of rebuilding the world five times.
target="target/ci"

# Nobody steps through these test binaries in a debugger, and target/ci is
# this script's own, so dropping debug info here costs no other build a
# rebuild. Panics still name the test that failed.
export CARGO_PROFILE_DEV_DEBUG=0

# The feature matrix. Each is a configuration something actually builds and
# ships: the desktop seat, the three headless hosts, the mesh-only appliance
# build, and the browser host's feature checked natively (its wasm32 link is
# rust/imzero2/build_rust_browser.sh's business). `check` rather than `build` — these exist to catch the
# does-it-still-compile class, and codegen would triple the runtime.
#
# There is no `fast_alloc` row any more, and no allocator-free row either:
# ADR-0215 retired the feature, so every shape below IS the allocator-free one.
# That also collapses the ADR-0205 M6 appliance check into the matrix —
# `libmimalloc-sys` and its cross C toolchain are gone from every graph rather
# than from one specially-checked graph.
for features in \
    "--no-default-features --features headless" \
    "--no-default-features --features headless_svg" \
    "--no-default-features --features headless_wgpu" \
    "--no-default-features --features headless_soft" \
    "--no-default-features --features browser"; do
    # shellcheck disable=SC2086 # deliberate word splitting of the flag pair
    run_step "check $features" cargo check --locked --quiet $features --target-dir "$target" --all-targets
done
run_step "check desktop (default features)" cargo check --locked --quiet --target-dir "$target" --all-targets

# Clippy, on every feature set the matrix above checks. The crate reached zero
# findings under the curated lint list in Cargo.toml (the deliberately-off
# block there says which lints were dropped and why), and a gate is what keeps
# it there — the findings came back in the hundreds the moment nobody was
# looking. Most findings are feature-independent, but the carrier, the FFFI
# reader's headless paths and the browser host compile only under their own
# features, so a default-only gate never saw them. The runs share the target
# dir with the checks above, so each costs little beyond the lint pass itself.
run_step "clippy (default features)" \
    cargo clippy --locked --quiet --target-dir "$target" --all-targets -- -D warnings -W clippy::all
for features in headless headless_svg headless_wgpu headless_soft browser; do
    run_step "clippy --features $features" \
        cargo clippy --locked --quiet --no-default-features --features "$features" \
        --target-dir "$target" --all-targets -- -D warnings -W clippy::all
done

# Tests run once, under the feature set that has them. The CPU rasterizer's
# own tests plus the crate's existing ~106.
#
# NOT --release: `text_edit_highlight` asserts a `debug_assert!` fires, so it
# is a should_panic test that release compiles out and fails.
run_step "test --features headless_soft" \
    cargo test --locked --quiet --no-default-features --features headless_soft --target-dir "$target"

# ADR-0128 SD6 and ADR-0205 both promise that a GPU-less host carries no wgpu —
# "a hard guarantee (the feature never names them), not a soft promise". A
# feature edit could break that silently, since everything would still build.
for features in headless headless_svg headless_soft; do
    if cargo tree --locked --quiet --no-default-features --features "$features" \
        -e normal --prefix none --target x86_64-unknown-linux-gnu 2>/dev/null |
        grep -qiE '^(wgpu|naga|egui-wgpu|wgpu-core|wgpu-hal|ash|glow) '; then
        echo "FAIL: --features $features pulls a wgpu-family crate; the GPU-less guarantee is broken"
        cargo tree --locked --quiet --no-default-features --features "$features" \
            -e normal --prefix none --target x86_64-unknown-linux-gnu 2>/dev/null |
            grep -iE '^(wgpu|naga|egui-wgpu|wgpu-core|wgpu-hal|ash|glow) ' | sed 's/^/    /'
        exit 1
    fi
done
echo "GPU-less feature sets carry no wgpu family"

echo "passed"
