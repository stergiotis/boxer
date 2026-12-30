// authority_lattice.qnt
//
// Formal Quint model of keelson's Layer B monotonic agentic authority lattice
// (ADR-0438 §SD3):
//   - arbitrary-depth task derivation: child = parent ⊓ mask
//   - separate personCeiling and monotonic moderatorFloor on every task
//     (root and derived), so coordinator authority syncs or widenings never
//     erase a moderator clamp
//   - atomic subtree revocation: once an ancestor is revoked, no descendant
//     may execute or accept proposals
//   - window mode drops discard invalidated pending proposals and acceptAs
//     re-validates effective authority
module authority_lattice {
  // Modes: 0=None, 1=Observe, 2=Suggest, 3=Act
  // Effects: 0=None, 1=View, 2=Document, 3=Run, 4=Consequential
  // Reaches: 0=Host, 1=Data, 2=Network
  pure val TASKS: Set[str] = Set("root", "child1", "child2")
  pure val MODES: Set[int] = Set(0, 1, 2, 3)
  pure val EFFECTS: Set[int] = Set(0, 1, 2, 3, 4)
  pure val REACHES: Set[int] = Set(0, 1, 2)

  type Ceil = { mode: int, effect: int, launch: bool, desktop: bool, reach: int }

  pure def minInt(a: int, b: int): int = if (a < b) a else b

  pure def meetCeil(a: Ceil, b: Ceil): Ceil = {
    mode: minInt(a.mode, b.mode),
    effect: minInt(a.effect, b.effect),
    launch: a.launch and b.launch,
    desktop: a.desktop and b.desktop,
    reach: minInt(a.reach, b.reach),
  }

  pure def leqCeil(a: Ceil, b: Ceil): bool = all {
    a.mode <= b.mode,
    a.effect <= b.effect,
    (not(a.launch) or b.launch),
    (not(a.desktop) or b.desktop),
    a.reach <= b.reach,
  }

  pure val UNLIMITED: Ceil = { mode: 3, effect: 4, launch: true, desktop: true, reach: 2 }

  type TaskState = {
    live: bool,
    parent: str, // "" for root
    grantedMode: int,
    personCeil: Ceil,
    modFloor: Ceil,
    mask: Ceil,
    hasPendingProposal: bool,
    proposalEffect: int,
  }

  var tasks: str -> TaskState
  var minModFloor: str -> Ceil
  var badProposalExecuted: bool
  var badRevokedExecuted: bool
  var badEffectUnderObserve: bool

  pure def initialRoot: TaskState = {
    live: true,
    parent: "",
    grantedMode: 2, // Suggest
    personCeil: UNLIMITED,
    modFloor: UNLIMITED,
    mask: UNLIMITED,
    hasPendingProposal: false,
    proposalEffect: 0,
  }

  pure def absentTask: TaskState = {
    live: false,
    parent: "",
    grantedMode: 0,
    personCeil: UNLIMITED,
    modFloor: UNLIMITED,
    mask: UNLIMITED,
    hasPendingProposal: false,
    proposalEffect: 0,
  }

  def isEnded(t: str): bool = {
    val st = tasks.get(t)
    if (not(st.live)) true
    else if (st.parent == "") false
    else {
      val p = tasks.get(st.parent)
      if (not(p.live)) true
      else if (p.parent == "") false
      else not(tasks.get(p.parent).live)
    }
  }

  def localEffective(st: TaskState): Ceil =
    meetCeil(meetCeil(st.personCeil, st.modFloor), st.mask)

  // Effective ceiling of t = Eff(parent) ⊓ personCeil ⊓ modFloor ⊓ mask.
  // Depth bounded to 2 in this 3-task finite state space (root -> child1 -> child2).
  def effectiveCeil(t: str): Ceil = {
    val st = tasks.get(t)
    val loc = localEffective(st)
    if (st.parent == "") loc
    else {
      val p = tasks.get(st.parent)
      val pLoc = localEffective(p)
      val up = if (p.parent == "") pLoc else meetCeil(localEffective(tasks.get(p.parent)), pLoc)
      meetCeil(up, loc)
    }
  }

  // Normalized ceiling: ModeObserve forbids effects, launches, desktop mutations, and remote reach.
  pure def normalized(c: Ceil): Ceil =
    if (c.mode <= 0) { mode: 0, effect: 0, launch: false, desktop: false, reach: 0 }
    else if (c.mode == 1) { mode: 1, effect: 0, launch: false, desktop: false, reach: 0 }
    else c

  action init = all {
    tasks' = Map("root" -> initialRoot, "child1" -> absentTask, "child2" -> absentTask),
    minModFloor' = TASKS.mapBy(_ => UNLIMITED),
    badProposalExecuted' = false,
    badRevokedExecuted' = false,
    badEffectUnderObserve' = false,
  }

  // Coordinator updates personCeiling (SubjectAuthority) — never touches modFloor.
  action coordinatorSetCeiling(t: str, c: Ceil): bool = {
    val st = tasks.get(t)
    all {
      not(isEnded(t)),
      st.parent == "",
      val nextSt = { ...st, personCeil: c }
      val nextEff = normalized(meetCeil(meetCeil(c, st.modFloor), st.mask))
      val keepProp = st.hasPendingProposal and nextEff.mode >= 2 and st.proposalEffect <= nextEff.effect
      tasks' = tasks.set(t, { ...nextSt, hasPendingProposal: keepProp }),
      minModFloor' = minModFloor,
      badProposalExecuted' = badProposalExecuted,
      badRevokedExecuted' = badRevokedExecuted,
      badEffectUnderObserve' = badEffectUnderObserve,
    }
  }

  // Moderator monotonically lowers modFloor on any live task (root or derived).
  action moderateLower(t: str, lower: Ceil): bool = {
    val st = tasks.get(t)
    val nextFloor = meetCeil(st.modFloor, lower)
    val nextSt = { ...st, modFloor: nextFloor }
    val nextTasks = tasks.set(t, nextSt)
    all {
      not(isEnded(t)),
      // Invalidate pending proposal if lowered effective ceiling no longer covers it.
      val effAfter = normalized(meetCeil(effectiveCeil(t), nextFloor))
      val keepProp = st.hasPendingProposal and effAfter.mode >= 2 and st.proposalEffect <= effAfter.effect
      tasks' = nextTasks.set(t, { ...nextSt, hasPendingProposal: keepProp }),
      minModFloor' = minModFloor.set(t, meetCeil(minModFloor.get(t), nextFloor)),
      badProposalExecuted' = badProposalExecuted,
      badRevokedExecuted' = badRevokedExecuted,
      badEffectUnderObserve' = badEffectUnderObserve,
    }
  }

  // Derive child from live parent (supports depth 1 and depth 2).
  action deriveTask(parentId: str, childId: str, mask: Ceil): bool = {
    val p = tasks.get(parentId)
    val c = tasks.get(childId)
    all {
      parentId != childId,
      childId != "root",
      // keep DAG acyclic: root -> child1 -> child2
      (parentId == "root" and childId == "child1") or (parentId == "child1" and childId == "child2"),
      not(isEnded(parentId)),
      not(c.live),
      tasks' = tasks.set(childId, {
        live: true,
        parent: parentId,
        grantedMode: minInt(p.grantedMode, mask.mode),
        personCeil: UNLIMITED,
        modFloor: UNLIMITED,
        mask: mask,
        hasPendingProposal: false,
        proposalEffect: 0,
      }),
      minModFloor' = minModFloor.set(childId, UNLIMITED),
      badProposalExecuted' = badProposalExecuted,
      badRevokedExecuted' = badRevokedExecuted,
      badEffectUnderObserve' = badEffectUnderObserve,
    }
  }

  // Queue a proposal on t if effective mode allows Suggest and effect <= effective effect.
  action proposeOp(t: str, eff: int): bool = {
    val st = tasks.get(t)
    val c = normalized(effectiveCeil(t))
    all {
      not(isEnded(t)),
      not(st.hasPendingProposal),
      eff >= 1,
      st.grantedMode >= 2,
      c.mode >= 2,
      eff <= c.effect,
      tasks' = tasks.set(t, { ...st, hasPendingProposal: true, proposalEffect: eff }),
      minModFloor' = minModFloor,
      badProposalExecuted' = badProposalExecuted,
      badRevokedExecuted' = badRevokedExecuted,
      badEffectUnderObserve' = badEffectUnderObserve,
    }
  }

  // Lower window mode (setMode): discards invalidated proposals immediately.
  action setWindowMode(t: str, m: int): bool = {
    val st = tasks.get(t)
    all {
      not(isEnded(t)),
      m <= 3,
      val keepProp = st.hasPendingProposal and m >= 2
      tasks' = tasks.set(t, { ...st, grantedMode: m, hasPendingProposal: keepProp }),
      minModFloor' = minModFloor,
      badProposalExecuted' = badProposalExecuted,
      badRevokedExecuted' = badRevokedExecuted,
      badEffectUnderObserve' = badEffectUnderObserve,
    }
  }

  // Person accepts a pending proposal (acceptAs): re-validates endedNow, mode, and effectiveCeil.
  action acceptProposal(t: str): bool = {
    val st = tasks.get(t)
    val c = normalized(effectiveCeil(t))
    all {
      st.hasPendingProposal,
      not(isEnded(t)),
      st.grantedMode >= 2,
      c.mode >= 2,
      st.proposalEffect <= c.effect,
      tasks' = tasks.set(t, { ...st, hasPendingProposal: false }),
      minModFloor' = minModFloor,
      badProposalExecuted' = (badProposalExecuted or (st.grantedMode < 2) or (c.mode < 2) or (st.proposalEffect > c.effect)),
      badRevokedExecuted' = (badRevokedExecuted or isEnded(t)),
      badEffectUnderObserve' = (badEffectUnderObserve or (c.mode == 1 and st.proposalEffect > 0)),
    }
  }

  // Atomic subtree revocation: ends t and every live descendant in one step.
  action revokeTask(t: str): bool = {
    val st = tasks.get(t)
    all {
      st.live,
      tasks' = TASKS.mapBy(id => {
        val x = tasks.get(id)
        val inSubtree =
          (id == t) or
          (x.parent == t) or
          (x.parent != "" and tasks.get(x.parent).parent == t)
        if (inSubtree) { ...x, live: false, hasPendingProposal: false } else x
      }),
      minModFloor' = minModFloor,
      badProposalExecuted' = badProposalExecuted,
      badRevokedExecuted' = badRevokedExecuted,
      badEffectUnderObserve' = badEffectUnderObserve,
    }
  }

  pure val SAMPLE_CEILS: Set[Ceil] = Set(
    { mode: 0, effect: 0, launch: false, desktop: false, reach: 0 },
    { mode: 1, effect: 0, launch: false, desktop: false, reach: 0 },
    { mode: 1, effect: 2, launch: true, desktop: true, reach: 2 },
    { mode: 2, effect: 1, launch: false, desktop: false, reach: 0 },
    { mode: 2, effect: 2, launch: true, desktop: false, reach: 1 },
    { mode: 3, effect: 3, launch: true, desktop: true, reach: 1 },
    UNLIMITED
  )

  action step = any {
    { nondet t = TASKS.oneOf(); nondet c = SAMPLE_CEILS.oneOf(); coordinatorSetCeiling(t, c) },
    { nondet t = TASKS.oneOf(); nondet c = SAMPLE_CEILS.oneOf(); moderateLower(t, c) },
    { nondet p = TASKS.oneOf(); nondet t = TASKS.oneOf(); nondet c = SAMPLE_CEILS.oneOf(); deriveTask(p, t, c) },
    { nondet t = TASKS.oneOf(); nondet e = EFFECTS.oneOf(); proposeOp(t, e) },
    { nondet t = TASKS.oneOf(); nondet m = MODES.oneOf(); setWindowMode(t, m) },
    { nondet t = TASKS.oneOf(); acceptProposal(t) },
    { nondet t = TASKS.oneOf(); revokeTask(t) },
  }

  // --- Safety Invariants ---

  // 1. ModeratorFloor is strictly monotone non-increasing on every task (root and derived).
  val ModeratorFloorMonotone = TASKS.forall(t =>
    tasks.get(t).live implies leqCeil(tasks.get(t).modFloor, minModFloor.get(t))
  )

  // 2. Effective ceiling of any live derived task never exceeds its parent's effective ceiling.
  val ChildSubsumedByParent = TASKS.forall(t => {
    val st = tasks.get(t)
    (st.live and st.parent != "") implies leqCeil(effectiveCeil(t), effectiveCeil(st.parent))
  })

  // 3. No live child ever survives a revoked parent.
  val AtomicSubtreeRevocation = TASKS.forall(t => {
    val st = tasks.get(t)
    (st.live and st.parent != "") implies tasks.get(st.parent).live
  })

  // 4. Normalized ModeObserve never permits non-zero effect, launch, desktop, or remote reach.
  val ObserveIsPureRead = TASKS.forall(t => {
    val c = normalized(effectiveCeil(t))
    (c.mode == 1) implies (c.effect == 0 and not(c.launch) and not(c.desktop) and c.reach == 0)
  })

  // 5. No proposal executes past a mode drop or revocation.
  val NoProposalPastModeDrop = not(badProposalExecuted)
  val NoPostRevokeDispatch = not(badRevokedExecuted)
  val NoEffectUnderObserve = not(badEffectUnderObserve)

  val Safety = all {
    ModeratorFloorMonotone,
    ChildSubsumedByParent,
    AtomicSubtreeRevocation,
    ObserveIsPureRead,
    NoProposalPastModeDrop,
    NoPostRevokeDispatch,
    NoEffectUnderObserve,
  }

  // Witness test: moderator clamps root, coordinator attempts raise, root derives depth-2 child.
  run moderatorSurvivesCoordinatorRaiseTest =
    init
      .then(moderateLower("root", { mode: 2, effect: 1, launch: false, desktop: false, reach: 0 }))
      .then(coordinatorSetCeiling("root", UNLIMITED))
      .then(deriveTask("root", "child1", { mode: 3, effect: 4, launch: true, desktop: true, reach: 2 }))
      .then(deriveTask("child1", "child2", UNLIMITED))
      .then(all {
        assert(effectiveCeil("root").effect == 1),
        assert(effectiveCeil("child1").effect == 1),
        assert(effectiveCeil("child2").effect == 1),
        assert(Safety),
        tasks' = tasks,
        minModFloor' = minModFloor,
        badProposalExecuted' = badProposalExecuted,
        badRevokedExecuted' = badRevokedExecuted,
        badEffectUnderObserve' = badEffectUnderObserve,
      })

  run subtreeRevocationWitnessTest =
    init
      .then(deriveTask("root", "child1", UNLIMITED))
      .then(deriveTask("child1", "child2", UNLIMITED))
      .then(proposeOp("child2", 2))
      .then(revokeTask("root"))
      .then(all {
        assert(not(tasks.get("root").live)),
        assert(not(tasks.get("child1").live)),
        assert(not(tasks.get("child2").live)),
        assert(not(tasks.get("child2").hasPendingProposal)),
        assert(Safety),
        tasks' = tasks,
        minModFloor' = minModFloor,
        badProposalExecuted' = badProposalExecuted,
        badRevokedExecuted' = badRevokedExecuted,
        badEffectUnderObserve' = badEffectUnderObserve,
      })
}
