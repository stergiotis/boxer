package runtime

import (
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/semistructured/leeway/useaspects"
)

// SectionIntrospectionI exposes a generated readaccess section's structural
// metadata (section name, use aspects, streaming/co-section groups, and
// membership specification). Previously housed alone in readaccess/fatruntime,
// which now re-exports this interface as a type alias.
type SectionIntrospectionI interface {
	GetSectionName() naming.StylableName
	GetSectionUseAspects() useaspects.AspectSet
	GetSectionStreamingGroup() naming.Key
	GetSectionCoSectionGroup() naming.Key
	GetSectionMembershipSpec() common.MembershipSpecE
}
