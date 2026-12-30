// keelson_capabilities.als
//
// Alloy 6 relational specification of keelson's three-layer capability model
// (ADR-0438):
//   1. Layer A: Bus capability bitmask union, _INBOX and reserved-op
//      disjointness, and membrane revocation.
//   2. Layer B: Arbitrary-depth task derivation DAG, monotonic moderatorFloor
//      on root and derived tasks, and effective-authority subsumption.
//   3. Layer C: Dual-lattice DIFC (confidentiality Tier x integrity Level)
//      with endorsement gating for consequential operations and exits.
module keelson_capabilities

open util/ordering[Rank]

// =========================================================================
// Shared finite totally-ordered rank (0..4) for Mode, Effect, Tier, Level
// =========================================================================
sig Rank {}

fun minRank[a, b: Rank]: Rank {
  lte[a, b] implies a else b
}

fun maxRank[a, b: Rank]: Rank {
  gte[a, b] implies a else b
}

// =========================================================================
// Layer A: Bus Capability Patterns, Bitmask Directions, and Membrane Subs
// =========================================================================
abstract sig Root {}
one sig RootRuntime, RootApp, RootExt, RootInbox extends Root {}

abstract sig DirBit {}
one sig BitPub, BitSub extends DirBit {}

sig Subject {
  root: one Root,
  reservedOp: one Bool
}

abstract sig Bool {}
one sig True, False extends Bool {}

sig CapFilter {
  covers: set Subject,
  dirs: set DirBit,
  valid: one Bool
}

// A valid manifest/bus filter never uses RootInbox and never overlaps a
// reserved operation subject (ADR-0438 §SD1).
fact ValidFilterAxioms {
  all f: CapFilter | f.valid = True implies {
    some f.dirs
    all s: f.covers | s.root != RootInbox and s.reservedOp = False
  }
}

sig BusClient {
  caps: set CapFilter,
  activeSubs: set Subject
}

fact ValidClientCapsAndMembrane {
  all c: BusClient {
    all f: c.caps | f.valid = True
    // Membrane invariant: every active subscription is covered by some Sub cap.
    all s: c.activeSubs | busAllowed[c, s, BitSub]
  }
}

// Exact bitmask union semantics: every required bit must be satisfied by some
// covering filter in c.caps (not necessarily the same filter!).
pred busAllowed[c: BusClient, s: Subject, need: set DirBit] {
  some need
  all b: need | some f: c.caps | b in f.dirs and s in f.covers
}

assert NoClientSubscribesInboxOrReservedOp {
  all c: BusClient, s: c.activeSubs |
    s.root != RootInbox and s.reservedOp = False
}

assert BitmaskUnionCoversBoth {
  all c: BusClient, s: Subject |
    (busAllowed[c, s, BitPub] and busAllowed[c, s, BitSub])
      implies busAllowed[c, s, BitPub + BitSub]
}

// =========================================================================
// Layer B: Monotonic Agentic Authority Lattice (Root & Arbitrary Depth)
// =========================================================================
sig Task {
  parent: lone Task,
  revoked: one Bool,
  personCeil: one Rank,
  modFloor: one Rank,
  mask: one Rank,
  effCeil: one Rank
}

// Acyclic derivation forest + atomic subtree revocation + effective meet.
fact TaskForestAxioms {
  // No cycles in parent relation
  no t: Task | t in t.^parent
  // Atomic subtree revocation: if parent is revoked, child is revoked
  all t: Task | (some t.parent and t.parent.revoked = True) implies t.revoked = True
  // Effective ceiling equation: Eff(t) = Eff(parent) ⊓ personCeil ⊓ modFloor ⊓ mask
  all t: Task {
    let loc = minRank[minRank[t.personCeil, t.modFloor], t.mask] |
      (no t.parent implies t.effCeil = loc) and
      (some t.parent implies t.effCeil = minRank[t.parent.effCeil, loc])
  }
}

assert ChildNeverExceedsParentOrAncestor {
  all t: Task, anc: t.^parent |
    lte[t.effCeil, anc.effCeil]
}

assert ModeratorFloorAlwaysBoundsEffective {
  all t: Task | lte[t.effCeil, t.modFloor]
}

assert LiveChildRequiresAllAncestorsLive {
  all t: Task | t.revoked = False implies (all anc: t.^parent | anc.revoked = False)
}

// =========================================================================
// Layer C: Dual-Lattice DIFC (Confidentiality Tier x Integrity Level)
// =========================================================================
sig Label {
  tier: one Rank,   // confidentiality (TLP)
  level: one Rank   // integrity (higher = less trusted / tainted)
}

sig Sink {
  clearance: one Rank,
  maxUntrustedLevel: one Rank
}

sig ExitAttempt {
  label: one Label,
  sink: one Sink,
  humanDeclassified: one Bool,
  humanEndorsed: one Bool,
  allowed: one Bool
}

fact DualLatticeExitGate {
  all e: ExitAttempt | e.allowed = True iff {
    (lte[e.label.tier, e.sink.clearance] or e.humanDeclassified = True)
    (lte[e.label.level, e.sink.maxUntrustedLevel] or e.humanEndorsed = True)
  }
}

assert NoUnapprovedConfidentialityLeak {
  all e: ExitAttempt |
    (e.allowed = True and gt[e.label.tier, e.sink.clearance]) implies e.humanDeclassified = True
}

assert NoUnendorsedTaintedExit {
  all e: ExitAttempt |
    (e.allowed = True and gt[e.label.level, e.sink.maxUntrustedLevel]) implies e.humanEndorsed = True
}

// --- Positive assertions (must have 0 counterexamples) ---
check NoClientSubscribesInboxOrReservedOp for 5 expect 0
check BitmaskUnionCoversBoth for 5 expect 0
check ChildNeverExceedsParentOrAncestor for 5 expect 0
check ModeratorFloorAlwaysBoundsEffective for 5 expect 0
check LiveChildRequiresAllAncestorsLive for 5 expect 0
check NoUnapprovedConfidentialityLeak for 5 expect 0
check NoUnendorsedTaintedExit for 5 expect 0

// --- Non-vacuity witness runs (must find at least 1 valid instance) ---
pred NonTrivialWitness {
  some c: BusClient, s: Subject |
    busAllowed[c, s, BitPub + BitSub] and
    (no f: c.caps | BitPub in f.dirs and BitSub in f.dirs and s in f.covers)
  some t: Task | some t.parent.parent and t.revoked = False
  some e: ExitAttempt | e.allowed = True and gt[e.label.level, e.sink.maxUntrustedLevel]
}
run NonTrivialWitness for 5 expect 1
