package cell

import (
	"context"
	"strings"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
)

// ObligationKindE classifies a mandatory obligation that an admitted exit must
// carry out before bytes cross the cell boundary (ADR-0438 §SD4).
type ObligationKindE uint8

const (
	ObligationKindUnspecified ObligationKindE = iota
	// ObligationKindAuditRecord requires the enforcement point to emit an audit
	// record naming the sink, effective label, and approval entry.
	ObligationKindAuditRecord
	// ObligationKindHandleOnly requires the enforcement point (e.g. clipboard)
	// to emit an opaque in-process reference handle rather than plaintext.
	ObligationKindHandleOnly
	// ObligationKindScope binds a capture or projection to an explicit window
	// or region subset.
	ObligationKindScope
	// ObligationKindSeal requires encrypting or sealing the artifact at rest.
	ObligationKindSeal
	// ObligationKindWatermark requires visibly watermarking rendered output.
	ObligationKindWatermark
)

var obligationKindNames = []string{"unspecified", "audit-record", "handle-only", "scope", "seal", "watermark"}

func (inst ObligationKindE) String() (s string) {
	if int(inst) < len(obligationKindNames) {
		return obligationKindNames[inst]
	}
	return "unknown"
}

// Obligation is one structured, versioned condition attached to an exit
// decision.
type Obligation struct {
	Kind    ObligationKindE
	Name    string
	Version uint32
	Detail  string
}

// ExitBudgetI checks and reserves outbound bytes against a task/account exit
// budget before bytes leave the cell (ADR-0312 §SD5, law L19).
//
// ReserveExitBytes returns a non-nil release callback when admission succeeds;
// the caller invokes release(true) once bytes actually leave and release(false)
// if the exit is aborted before sending.
type ExitBudgetI interface {
	ReserveExitBytes(ctx context.Context, account string, bytes int64) (release func(sent bool), err error)
}

// ExitRequest is the uniform input to GateExit across every cell exit
// (model route, HTTP egress, clipboard, ad-hoc exposure, and lading publish).
type ExitRequest struct {
	Decl Declaration
	Sink Sink
	// Label is the content's dual-lattice label (confidentiality Tier and
	// integrity Level plus provenance marks).
	Label agentrun.Label
	// Confined is the compatibility bridge for callers still carrying the
	// binary SensitivityConfined bit: when true, effective Tier is raised to at
	// least Decl.ConfinedTier (and refused on non-local sinks when
	// StrictConfined is set).
	Confined bool
	// StrictConfined enforces the hard ADR-0145 confinement rule (no approval
	// override for sealed data leaving on a non-local sink).
	StrictConfined bool
	// Local marks edges inside the declared cell (loopback or trusted host);
	// local edges skip non-local confinement refusal and external exit budgets.
	Local bool
	// Payload is the outbound text, URL, or body scanned for exact canaries and
	// protected-body shingles (law L10).
	Payload string
	// Bytes is the outbound byte volume metered against Budget when non-local.
	Bytes int64
	// BudgetAccount identifies the task or app account for exit metering.
	BudgetAccount string
	Budget        ExitBudgetI
	// ConfidentialityApproved reports that the caller verified a matching
	// journaled human approval bound to this exact payload, tier, and sink
	// (discharges confidentiality Ask only; never overrides Deny or integrity).
	ConfidentialityApproved bool
	// IntegrityEndorsed reports that the caller verified a host-recorded human
	// endorsement covering the payload's integrity level (discharges integrity
	// Ask only; never overrides confidentiality).
	IntegrityEndorsed bool
}

// ExitDecision is the total verdict produced by GateExit.
type ExitDecision struct {
	Decision                     harness.DecisionE
	ApprovalPath                 ApprovalTierE
	NeedsConfidentialityApproval bool
	NeedsIntegrityEndorsement    bool
	Effective                    agentrun.Label
	Reason                       string
	LeakedScopes                 []string
	Obligations                  []Obligation
	// ReleaseBudget settles or cancels a reserved exit budget ticket; callers
	// MUST invoke it (true if bytes left, false otherwise) when non-nil.
	ReleaseBudget func(sent bool)
}

// GateExit is the single unified exit-enforcement gate across every cell sink
// (ADR-0438 §SD4). It enforces in strict order:
//  1. Effective tier elevation for confined content (TierOf).
//  2. Hard confinement refusal when StrictConfined && Confined && !Local.
//  3. Exact canary and protected-body shingle leak detection (law L10, never
//     overridden by caller labels or approvals).
//  4. Dual-lattice DIFC check: confidentiality Deny dominates everything;
//     confidentiality Ask requires ConfidentialityApproved and integrity Ask
//     requires IntegrityEndorsed independently.
//  5. Outbound bytes.sent exit-budget reservation (law L19) when Budget != nil.
//  6. Mandatory structured Obligations (audit record, handle-only when required).
func GateExit(ctx context.Context, req ExitRequest) (out ExitDecision) {
	decl := req.Decl
	if decl.Approvals == nil {
		decl.Approvals = DefaultApprovalPolicy()
	}
	effective := req.Label
	effective.Tier = decl.TierOf(effective.Tier, req.Confined)
	out.Effective = effective

	// 1. Hard confinement wall (ADR-0145): sealed data never crosses a non-local
	// sink when StrictConfined is active, regardless of approval mappings.
	if req.StrictConfined && req.Confined && !req.Local {
		out.Decision = harness.DecisionDeny
		out.ApprovalPath = ApprovalTierNever
		out.Reason = "content derives from sealed data that must not leave this box via " + req.Sink.Kind.String() + " " + req.Sink.Edge
		return out
	}

	// 2. Canaries and protected-body shingles (law L10): always fail-closed and
	// never bypassable by caller-supplied labels or approvals.
	if req.Payload != "" {
		if leaks := decl.Leaks(req.Payload, req.Sink.Clearance); len(leaks) > 0 {
			out.Decision = harness.DecisionDeny
			out.ApprovalPath = ApprovalTierNever
			out.LeakedScopes = leaks
			out.Reason = "the request carries a canary of scope " + strings.Join(leaks, ", ") +
				" above the clearance (" + req.Sink.Clearance.String() + ") of " + req.Sink.Kind.String() + " " + req.Sink.Edge
			return out
		}
	}

	// 3. Dual-lattice DIFC check (confidentiality ceiling + integrity ceiling),
	// verifying each axis's discharge independently.
	confDec, confPath, confWhy := decideConfidentiality(effective.Tier, req.Sink, decl.Approvals)
	out.ApprovalPath = confPath
	if confDec == harness.DecisionDeny {
		out.Decision = harness.DecisionDeny
		out.Reason = confWhy
		return out
	}
	needConf := confDec == harness.DecisionAsk && !req.ConfidentialityApproved
	needInt := req.Sink.CheckLevel && effective.Level > req.Sink.MaxLevel && !req.IntegrityEndorsed
	var intWhy string
	if req.Sink.CheckLevel && effective.Level > req.Sink.MaxLevel {
		intWhy = effective.Level.String() + " integrity content requires the person's endorsement before leaving by " + req.Sink.Kind.String() + " " + req.Sink.Edge + " (max " + req.Sink.MaxLevel.String() + ")"
	}
	if needConf || needInt {
		out.Decision = harness.DecisionAsk
		out.ApprovalPath = ApprovalTierPerson
		out.NeedsConfidentialityApproval = needConf
		out.NeedsIntegrityEndorsement = needInt
		switch {
		case needConf && needInt:
			out.Reason = confWhy + "; " + intWhy
		case needConf:
			out.Reason = confWhy
		default:
			out.Reason = intWhy
		}
		return out
	}
	if confDec == harness.DecisionAsk && req.ConfidentialityApproved {
		out.Obligations = append(out.Obligations, Obligation{
			Kind:    ObligationKindAuditRecord,
			Name:    "confidentiality_approved",
			Version: 1,
			Detail:  req.Sink.Kind.String() + ":" + req.Sink.Edge,
		})
	}
	if req.Sink.CheckLevel && effective.Level > req.Sink.MaxLevel && req.IntegrityEndorsed {
		out.Obligations = append(out.Obligations, Obligation{
			Kind:    ObligationKindAuditRecord,
			Name:    "integrity_endorsed",
			Version: 1,
			Detail:  req.Sink.Kind.String() + ":" + req.Sink.Edge,
		})
	}

	// 4. Exit budget reservation (law L19) for non-local exits.
	if !req.Local && req.Budget != nil && req.Bytes > 0 {
		release, err := req.Budget.ReserveExitBytes(ctx, req.BudgetAccount, req.Bytes)
		if err != nil {
			out.Decision = harness.DecisionDeny
			out.ApprovalPath = ApprovalTierNever
			out.Reason = "exit budget refused " + req.Sink.Kind.String() + " " + req.Sink.Edge + ": " + err.Error()
			return out
		}
		out.ReleaseBudget = release
	}

	// 5. Mandatory exit obligations.
	out.Obligations = append(out.Obligations, Obligation{
		Kind:    ObligationKindAuditRecord,
		Name:    "exit_audit",
		Version: 1,
		Detail:  req.Sink.Kind.String() + ":" + req.Sink.Edge,
	})
	if req.Sink.Kind == SinkKindClipboard && effective.Level > agentrun.LevelOwnModel {
		out.Obligations = append(out.Obligations, Obligation{
			Kind:    ObligationKindHandleOnly,
			Name:    "copy_by_reference",
			Version: 1,
			Detail:  "integrity level " + effective.Level.String() + " requires opaque handle",
		})
	}
	out.Decision = harness.DecisionAllow
	return out
}
