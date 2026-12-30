// authority_unsafe_mode_proposal.qnt
//
// Counterfactual model reproducing the pre-ADR-0438 defect in setMode/acceptAs:
// lowering a window to ModeObserve fails to discard pending proposals, and
// acceptAs does not re-check the entry's current mode before routing.
//
// Expected: quint run violates NoProposalPastModeDrop.
module authority_unsafe_mode_proposal {
  // Modes: 1=Observe, 2=Suggest, 3=Act
  var mode: int
  var hasProposal: bool
  var executedUnderObserve: bool

  action init = all {
    mode' = 2,
    hasProposal' = false,
    executedUnderObserve' = false,
  }

  action propose: bool = all {
    mode >= 2,
    not(hasProposal),
    mode' = mode,
    hasProposal' = true,
    executedUnderObserve' = executedUnderObserve,
  }

  // BUGGY: lowers mode to Observe without discarding pending proposals.
  action setModeObserve: bool = all {
    mode' = 1,
    hasProposal' = hasProposal,
    executedUnderObserve' = executedUnderObserve,
  }

  // BUGGY: acceptAs omits mode check on rec.entry.
  action acceptProposal: bool = all {
    hasProposal,
    mode' = mode,
    hasProposal' = false,
    executedUnderObserve' = (executedUnderObserve or (mode < 2)),
  }

  action step = any {
    propose,
    setModeObserve,
    acceptProposal,
  }

  val NoProposalPastModeDrop = not(executedUnderObserve)
}
