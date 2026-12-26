package vdd

import (
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	"github.com/stergiotis/boxer/public/semistructured/leeway/namemint/registry"
)

// The mdedit launch config (ADR-0178, update of 2026-10-03): a document
// another app hands over — its markdown and a name to show and to offer
// when it is saved. The ordinals continue after the app center's.
var (
	MembMdeditLaunchText = KeelsonHrNkRegistry.MustBegin("mdeditLaunchText", 227).
				MustAddRestriction("textArray", common.MembershipSpecLowCardRef, registry.CardinalityExactlyOne).End()
	MembMdeditLaunchName = KeelsonHrNkRegistry.MustBegin("mdeditLaunchName", 228).
				MustAddRestriction("textArray", common.MembershipSpecLowCardRef, registry.CardinalityExactlyOne).End()
)

// A document handed over as a lading snapshot (ADR-0342 §SD5): the
// mount, the snapshot instant and the document's path in it, so the window
// reads the images the document embeds from the same snapshot. The ordinals
// continue after the ad-hoc cohort's.
var (
	MembMdeditLaunchMount = KeelsonHrNkRegistry.MustBegin("mdeditLaunchMount", 247).
				MustAddRestriction("u64Array", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
	MembMdeditLaunchSnapshot = KeelsonHrNkRegistry.MustBegin("mdeditLaunchSnapshot", 248).
					MustAddRestriction("i64Array", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
	MembMdeditLaunchPath = KeelsonHrNkRegistry.MustBegin("mdeditLaunchPath", 249).
				MustAddRestriction("stringArray", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
)

// How the handed-over document is shown (ADR-0347 §SD3): the view
// mode to open in, and the location to show — a heading slug, `^id` for a
// block id or `L<n>` for a line, the fragment grammar of an `mdedit://` link.
// The ordinals continue after watchbill's request cohort.
var (
	MembMdeditLaunchMode = KeelsonHrNkRegistry.MustBegin("mdeditLaunchMode", 253).
				MustAddRestriction("stringArray", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
	MembMdeditLaunchLocation = KeelsonHrNkRegistry.MustBegin("mdeditLaunchLocation", 254).
					MustAddRestriction("stringArray", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
	// MembMdeditLaunchBook names the registered book a committed notebook is
	// a document of, so editing it in mdedit and handing it back keeps its
	// book and blobs intact. The ordinal continues after notebookLaunchHistory.
	MembMdeditLaunchBook = KeelsonHrNkRegistry.MustBegin("mdeditLaunchBook", 293).
				MustAddRestriction("stringArray", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
)
