package vdd

import (
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	"github.com/stergiotis/boxer/public/semistructured/leeway/namemint/registry"
)

// The notebook launch config (ADR-0371 §SD10): a notebook another app hands
// over — its markdown and a name to show — and, when it is a document of a
// lading snapshot, the mount, the snapshot instant and its path there, so
// the window reads the stored results beside it from the same snapshot. The
// ordinals continue after the external-edit launch config's.
var (
	MembNotebookLaunchText = KeelsonHrNkRegistry.MustBegin("notebookLaunchText", 275).
				MustAddRestriction("textArray", common.MembershipSpecLowCardRef, registry.CardinalityExactlyOne).End()
	MembNotebookLaunchName = KeelsonHrNkRegistry.MustBegin("notebookLaunchName", 276).
				MustAddRestriction("textArray", common.MembershipSpecLowCardRef, registry.CardinalityExactlyOne).End()
	MembNotebookLaunchMount = KeelsonHrNkRegistry.MustBegin("notebookLaunchMount", 277).
				MustAddRestriction("u64Array", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
	MembNotebookLaunchSnapshot = KeelsonHrNkRegistry.MustBegin("notebookLaunchSnapshot", 278).
					MustAddRestriction("i64Array", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
	MembNotebookLaunchPath = KeelsonHrNkRegistry.MustBegin("notebookLaunchPath", 279).
				MustAddRestriction("stringArray", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
	// MembNotebookLaunchBook names the registered book a committed notebook
	// is a document of (ADR-0415 §SD5): the path is then its path in the
	// book, and the window reads the stored results beside it there. The
	// ordinal continues after the ad-hoc dataset wire's.
	MembNotebookLaunchBook = KeelsonHrNkRegistry.MustBegin("notebookLaunchBook", 284).
				MustAddRestriction("stringArray", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
	// MembNotebookLaunchHistory holds the revisions before the text, as the
	// window encodes them (ADR-0433 §SD6). The ordinal continues after the
	// last one in use.
	MembNotebookLaunchHistory = KeelsonHrNkRegistry.MustBegin("notebookLaunchHistory", 292).
					MustAddRestriction("textArray", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
	// MembNotebookLaunchDraft names the draft the text is of (ADR-0441). The
	// ordinal continues after mdeditLaunchBook.
	MembNotebookLaunchDraft = KeelsonHrNkRegistry.MustBegin("notebookLaunchDraft", 294).
				MustAddRestriction("u64Array", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
)

// The launch config of the notebook creator, an app that is gone (ADR-0424,
// superseded by ADR-0433). Nothing writes these any more. They stay
// registered so that a draft a closed window kept can still be read in the
// store, and so that their ordinals are not given out again.
var (
	MembNotebookDraftText = KeelsonHrNkRegistry.MustBegin("notebookDraftText", 285).
				MustAddRestriction("textArray", common.MembershipSpecLowCardRef, registry.CardinalityExactlyOne).End()
	MembNotebookDraftName = KeelsonHrNkRegistry.MustBegin("notebookDraftName", 286).
				MustAddRestriction("textArray", common.MembershipSpecLowCardRef, registry.CardinalityExactlyOne).End()
	MembNotebookDraftHistory = KeelsonHrNkRegistry.MustBegin("notebookDraftHistory", 287).
					MustAddRestriction("textArray", common.MembershipSpecLowCardRef, registry.CardinalityExactlyOne).End()
)
