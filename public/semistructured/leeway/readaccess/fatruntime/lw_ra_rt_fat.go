// Package fatruntime holds the section introspection contract of generated
// read-access classes. It is apart from readaccess/runtime because it names
// leeway's schema types, which that stable package does not import.
package fatruntime

import (
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stergiotis/boxer/public/semistructured/leeway/useaspects"
)

// SectionIntrospectionI is what a generated section reports of its schema.
type SectionIntrospectionI interface {
	GetSectionName() naming.StylableName
	GetSectionUseAspects() useaspects.AspectSet
	GetSectionStreamingGroup() naming.Key
	GetSectionCoSectionGroup() naming.Key
	GetSectionMembershipSpec() common.MembershipSpecE
}
