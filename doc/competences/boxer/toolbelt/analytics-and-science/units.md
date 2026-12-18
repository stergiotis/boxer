---
name: Units
level: 3
parent_ids:
  - "[[analytics-and-science/capability]]"
domain: boxer-toolbelt
catalog: boxer
realised_by:
  - pkg:public/science/units
assessment:
  - dimension: readiness
    rating: 3
    basis: [pkg:public/science/units]
    by: claude-fable
    at: 2026-10-26
  - dimension: evolution
    rating: commodity
    basis: [pkg:public/science/units]
    by: claude-fable
    at: 2026-10-26
  - dimension: importance
    rating: foundational
    basis: [pkg:public/science/units]
    by: claude-fable
    at: 2026-10-26
tags: [needs-review]
---

# Scope

Canonical physical and computing measurement aspect taxonomy (`AspectE`) and compact base62 bitset encoding (`AspectSet`) for tagging columns and quantities. Unit conversion and display formatting live in downstream consumers (`public/hmi/gloss` and external modules building on `AspectE`).
