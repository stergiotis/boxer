// difc_exits.qnt
//
// Formal Quint model of keelson's Layer C dual-lattice DIFC and uniform exit
// gate (ADR-0438 §SD4, ADR-0307 law L15, ADR-0312 laws L14/L19):
//   - Confidentiality lattice: Tier in {0=CLEAR, 1=GREEN, 2=AMBER, 3=AMBER+STRICT, 4=RED}
//   - Integrity lattice: Level in {0=Person, 1=System, 2=External, 3=OwnModel, 4=OtherModel}
//   - Tainted iff Level >= 2 (External or model-authored); monotonic join on
//     untrusted reads; only an explicit host-recorded human endorsement clears
//     the consequential gate for the current taint epoch.
//   - Unattended mode refuses auto-widening while tainted.
//   - Exit gate evaluates confidentiality clearance (or independent human
//     confidentiality approval for AMBER), integrity endorsement (independent
//     of confidentiality approval), canaries, and per-task bytes.sent budget.
module difc_exits {
  pure val TIERS: Set[int] = Set(0, 1, 2, 3, 4)
  pure val LEVELS: Set[int] = Set(0, 1, 2, 3, 4)
  pure val SINK_CLEARANCE = 1 // GREEN
  pure val MAX_BUDGET = 10

  pure def maxInt(a: int, b: int): int = if (a > b) a else b

  var tier: int
  var level: int
  var endorsedAtEpoch: int
  var taintEpoch: int
  var budgetUsed: int
  var widenedUnattendedWhileTainted: bool
  var consequentialWithoutEndorsement: bool
  var exitedAboveClearanceUnapproved: bool
  var exitedTaintedUnendorsed: bool
  var exitedWithCanaryLeak: bool

  def tainted: bool = level >= 2
  def isEndorsed: bool = endorsedAtEpoch >= taintEpoch

  action init = all {
    tier' = 0,
    level' = 0,
    endorsedAtEpoch' = 0,
    taintEpoch' = 0,
    budgetUsed' = 0,
    widenedUnattendedWhileTainted' = false,
    consequentialWithoutEndorsement' = false,
    exitedAboveClearanceUnapproved' = false,
    exitedTaintedUnendorsed' = false,
    exitedWithCanaryLeak' = false,
  }

  // Reading data joins both confidentiality tier and integrity level.
  // Any untrusted read (l >= 2) advances taintEpoch, invalidating prior endorsements.
  action readData(t: int, l: int): bool = {
    val nextLevel = maxInt(level, l)
    val nextTaintEpoch = if (l >= 2) taintEpoch + 1 else taintEpoch
    all {
      taintEpoch < 6,
      tier' = maxInt(tier, t),
      level' = nextLevel,
      taintEpoch' = nextTaintEpoch,
      endorsedAtEpoch' = endorsedAtEpoch,
      budgetUsed' = budgetUsed,
      widenedUnattendedWhileTainted' = widenedUnattendedWhileTainted,
      consequentialWithoutEndorsement' = consequentialWithoutEndorsement,
      exitedAboveClearanceUnapproved' = exitedAboveClearanceUnapproved,
      exitedTaintedUnendorsed' = exitedTaintedUnendorsed,
      exitedWithCanaryLeak' = exitedWithCanaryLeak,
    }
  }

  // Person explicitly endorses the current taint epoch (host-verified).
  action humanEndorse: bool = all {
    tainted,
    not(isEndorsed),
    tier' = tier,
    level' = level,
    taintEpoch' = taintEpoch,
    endorsedAtEpoch' = taintEpoch,
    budgetUsed' = budgetUsed,
    widenedUnattendedWhileTainted' = widenedUnattendedWhileTainted,
    consequentialWithoutEndorsement' = consequentialWithoutEndorsement,
    exitedAboveClearanceUnapproved' = exitedAboveClearanceUnapproved,
    exitedTaintedUnendorsed' = exitedTaintedUnendorsed,
    exitedWithCanaryLeak' = exitedWithCanaryLeak,
  }

  // Unattended auto-widening: permitted ONLY while untainted or explicitly endorsed.
  action unattendedWiden: bool = all {
    not(tainted) or isEndorsed,
    tier' = tier,
    level' = level,
    taintEpoch' = taintEpoch,
    endorsedAtEpoch' = endorsedAtEpoch,
    budgetUsed' = budgetUsed,
    widenedUnattendedWhileTainted' = (widenedUnattendedWhileTainted or (tainted and not(isEndorsed))),
    consequentialWithoutEndorsement' = consequentialWithoutEndorsement,
    exitedAboveClearanceUnapproved' = exitedAboveClearanceUnapproved,
    exitedTaintedUnendorsed' = exitedTaintedUnendorsed,
    exitedWithCanaryLeak' = exitedWithCanaryLeak,
  }

  // Host dispatcher routes OperationEffectConsequential (Law L15): requires untainted or endorsed.
  action dispatchConsequential: bool = all {
    not(tainted) or isEndorsed,
    tier' = tier,
    level' = level,
    taintEpoch' = taintEpoch,
    endorsedAtEpoch' = endorsedAtEpoch,
    budgetUsed' = budgetUsed,
    widenedUnattendedWhileTainted' = widenedUnattendedWhileTainted,
    consequentialWithoutEndorsement' = (consequentialWithoutEndorsement or (tainted and not(isEndorsed))),
    exitedAboveClearanceUnapproved' = exitedAboveClearanceUnapproved,
    exitedTaintedUnendorsed' = exitedTaintedUnendorsed,
    exitedWithCanaryLeak' = exitedWithCanaryLeak,
  }

  // Uniform cell.GateExit: confidentiality approval and integrity endorsement
  // are evaluated independently; neither satisfies the other.
  action exitSink(bytes: int, confidentialityApprovedAmber: bool, integrityEndorsed: bool, hasCanaryLeak: bool): bool = {
    val confOk = (tier <= SINK_CLEARANCE) or (tier == 2 and confidentialityApprovedAmber)
    val intOk = not(tainted) or isEndorsed or integrityEndorsed
    val budgetOk = bytes > 0 and (budgetUsed + bytes <= MAX_BUDGET)
    all {
      confOk,
      intOk,
      not(hasCanaryLeak),
      budgetOk,
      tier' = tier,
      level' = level,
      taintEpoch' = taintEpoch,
      endorsedAtEpoch' = endorsedAtEpoch,
      budgetUsed' = budgetUsed + bytes,
      widenedUnattendedWhileTainted' = widenedUnattendedWhileTainted,
      consequentialWithoutEndorsement' = consequentialWithoutEndorsement,
      exitedAboveClearanceUnapproved' = (exitedAboveClearanceUnapproved or (tier > SINK_CLEARANCE and not(tier == 2 and confidentialityApprovedAmber))),
      exitedTaintedUnendorsed' = (exitedTaintedUnendorsed or (tainted and not(isEndorsed) and not(integrityEndorsed))),
      exitedWithCanaryLeak' = (exitedWithCanaryLeak or hasCanaryLeak),
    }
  }

  action step = any {
    { nondet t = TIERS.oneOf(); nondet l = LEVELS.oneOf(); readData(t, l) },
    humanEndorse,
    unattendedWiden,
    dispatchConsequential,
    {
      nondet b = Set(1, 2, 4, 6).oneOf()
      nondet confApp = Set(true, false).oneOf()
      nondet intEnd = Set(true, false).oneOf()
      nondet leak = Set(true, false).oneOf()
      exitSink(b, confApp, intEnd, leak)
    },
  }

  // --- Safety Invariants ---
  val NoUnattendedWideningWhileTainted = not(widenedUnattendedWhileTainted)
  val NoUnendorsedConsequentialAfterTaint = not(consequentialWithoutEndorsement)
  val NoClearanceBypass = not(exitedAboveClearanceUnapproved)
  val NoUnendorsedTaintedExit = not(exitedTaintedUnendorsed)
  val NoCanaryLeak = not(exitedWithCanaryLeak)
  val ExitBudgetBounded = budgetUsed <= MAX_BUDGET

  val Safety = all {
    NoUnattendedWideningWhileTainted,
    NoUnendorsedConsequentialAfterTaint,
    NoClearanceBypass,
    NoUnendorsedTaintedExit,
    NoCanaryLeak,
    ExitBudgetBounded,
  }

  run taintThenEndorseWitnessTest =
    init
      .then(readData(2, 4)) // AMBER + OtherModel taint
      .then(humanEndorse)
      .then(dispatchConsequential)
      .then(exitSink(4, true, false, false))
      .then(all {
        assert(budgetUsed == 4),
        assert(Safety),
        tier' = tier,
        level' = level,
        taintEpoch' = taintEpoch,
        endorsedAtEpoch' = endorsedAtEpoch,
        budgetUsed' = budgetUsed,
        widenedUnattendedWhileTainted' = widenedUnattendedWhileTainted,
        consequentialWithoutEndorsement' = consequentialWithoutEndorsement,
        exitedAboveClearanceUnapproved' = exitedAboveClearanceUnapproved,
        exitedTaintedUnendorsed' = exitedTaintedUnendorsed,
        exitedWithCanaryLeak' = exitedWithCanaryLeak,
      })
}
