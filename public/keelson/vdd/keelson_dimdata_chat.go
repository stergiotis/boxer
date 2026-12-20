package vdd

import (
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	"github.com/stergiotis/boxer/public/semistructured/leeway/namemint/registry"
)

// The chat's launch config (ADR-0430): a question another app hands over
// for the composer, a markdown text for the artefact with the name it is
// shown under, and the lane the window is pinned to. The ordinals continue
// after the notebook creator's draft cohort.
var (
	MembChatLaunchDraft = KeelsonHrNkRegistry.MustBegin("chatLaunchDraft", 288).
				MustAddRestriction("textArray", common.MembershipSpecLowCardRef, registry.CardinalityExactlyOne).End()
	MembChatLaunchText = KeelsonHrNkRegistry.MustBegin("chatLaunchText", 289).
				MustAddRestriction("textArray", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
	MembChatLaunchTextName = KeelsonHrNkRegistry.MustBegin("chatLaunchTextName", 290).
				MustAddRestriction("textArray", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
	MembChatLaunchLane = KeelsonHrNkRegistry.MustBegin("chatLaunchLane", 291).
				MustAddRestriction("stringArray", common.MembershipSpecLowCardRef, registry.CardinalityZeroToOne).End()
)
