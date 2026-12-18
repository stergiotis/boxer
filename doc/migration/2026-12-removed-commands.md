---
type: how-to
audience: maintainer of a module or script that depends on boxer
status: draft
# reviewed-by: "@<handle>"     # fill in and uncomment when flipping to stable
# reviewed-date: YYYY-MM-DD    # fill in and uncomment when flipping to stable
---

> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.

# Commands removed in December 2026

Two command groups left the `boxer` binary with the code behind them. Neither
has a replacement in boxer. A script that calls one stops calling it, or keeps
a binary built before 2026-12-17.

## When to use this recipe

You upgrade a module, a script or a scheduled job past these removals.

## `boxer gov commitdigest`

Removed on 2026-12-17 with its package `public/gov/commitdigest` and the
dependencies only it used. `LLM_API_KEY`, which only its `summarize` and
`synthesize-threads` read, is retired with it.

- `contract: env/LLM_API_KEY`
- `contract: env/LLM_API_KEY_FILE`
- `contract: cli/boxer gov commitdigest`
- `contract: cli/boxer gov commitdigest extract`
- `contract: cli/boxer gov commitdigest extract --author`
- `contract: cli/boxer gov commitdigest extract --correction`
- `contract: cli/boxer gov commitdigest extract --detect-crossings`
- `contract: cli/boxer gov commitdigest extract --encoding`
- `contract: cli/boxer gov commitdigest extract --hotspot-top`
- `contract: cli/boxer gov commitdigest extract --no-stat`
- `contract: cli/boxer gov commitdigest extract --reserved-tokens`
- `contract: cli/boxer gov commitdigest extract --reset-cursor`
- `contract: cli/boxer gov commitdigest extract --resume-dir`
- `contract: cli/boxer gov commitdigest extract --since`
- `contract: cli/boxer gov commitdigest extract --token-budget`
- `contract: cli/boxer gov commitdigest mine-trends`
- `contract: cli/boxer gov commitdigest mine-trends --clickhouse-binary`
- `contract: cli/boxer gov commitdigest summarize`
- `contract: cli/boxer gov commitdigest summarize --dry-run`
- `contract: cli/boxer gov commitdigest summarize --gemini-api-key`
- `contract: cli/boxer gov commitdigest summarize --llm-apikey`
- `contract: cli/boxer gov commitdigest summarize --llm-endpoint`
- `contract: cli/boxer gov commitdigest summarize --llm-model`
- `contract: cli/boxer gov commitdigest summarize --llm-timeout`
- `contract: cli/boxer gov commitdigest summarize --num-ctx`
- `contract: cli/boxer gov commitdigest summarize --summaries-dir`
- `contract: cli/boxer gov commitdigest summarize --system-prompt`
- `contract: cli/boxer gov commitdigest summarize --thread-registry`
- `contract: cli/boxer gov commitdigest summarize --window-size`
- `contract: cli/boxer gov commitdigest synthesize-threads`
- `contract: cli/boxer gov commitdigest synthesize-threads --dry-run`
- `contract: cli/boxer gov commitdigest synthesize-threads --gemini-api-key`
- `contract: cli/boxer gov commitdigest synthesize-threads --llm-apikey`
- `contract: cli/boxer gov commitdigest synthesize-threads --llm-endpoint`
- `contract: cli/boxer gov commitdigest synthesize-threads --llm-model`
- `contract: cli/boxer gov commitdigest synthesize-threads --llm-timeout`
- `contract: cli/boxer gov commitdigest synthesize-threads --num-ctx`

## `boxer dev viewer-fixture`

Removed with the native viewer (`rust/imzero2-viewer`), whose test fixtures it
made and checked.

- `contract: cli/boxer dev viewer-fixture`
- `contract: cli/boxer dev viewer-fixture bmp-check`
- `contract: cli/boxer dev viewer-fixture bmp-check --min-distinct-bytes`
- `contract: cli/boxer dev viewer-fixture ivf-extract`

## Checking the result

Search your scripts for `commitdigest`, `viewer-fixture` and `LLM_API_KEY`.
