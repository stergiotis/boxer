// bus_membrane.qnt
//
// Formal Quint model of keelson's Layer A bus capability set and membrane
// revocation (ADR-0438 §SD1):
//   - Validated capability patterns exclude _INBOX and wildcards at the root.
//   - CapDirection is a 2-bit bitmask: Pub=1, Sub=2, Both=3; Unspecified=0
//     is never allowed.
//   - SubjectAllowed checks exact per-direction union (so {p, Pub} ∪ {p, Sub}
//     satisfies Both).
//   - RemoveCap(p, dir) atomically tears down every active subscription no
//     longer covered by the remaining capability set (MembraneInvariant).
module bus_membrane {
  // Patterns: concrete or wildcard subjects over two disjoint namespaces plus _INBOX.
  // "fs.h1.ev" and "fs.h2.ev" are concrete; "fs.>" covers both; "_INBOX.1" is reply-only.
  pure val PATTERNS: Set[str] = Set("fs.h1.ev", "fs.h2.ev", "fs.>", "_INBOX.1")
  pure val CONCRETE: Set[str] = Set("fs.h1.ev", "fs.h2.ev", "_INBOX.1")
  // Directions: 1=Pub, 2=Sub, 3=Both
  pure val DIRS: Set[int] = Set(1, 2, 3)

  type Cap = { pat: str, dir: int }

  pure def validManifestPattern(p: str): bool = p != "_INBOX.1"

  pure def hasPub(d: int): bool = d == 1 or d == 3
  pure def hasSub(d: int): bool = d == 2 or d == 3

  pure def covers(pat: str, target: str): bool =
    if (pat == target) true
    else if (pat == "fs.>" and (target == "fs.h1.ev" or target == "fs.h2.ev")) true
    else false

  pure def allowed(caps: Set[Cap], subj: str, wantDir: int): bool =
    if (wantDir <= 0 or wantDir > 3) false
    else if (hasSub(wantDir) and subj == "_INBOX.1") false
    else if (hasPub(wantDir) and subj == "fs.>") false
    else all {
      (not(hasPub(wantDir)) or caps.exists(c => hasPub(c.dir) and covers(c.pat, subj))),
      (not(hasSub(wantDir)) or caps.exists(c => hasSub(c.dir) and covers(c.pat, subj))),
    }

  var caps: Set[Cap]
  var activeSubs: Set[str]
  var deliveredUnauthorized: bool

  action init = all {
    caps' = Set(),
    activeSubs' = Set(),
    deliveredUnauthorized' = false,
  }

  action addCap(p: str, d: int): bool = all {
    validManifestPattern(p),
    d >= 1 and d <= 3,
    caps' = caps.union(Set({ pat: p, dir: d })),
    activeSubs' = activeSubs,
    deliveredUnauthorized' = deliveredUnauthorized,
  }

  action subscribe(subj: str): bool = all {
    allowed(caps, subj, 2),
    caps' = caps,
    activeSubs' = activeSubs.union(Set(subj)),
    deliveredUnauthorized' = deliveredUnauthorized,
  }

  // Membrane revocation: remove matching (p, dir) bits and synchronously tear
  // down every active subscription no longer covered by remaining caps.
  action removeCap(p: str, d: int): bool = {
    val nextCaps = caps.map(c =>
      if (c.pat != p) c
      else {
        val remPub = hasPub(c.dir) and not(hasPub(d))
        val remSub = hasSub(c.dir) and not(hasSub(d))
        val nextDir = (if (remPub) 1 else 0) + (if (remSub) 2 else 0)
        { pat: c.pat, dir: nextDir }
      }
    ).filter(c => c.dir > 0)
    all {
      caps' = nextCaps,
      activeSubs' = activeSubs.filter(s => allowed(nextCaps, s, 2)),
      deliveredUnauthorized' = deliveredUnauthorized,
    }
  }

  // Simulate message delivery to an active subscription.
  action deliver(subj: str): bool = all {
    activeSubs.contains(subj),
    caps' = caps,
    activeSubs' = activeSubs,
    deliveredUnauthorized' = (deliveredUnauthorized or not(allowed(caps, subj, 2))),
  }

  action step = any {
    { nondet p = PATTERNS.oneOf(); nondet d = DIRS.oneOf(); addCap(p, d) },
    { nondet s = CONCRETE.oneOf(); subscribe(s) },
    { nondet p = PATTERNS.oneOf(); nondet d = DIRS.oneOf(); removeCap(p, d) },
    { nondet s = CONCRETE.oneOf(); deliver(s) },
  }

  // --- Safety Invariants ---

  // Membrane invariant: every active subscription is covered by current caps.
  val MembraneInvariant = activeSubs.forall(s => allowed(caps, s, 2))

  // No active subscription ever touches _INBOX.
  val NoInboxSubscribe = not(activeSubs.contains("_INBOX.1"))

  // Exact bitmask union check: separate Pub and Sub filters cover Both.
  val BitmaskUnionExact =
    allowed(Set({ pat: "fs.h1.ev", dir: 1 }, { pat: "fs.h1.ev", dir: 2 }), "fs.h1.ev", 3)

  val NoUnauthorizedDelivery = not(deliveredUnauthorized)

  val Safety = all {
    MembraneInvariant,
    NoInboxSubscribe,
    BitmaskUnionExact,
    NoUnauthorizedDelivery,
  }

  run membraneRevocationTest =
    init
      .then(addCap("fs.h1.ev", 2))
      .then(subscribe("fs.h1.ev"))
      .then(removeCap("fs.h1.ev", 2))
      .then(all {
        assert(not(activeSubs.contains("fs.h1.ev"))),
        assert(Safety),
        caps' = caps,
        activeSubs' = activeSubs,
        deliveredUnauthorized' = deliveredUnauthorized,
      })

  run overlappingCapPreservesSubTest =
    init
      .then(addCap("fs.>", 2))
      .then(addCap("fs.h1.ev", 2))
      .then(subscribe("fs.h1.ev"))
      .then(removeCap("fs.h1.ev", 2))
      .then(all {
        assert(activeSubs.contains("fs.h1.ev")),
        assert(Safety),
        caps' = caps,
        activeSubs' = activeSubs,
        deliveredUnauthorized' = deliveredUnauthorized,
      })
}
