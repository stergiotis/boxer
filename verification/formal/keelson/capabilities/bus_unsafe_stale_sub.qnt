// bus_unsafe_stale_sub.qnt
//
// Counterfactual model reproducing the pre-ADR-0438 defect in
// inprocbus.Client.RemoveCap: dropping a capability filter from inst.caps
// leaves active subscriptions open and delivering messages.
//
// Expected: quint run violates MembraneInvariant.
module bus_unsafe_stale_sub {
  pure val SUBJS: Set[str] = Set("fs.h1.ev", "fs.h2.ev")

  var caps: Set[str]
  var activeSubs: Set[str]

  action init = all {
    caps' = Set(),
    activeSubs' = Set(),
  }

  action addCap(s: str): bool = all {
    caps' = caps.union(Set(s)),
    activeSubs' = activeSubs,
  }

  action subscribe(s: str): bool = all {
    caps.contains(s),
    caps' = caps,
    activeSubs' = activeSubs.union(Set(s)),
  }

  // BUGGY: removes cap without closing active subscriptions.
  action removeCap(s: str): bool = all {
    caps' = caps.exclude(Set(s)),
    activeSubs' = activeSubs,
  }

  action step = {
    nondet s = SUBJS.oneOf()
    any {
      addCap(s),
      subscribe(s),
      removeCap(s),
    }
  }

  val MembraneInvariant = activeSubs.forall(s => caps.contains(s))
}
