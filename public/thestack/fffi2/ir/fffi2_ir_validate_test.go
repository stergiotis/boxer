package ir

import (
	"testing"

	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes"
	"github.com/stergiotis/boxer/public/semistructured/leeway/canonicaltypes/ctabb"
	"github.com/stergiotis/boxer/public/semistructured/leeway/naming"
	"github.com/stretchr/testify/require"
)

func TestValidate_AcceptsValidNodes(t *testing.T) {
	retType := NewConcreteType("label")
	nodes := []NodeI{
		&BuilderFactoryNode{
			Name:       "label",
			Settings:   BuilderFactoryFeaturesSpec{Immediate: true, Retained: true},
			ReturnType: retType,
			Arguments: ArgumentSpec{
				PlainArguments: PlainArgumentSpec{
					Names: []naming.StylableName{"text"},
					Types: []canonicaltypes.PrimitiveAstNodeI{ctabb.S},
				},
			},
			BuilderMethods: []Method{
				{Spec: MethodSpec{Name: "wrap"}},
			},
		},
		&BuilderFactoryNode{
			Name:     "table",
			Settings: BuilderFactoryFeaturesSpec{Immediate: true},
			DeferredBlockMaps: []DeferredBlockMapSpec{
				{Name: "cells", KeyTypes: []canonicaltypes.PrimitiveAstNodeI{ctabb.U64, ctabb.U32}},
			},
		},
		&ProceduralNode{
			Name:   "end",
			Effect: EffectLocal,
		},
		&FetcherNode{
			Name: "fetchCount",
			ReturnTypes: PlainArgumentSpec{
				Names: []naming.StylableName{"count"},
				Types: []canonicaltypes.PrimitiveAstNodeI{ctabb.U64},
			},
		},
	}
	require.NoError(t, Validate(nodes, RequireProceduralEffects(), WithReservedNodeNames("EndFrame")))
}

func TestValidate_RejectsInvalidCombinations(t *testing.T) {
	retType := NewConcreteType("w")
	cases := []struct {
		name  string
		nodes []NodeI
		opts  []ValidateOption
		want  string
	}{
		{
			name:  "nil node",
			nodes: []NodeI{nil},
			want:  "nil node",
		},
		{
			name: "duplicate top-level node",
			nodes: []NodeI{
				&ProceduralNode{Name: "fooBar", Effect: EffectLocal},
				&ProceduralNode{Name: "foo_bar", Effect: EffectLocal},
			},
			want: "duplicate top-level node name",
		},
		{
			name:  "reserved top-level node",
			nodes: []NodeI{&ProceduralNode{Name: "endFrame", Effect: EffectLocal}},
			opts:  []ValidateOption{WithReservedNodeNames("EndFrame")},
			want:  "reserved",
		},
		{
			name: "factory with no terminal mode",
			nodes: []NodeI{&BuilderFactoryNode{
				Name: "orphan",
			}},
			want: "terminal mode",
		},
		{
			name: "retained factory without return type",
			nodes: []NodeI{&BuilderFactoryNode{
				Name:     "noRet",
				Settings: BuilderFactoryFeaturesSpec{Retained: true},
			}},
			want: "ReturnType",
		},
		{
			name: "retained factory with deferred block maps",
			nodes: []NodeI{&BuilderFactoryNode{
				Name:       "badTable",
				Settings:   BuilderFactoryFeaturesSpec{Immediate: true, Retained: true},
				ReturnType: retType,
				DeferredBlockMaps: []DeferredBlockMapSpec{
					{Name: "cells", KeyTypes: []canonicaltypes.PrimitiveAstNodeI{ctabb.U32}},
				},
			}},
			want: "cannot be Retained",
		},
		{
			name: "block iterator factory with deferred block maps",
			nodes: []NodeI{&BuilderFactoryNode{
				Name:     "badIter",
				Settings: BuilderFactoryFeaturesSpec{BlockIterator: true},
				DeferredBlockMaps: []DeferredBlockMapSpec{
					{Name: "cells", KeyTypes: []canonicaltypes.PrimitiveAstNodeI{ctabb.U32}},
				},
			}},
			want: "cannot be BlockIterator",
		},
		{
			name: "host-effect factory with deferred block maps",
			nodes: []NodeI{&BuilderFactoryNode{
				Name:     "badHost",
				Settings: BuilderFactoryFeaturesSpec{Immediate: true},
				Effect:   EffectHost,
				DeferredBlockMaps: []DeferredBlockMapSpec{
					{Name: "cells", KeyTypes: []canonicaltypes.PrimitiveAstNodeI{ctabb.U32}},
				},
			}},
			want: "EffectHost",
		},
		{
			name: "factory with IsReference",
			nodes: []NodeI{&BuilderFactoryNode{
				Name:              "badRef",
				Settings:          BuilderFactoryFeaturesSpec{Immediate: true},
				IdentityArguments: IdentityArgumentSpec{HasId: true, IsReference: true},
			}},
			want: "IsReference",
		},
		{
			name: "non-scalar deferred block key type",
			nodes: []NodeI{&BuilderFactoryNode{
				Name:     "badKey",
				Settings: BuilderFactoryFeaturesSpec{Immediate: true},
				DeferredBlockMaps: []DeferredBlockMapSpec{
					{Name: "cells", KeyTypes: []canonicaltypes.PrimitiveAstNodeI{ctabb.U32h}},
				},
			}},
			want: "must be scalar",
		},
		{
			name: "method collides with Send",
			nodes: []NodeI{&BuilderFactoryNode{
				Name:           "badMth",
				Settings:       BuilderFactoryFeaturesSpec{Immediate: true},
				BuilderMethods: []Method{{Spec: MethodSpec{Name: "send"}}},
			}},
			want: "reserved/generated method",
		},
		{
			name: "method collides with BeginCells",
			nodes: []NodeI{&BuilderFactoryNode{
				Name:     "badDbmMth",
				Settings: BuilderFactoryFeaturesSpec{Immediate: true},
				DeferredBlockMaps: []DeferredBlockMapSpec{
					{Name: "cells", KeyTypes: []canonicaltypes.PrimitiveAstNodeI{ctabb.U32}},
				},
				BuilderMethods: []Method{{Spec: MethodSpec{Name: "beginCells"}}},
			}},
			want: "reserved/generated method",
		},
		{
			name:  "procedural unset effect when required",
			nodes: []NodeI{&ProceduralNode{Name: "op"}},
			opts:  []ValidateOption{RequireProceduralEffects()},
			want:  "unset Effect",
		},
		{
			name: "plain/evaluated arg name clash",
			nodes: []NodeI{&ProceduralNode{
				Name:   "op",
				Effect: EffectLocal,
				Arguments: ArgumentSpec{
					PlainArguments: PlainArgumentSpec{
						Names: []naming.StylableName{"val"},
						Types: []canonicaltypes.PrimitiveAstNodeI{ctabb.U32},
					},
					EvaluatedArguments: EvaluatedArgumentSpec{
						Names:         []naming.StylableName{"val"},
						AcceptedTypes: []TypeI{retType},
					},
				},
			}},
			want: "clashing argument name",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.nodes, tc.opts...)
			require.Error(t, err)
			require.ErrorContains(t, err, tc.want)
		})
	}
}
