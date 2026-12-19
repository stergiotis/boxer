package opfsm

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestStateOf(t *testing.T) {
	now := time.Now().UTC()
	v := View{
		Current: "running",
		States:  []string{"idle", "running", "done"},
		Edges: []Edge{
			{From: "idle", To: "running", Label: "start"},
			{From: "running", To: "done", Label: "finish"},
			{From: "running", To: "idle", Label: "cancel"},
		},
		History: []Step{{From: "idle", To: "running", At: now}},
	}

	s := StateOf(v)
	assert.Equal(t, "running", s.Current)
	assert.Equal(t, v.History, s.History)
	assert.Equal(t, []Edge{
		{From: "running", To: "done", Label: "finish"},
		{From: "running", To: "idle", Label: "cancel"},
	}, s.Next)

	terminal := StateOf(View{Current: "done", Edges: v.Edges})
	assert.Equal(t, "done", terminal.Current)
	assert.Empty(t, terminal.Next)
}
