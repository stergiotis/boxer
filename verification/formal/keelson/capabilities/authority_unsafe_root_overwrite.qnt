// authority_unsafe_root_overwrite.qnt
//
// Counterfactual model reproducing the pre-ADR-0438 defect on root tasks:
// moderator lowerings write directly to root.ceiling without a separate
// moderatorFloor, so a subsequent coordinator SubjectAuthority or
// SubjectRequest call silently overwrites the moderator's clamp.
//
// Expected: quint run violates ModeratorFloorMonotone.
module authority_unsafe_root_overwrite {
  pure val EFFECTS: Set[int] = Set(0, 1, 2, 3, 4)

  var rootCeilingEffect: int
  var modMinEffect: int

  pure def minInt(a: int, b: int): int = if (a < b) a else b

  action init = all {
    rootCeilingEffect' = 4,
    modMinEffect' = 4,
  }

  action moderateLower(e: int): bool = all {
    rootCeilingEffect' = minInt(rootCeilingEffect, e),
    modMinEffect' = minInt(modMinEffect, e),
  }

  // BUGGY: overwrites rootCeilingEffect directly without intersecting modFloor.
  action coordinatorSetCeiling(e: int): bool = all {
    rootCeilingEffect' = e,
    modMinEffect' = modMinEffect,
  }

  action step = {
    nondet e = EFFECTS.oneOf()
    any {
      moderateLower(e),
      coordinatorSetCeiling(e),
    }
  }

  val ModeratorFloorMonotone = rootCeilingEffect <= modMinEffect
}
