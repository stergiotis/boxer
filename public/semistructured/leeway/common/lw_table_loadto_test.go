package common

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/encodingaspects"
	"github.com/stergiotis/boxer/public/semistructured/leeway/valueaspects"
)

// An invalid type among the later plain items fails LoadTo before the
// earlier items are written: the dto's co-arrays stay in step.
func TestLoadToLeavesTheDtoAloneOnAnInvalidType(t *testing.T) {
	valid := canonicaltypes.StringAstNode{BaseType: canonicaltypes.BaseTypeStringUtf8}
	tbl := TableDesc{
		PlainColumns: []PlainColumnDesc{
			{Name: "id", CanonicalType: valid, EncodingHints: encodingaspects.EmptyAspectSet, ItemType: PlainItemTypeEntityId, ValueSemantics: valueaspects.EmptyAspectSet},
			{Name: "ts", CanonicalType: canonicaltypes.StringAstNode{}, EncodingHints: encodingaspects.EmptyAspectSet, ItemType: PlainItemTypeEntityTimestamp, ValueSemantics: valueaspects.EmptyAspectSet},
		},
	}
	var dto TableDescDto
	err := tbl.LoadTo(&dto)
	require.ErrorIs(t, err, ErrInvalidType)
	assert.Empty(t, dto.EntityIdNames, "nothing was written before the type check")
	assert.Empty(t, dto.EntityIdTypes)
}
