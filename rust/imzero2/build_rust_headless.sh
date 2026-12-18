#!/bin/bash
# Build the headless raster render host (CPU rasterizer via
# `egui_software_backend`, no wgpu/winit/Vulkan) with every video codec + PNG
# dump + H264_OUT. The lean mesh-only appliance host is
# build_rust_headless_mesh.sh (`--features headless`, no ffmpeg).
# Separate --target-dir so flipping between the desktop and headless feature
# sets doesn't thrash one incremental cache. Binary lands at
# target/headless/release/imzero2.
set -ev
here=$(dirname "$(readlink -f "$BASH_SOURCE")")
cd "$here"
# Byte-reproducible output: path remapping, and --locked below so the graph
# is the committed one (ADR-0215).
# shellcheck source=/dev/null
source "$here/../../scripts/dev/rust-repro-env.sh"
cargo build --release --locked --no-default-features --features headless_soft --target-dir target/headless
