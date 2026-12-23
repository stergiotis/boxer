package carrierclient

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A pane has no name, so a person's view of the tree leaves it out, and a
// program that asks for areas gets it with what it holds below it.
func TestSelectNodesKeepsAreasOnRequest(t *testing.T) {
	snap := &TreeSnapshot{Nodes: []*TreeNode{
		{Id: 1, Role: "window", Name: "App", Children: []uint64{2, 5}},
		{Id: 2, Role: "generic_container", Parent: 1, Children: []uint64{3}},
		{Id: 3, Role: "main", Parent: 2, Children: []uint64{4}},
		{Id: 4, Role: "button", Name: "Run", Parent: 3},
		{Id: 5, Role: "pane", Parent: 1},
	}}
	plain := SelectNodes(snap, TreeFilter{})
	assert.Equal(t, []int{0, 1}, plain.Depth, "a window and its button")
	with := SelectNodes(snap, TreeFilter{Areas: true})
	roles := make([]string, 0, len(with.Nodes))
	for _, n := range with.Nodes {
		roles = append(roles, n.GetRole())
	}
	assert.Equal(t, []string{"window", "main", "button", "pane"}, roles)
	assert.Equal(t, []int{0, 1, 2, 1}, with.Depth)
}
