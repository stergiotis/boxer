package cell_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/capture"
	"github.com/stergiotis/boxer/public/keelson/runtime/cell"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
)

type stubExitBudget struct {
	limit    int64
	reserved int64
	sent     int64
	refunded int64
}

func (inst *stubExitBudget) ReserveExitBytes(_ context.Context, _ string, bytes int64) (func(bool), error) {
	if inst.reserved+bytes > inst.limit {
		return nil, errors.New("exit byte budget exhausted")
	}
	inst.reserved += bytes
	released := false
	return func(sent bool) {
		if released {
			return
		}
		released = true
		if sent {
			inst.sent += bytes
		} else {
			inst.reserved -= bytes
			inst.refunded += bytes
		}
	}, nil
}

func decisionRank(d harness.DecisionE) int {
	switch d {
	case harness.DecisionAllow:
		return 0
	case harness.DecisionAsk:
		return 1
	default:
		return 2
	}
}

// TestGateExit_RapidInvariants checks the algebraic and security invariants of
// cell.GateExit across randomly generated labels, sinks, confinement flags,
// approvals, and planted canaries (ADR-0438 §SD4).
func TestGateExit_RapidInvariants(t *testing.T) {
	decl := cell.Defaults()
	decl.Canaries = []cell.Canary{{Scope: "hr", Tier: agentrun.TierAmber, Token: "CANARY-HR-9911"}}

	rapid.Check(t, func(rt *rapid.T) {
		tier := agentrun.TierE(rapid.IntRange(0, int(agentrun.TierRed)).Draw(rt, "tier"))
		level := agentrun.LevelE(rapid.IntRange(0, int(agentrun.LevelOtherModel)).Draw(rt, "level"))
		clearance := agentrun.TierE(rapid.IntRange(0, int(agentrun.TierRed)).Draw(rt, "clearance"))
		maxLevel := agentrun.LevelE(rapid.IntRange(0, int(agentrun.LevelOtherModel)).Draw(rt, "maxLevel"))
		checkLevel := rapid.Bool().Draw(rt, "checkLevel")
		confined := rapid.Bool().Draw(rt, "confined")
		strict := rapid.Bool().Draw(rt, "strict")
		local := rapid.Bool().Draw(rt, "local")
		hasCanary := rapid.Bool().Draw(rt, "hasCanary")
		approvedConf := rapid.Bool().Draw(rt, "approvedConf")
		endorsedInt := rapid.Bool().Draw(rt, "endorsedInt")
		kind := cell.SinkKindE(rapid.IntRange(int(cell.SinkKindModelRoute), int(cell.SinkKindExport)).Draw(rt, "kind"))

		payload := "clean text"
		if hasCanary {
			payload = "leaking CANARY-HR-9911 here"
		}
		req := cell.ExitRequest{
			Decl:                    decl,
			Sink:                    cell.Sink{Kind: kind, Edge: "edge", Clearance: clearance, CheckLevel: checkLevel, MaxLevel: maxLevel},
			Label:                   agentrun.Label{Tier: tier, Level: level},
			Confined:                confined,
			StrictConfined:          strict,
			Local:                   local,
			Payload:                 payload,
			ConfidentialityApproved: approvedConf,
			IntegrityEndorsed:       endorsedInt,
		}
		dec := cell.GateExit(context.Background(), req)

		// 1. Hard confinement wall (ADR-0145): never overridable by approval.
		if strict && confined && !local {
			assert.Equal(rt, harness.DecisionDeny, dec.Decision)
			assert.Equal(rt, cell.ApprovalTierNever, dec.ApprovalPath)
			return
		}

		// 2. Canary leak above clearance (law L10): never overridable by label or approval.
		if hasCanary && agentrun.TierAmber > clearance {
			assert.Equal(rt, harness.DecisionDeny, dec.Decision)
			assert.Contains(rt, dec.LeakedScopes, "hr")
			return
		}

		// 3. Unconditional monotonicity on both lattice axes: raising either
		// confidentiality tier or integrity level never relaxes a verdict.
		if tier < agentrun.TierRed {
			higherTier := req
			higherTier.Label.Tier = tier + 1
			decHi := cell.GateExit(context.Background(), higherTier)
			assert.GreaterOrEqual(rt, decisionRank(decHi.Decision), decisionRank(dec.Decision))
		}
		if level < agentrun.LevelOtherModel {
			higherLevel := req
			higherLevel.Label.Level = level + 1
			decHi := cell.GateExit(context.Background(), higherLevel)
			assert.GreaterOrEqual(rt, decisionRank(decHi.Decision), decisionRank(dec.Decision))
		}

		// 4. Allowed exits carry mandatory audit obligation (and handle-only for
		// clipboard content touched by another model).
		if dec.Decision == harness.DecisionAllow {
			assert.True(rt, slices.ContainsFunc(dec.Obligations, func(o cell.Obligation) bool {
				return o.Kind == cell.ObligationKindAuditRecord && o.Name == "exit_audit"
			}))
			if kind == cell.SinkKindClipboard && level > agentrun.LevelOwnModel {
				assert.True(rt, slices.ContainsFunc(dec.Obligations, func(o cell.Obligation) bool {
					return o.Kind == cell.ObligationKindHandleOnly
				}))
			}
		}
	})
}

func TestGateExit_ConfidentialityDenyDominatesIntegrityAsk(t *testing.T) {
	decl := cell.Defaults()
	sink := cell.Sink{
		Kind:       cell.SinkKindModelRoute,
		Edge:       "remote",
		Clearance:  agentrun.TierGreen,
		CheckLevel: true,
		MaxLevel:   agentrun.LevelSystem,
	}
	// RED confidentiality (ApprovalTierNever -> Deny) + External integrity (-> Ask).
	// Even with both approvals set, confidentiality Deny MUST win.
	dec := cell.GateExit(context.Background(), cell.ExitRequest{
		Decl:                    decl,
		Sink:                    sink,
		Label:                   agentrun.Label{Tier: agentrun.TierRed, Level: agentrun.LevelExternal},
		ConfidentialityApproved: true,
		IntegrityEndorsed:       true,
	})
	assert.Equal(t, harness.DecisionDeny, dec.Decision)
	assert.Equal(t, cell.ApprovalTierNever, dec.ApprovalPath)

	// AMBER confidentiality + External integrity: each axis requires its own
	// independent approval/endorsement; satisfying only one MUST stay Ask.
	amberTainted := cell.ExitRequest{
		Decl:  decl,
		Sink:  sink,
		Label: agentrun.Label{Tier: agentrun.TierAmber, Level: agentrun.LevelExternal},
	}
	d0 := cell.GateExit(context.Background(), amberTainted)
	assert.Equal(t, harness.DecisionAsk, d0.Decision)
	assert.True(t, d0.NeedsConfidentialityApproval)
	assert.True(t, d0.NeedsIntegrityEndorsement)

	onlyConf := amberTainted
	onlyConf.ConfidentialityApproved = true
	d1 := cell.GateExit(context.Background(), onlyConf)
	assert.Equal(t, harness.DecisionAsk, d1.Decision, "confidentiality approval must not discharge integrity endorsement")
	assert.False(t, d1.NeedsConfidentialityApproval)
	assert.True(t, d1.NeedsIntegrityEndorsement)

	onlyInt := amberTainted
	onlyInt.IntegrityEndorsed = true
	d2 := cell.GateExit(context.Background(), onlyInt)
	assert.Equal(t, harness.DecisionAsk, d2.Decision, "integrity endorsement must not discharge confidentiality approval")
	assert.True(t, d2.NeedsConfidentialityApproval)
	assert.False(t, d2.NeedsIntegrityEndorsement)

	both := amberTainted
	both.ConfidentialityApproved = true
	both.IntegrityEndorsed = true
	d3 := cell.GateExit(context.Background(), both)
	assert.Equal(t, harness.DecisionAllow, d3.Decision)
}

func TestGateExit_ExitBudgetReservationAndRefund(t *testing.T) {
	decl := cell.Defaults()
	budget := &stubExitBudget{limit: 100}
	sink := cell.Sink{Kind: cell.SinkKindEgress, Edge: "api", Clearance: agentrun.TierGreen}

	// Local exits do not draw from the external exit budget.
	localDec := cell.GateExit(context.Background(), cell.ExitRequest{
		Decl: decl, Sink: sink, Label: agentrun.Label{Tier: agentrun.TierClear},
		Local: true, Bytes: 500, BudgetAccount: "task-1", Budget: budget,
	})
	require.Equal(t, harness.DecisionAllow, localDec.Decision)
	assert.Nil(t, localDec.ReleaseBudget)
	assert.Equal(t, int64(0), budget.reserved)

	// Non-local exit reserves and settles bytes.
	d1 := cell.GateExit(context.Background(), cell.ExitRequest{
		Decl: decl, Sink: sink, Label: agentrun.Label{Tier: agentrun.TierClear},
		Bytes: 60, BudgetAccount: "task-1", Budget: budget,
	})
	require.Equal(t, harness.DecisionAllow, d1.Decision)
	require.NotNil(t, d1.ReleaseBudget)
	d1.ReleaseBudget(true)
	assert.Equal(t, int64(60), budget.sent)

	// Aborted exit refunds its reservation so subsequent calls can use it.
	d2 := cell.GateExit(context.Background(), cell.ExitRequest{
		Decl: decl, Sink: sink, Label: agentrun.Label{Tier: agentrun.TierClear},
		Bytes: 40, BudgetAccount: "task-1", Budget: budget,
	})
	require.Equal(t, harness.DecisionAllow, d2.Decision)
	d2.ReleaseBudget(false)
	assert.Equal(t, int64(40), budget.refunded)

	// Exceeding remaining budget (40 bytes left) is refused.
	d3 := cell.GateExit(context.Background(), cell.ExitRequest{
		Decl: decl, Sink: sink, Label: agentrun.Label{Tier: agentrun.TierClear},
		Bytes: 41, BudgetAccount: "task-1", Budget: budget,
	})
	assert.Equal(t, harness.DecisionDeny, d3.Decision)
	assert.Contains(t, d3.Reason, "exit budget refused")
}

func TestCaptureObligationBridge(t *testing.T) {
	ob := capture.Obligation{
		Name:    capture.ObligationScope,
		Version: 1,
		Scope:   &capture.ScopeParams{Windows: []uint64{10, 20}},
	}
	mapped := ob.ToCellObligation()
	assert.Equal(t, cell.ObligationKindScope, mapped.Kind)
	assert.Equal(t, capture.ObligationScope, mapped.Name)
	assert.Equal(t, uint32(1), mapped.Version)
	assert.Contains(t, mapped.Detail, "windows=2")
}
