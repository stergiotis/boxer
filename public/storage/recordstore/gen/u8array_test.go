package gen

import (
	"testing"

	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/ctabb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/common"
	"github.com/stergiotis/boxer/public/semistructured/leeway/mappingplan"
	"github.com/stretchr/testify/require"
)

func TestReconcileU8ArrayCanonical(t *testing.T) {
	manip, err := common.NewTableManipulator()
	require.NoError(t, err)
	manip.SetTableName("u8test")
	manip.PlainValueColumn(common.PlainItemTypeEntityId, "id", ctabb.U64)
	manip.TaggedValueSection("u8Array").
		AddSectionMembership(common.MembershipSpecLowCardRef).
		TaggedValueColumn("value", ctabb.U8h)
	manip.TaggedValueSection("blob").
		AddSectionMembership(common.MembershipSpecLowCardRef).
		TaggedValueColumn("value", ctabb.Y)
	tbl, err := manip.BuildTableDesc()
	require.NoError(t, err)

	plan := &mappingplan.Plan{
		Fields: []mappingplan.TaggedField{
			{GoFieldName: "Samples", LWSection: "u8Array", Canonical: ctabb.Y},
			{GoFieldName: "Payload", LWSection: "blob", Canonical: ctabb.Y},
		},
	}
	reconcileU8ArrayCanonical(plan, &tbl)

	require.Equal(t, "u8h", plan.Fields[0].Canonical.String(), "[]uint8 targeting u8Array must auto-promote to u8h")
	require.Equal(t, "y", plan.Fields[1].Canonical.String(), "[]byte targeting blob must remain y")
}
