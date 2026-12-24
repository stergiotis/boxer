---
type: explanation
audience: contributor
status: draft
---

> **Status: draft — pre-human-review.** Formal Quint and Alloy 6 models of
> keelson's capability system (ADR-0438 (proposed)). The specs and invariants
> are machine-checked; this prose has not had human review.

# Formal spec: keelson capability system

Quint state-machine models and an Alloy 6 relational specification of the
three-layer capability model defined in ADR-0438 (proposed):

1. **Layer A (`bus_membrane.qnt`, `bus_unsafe_stale_sub.qnt`):** directional
   bitmask capabilities, `_INBOX` non-subscribability, and atomic membrane
   revocation on `inprocbus.Client.RemoveCap`.
2. **Layer B (`authority_lattice.qnt`, `authority_unsafe_root_overwrite.qnt`,
   `authority_unsafe_mode_proposal.qnt`):** arbitrary-depth task derivation
   (`child = parent ⊓ mask`), separate monotonic `moderatorFloor` on root and
   derived tasks, atomic subtree revocation, and proposal invalidation on
   window mode drops.
3. **Layer C (`difc_exits.qnt`, `difc_unsafe_unattended_taint.qnt`):**
   dual-lattice DIFC (`Tier × Level × Endorsement`) gating unattended
   widenings, host-dispatched consequential operations (ADR-0307 law L15),
   exit clearances (ADR-0312 law L14), canaries (law L10), and exit byte
   budgets (law L19).
4. **Relational invariants (`keelson_capabilities.als`):** bounded exhaustive
   verification in Alloy 6 covering bitmask union exactness, `_INBOX` and
   reserved-op disjointness, arbitrary-depth ceiling monotonicity, subtree
   revocation, and dual-lattice exit gating, plus a non-vacuity witness run.

## Commands

```sh
npm install
npm run check   # Quint typecheck, witness tests, 2 000-trace-per-spec safety sweeps (QUINT_SAMPLES), and counterfactual violations
npm run alloy   # Alloy 6 assertions (expect 0) and non-vacuity witness (expect 1)
```
