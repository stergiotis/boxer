// difc_unsafe_unattended_taint.qnt
//
// Counterfactual model reproducing the pre-ADR-0438 defect in unattended.go:
// autoDecides approves grant widenings within ceiling without checking
// whether the task has been tainted by untrusted input.
//
// Expected: quint run violates NoUnattendedWideningWhileTainted.
module difc_unsafe_unattended_taint {
  var tainted: bool
  var widenedWhileTainted: bool

  action init = all {
    tainted' = false,
    widenedWhileTainted' = false,
  }

  action readUntrusted: bool = all {
    tainted' = true,
    widenedWhileTainted' = widenedWhileTainted,
  }

  // BUGGY: autoDecides ignores taint state.
  action unattendedWiden: bool = all {
    tainted' = tainted,
    widenedWhileTainted' = (widenedWhileTainted or tainted),
  }

  action step = any {
    readUntrusted,
    unattendedWiden,
  }

  val NoUnattendedWideningWhileTainted = not(widenedWhileTainted)
}
