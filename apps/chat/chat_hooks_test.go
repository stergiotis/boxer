package chat

import (
	"encoding/json/v2"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agent"
	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/harness"
	"github.com/stergiotis/boxer/public/keelson/runtime/inprocbus"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// TestProfilesMountSeam_ADR0335 verifies ADR-0335 SD1-SD3: a host hands a
// custom profile registry via ProfilesMountKey, invalid profiles refuse Mount,
// all profiles publish to keelson('harness_profiles'), presets can select a
// host-mounted profile, and unknown profile ids refuse the first send naming
// the registered ids.
func TestProfilesMountSeam_ADR0335(t *testing.T) {
	def := DefaultProfile()
	ext := DefaultProfile()
	ext.Id = "extended"
	ext.ToolMode = ToolModeParallelReads
	ext.RoundsMax = 128
	ext.MaxDirectTools = 16
	ext.SubrunRoundsMax = 24
	ext.SubrunsTotalMax = 24
	require.NoError(t, ext.Validate())
	assert.NotEqual(t, def.Fingerprint(), ext.Fingerprint())

	reg := &harness.Registry[ProfileT]{}
	require.NoError(t, reg.Add(def.Id, def))
	require.NoError(t, reg.Add(ext.Id, ext))

	// Invalid registry refuses Mount.
	badReg := &harness.Registry[ProfileT]{}
	bad := DefaultProfile()
	bad.Id = "broken"
	bad.ToolMode = "unknown-mode"
	require.NoError(t, badReg.Add(bad.Id, bad))
	badMC := app.NewStaticMountContext(ManifestId, zerolog.Nop(), nil, nil, nil)
	badMC.SetMountValue(ProfilesMountKey{}, badReg)
	badApp := newApp()
	require.Error(t, badApp.Mount(badMC))

	// Valid registry mounts, publishes all entries, and resolves preset's profile.
	preset := Preset{
		Manifest: BaseManifestFor("github.com/stergiotis/boxer/apps/chatlet/test-extended"),
		Book:     "test",
		System:   "Extended coding test prompt.",
		Apps:     true,
		Launch:   true,
		Allow:    "outside",
		Changes:  "apply",
		Reach:    "host",
		Unpaced:  true,
		Rounds:   110,
		Profile:  "extended",
		Subruns:  &SubrunsPreset{Kinds: []string{"work"}, Max: 2, Total: 20, Rounds: 20, Windows: "open", Destinations: []string{"git"}},
	}
	preset.Manifest.Display = "Test Extended"
	preset.Manifest.Summary = "Test preset selecting a mounted profile"
	preset.Manifest.Kind = app.KindChatlet
	rawApp, err := NewPreset(preset)
	require.NoError(t, err)
	inst := rawApp.(*App)

	mc := app.NewStaticMountContext(preset.Manifest.Id, zerolog.Nop(), nil, nil, nil)
	mc.SetMountValue(ProfilesMountKey{}, reg)
	require.Same(t, reg, ProfilesOf(mc))
	require.NoError(t, inst.Mount(mc))
	t.Cleanup(func() { _ = inst.Unmount(mc) })

	assert.Equal(t, float64(110), inst.rounds, "rounds re-clamped to mounted profile's RoundsMax")
	assert.True(t, inst.limit.unpaced, "preset Unpaced sets window unpaced limit")

	var pubIds []string
	for _, row := range harness.PublishedProfiles() {
		if row.App == string(ManifestId) {
			pubIds = append(pubIds, row.Id)
		}
	}
	assert.Contains(t, pubIds, "default")
	assert.Contains(t, pubIds, "extended")

	// Unknown profile id refuses first send naming registered ids (ADR-0335 §SD2).
	missingPreset := preset
	missingPreset.Profile = "nonexistent"
	missingRaw, err := NewPreset(missingPreset)
	require.NoError(t, err)
	missingInst := missingRaw.(*App)
	require.NoError(t, missingInst.Mount(mc))
	t.Cleanup(func() { _ = missingInst.Unmount(mc) })

	_, err = missingInst.resolveProfile()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nonexistent")
	assert.Contains(t, err.Error(), "default")
	assert.Contains(t, err.Error(), "extended")
}

// TestParallelReadsToolMode executes contiguous read-only tool calls
// concurrently while recording intents before execution and outcomes in reply
// order.
func TestParallelReadsToolMode(t *testing.T) {
	bus := inprocbus.NewInst(zerolog.Nop())

	type readArgs struct {
		Tag string `json:"tag"`
	}
	type readRes struct {
		Tag string `json:"tag"`
	}
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	ready := make(chan struct{})
	var readyOnce sync.Once

	slowOps := func() *appops.Set[*note, noteSnap] {
		s := appops.NewSet(func(d *note) noteSnap { return noteSnap{text: d.text} })
		s.Resource("text", "note text", func(d *note) any { return d.text })
		appops.Query(s, app.OperationSpec{Name: "slow_read", Version: 1, Summary: "read slowly", Reads: []string{"text"}, Agents: true, Fork: app.OperationForkReadShared},
			func(_ noteSnap, in readArgs) (readRes, error) {
				cur := inFlight.Add(1)
				for {
					prev := maxInFlight.Load()
					if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
						break
					}
				}
				if cur >= 2 {
					readyOnce.Do(func() { close(ready) })
				} else {
					select {
					case <-ready:
					case <-time.After(2 * time.Second):
					}
				}
				inFlight.Add(-1)
				return readRes{Tag: in.Tag}, nil
			})
		return s
	}()

	model := &scriptedModel{replies: []openaichat.CompletionResponse{
		toolCall("r0", "request_access", `{"plan":"parallel reads","open":[{"app":"notes"}]}`),
		toolCall("r1", "open_window", `{"app":"notes"}`),
		{
			FinishReason: "tool_calls",
			ToolCalls: []openaichat.ToolCall{
				{Id: "c1", Name: "call_operation", Arguments: `{"window":100,"operation":"slow_read","args":{"tag":"first"}}`},
				{Id: "c2", Name: "call_operation", Arguments: `{"window":100,"operation":"slow_read","args":{"tag":"second"}}`},
			},
		},
		{Content: "done", FinishReason: "stop"},
	}}

	_, coord, cli, req, ctx := coordRigCfg(t, bus, model, false, slowOps, nil, nil)

	p := DefaultProfile()
	p.Id = "parallel-test"
	p.ToolMode = ToolModeParallelReads
	reg := &harness.Registry[ProfileT]{}
	require.NoError(t, reg.Add(p.Id, p))
	coord.profiles = reg
	coord.preset = &Preset{Profile: p.Id}

	out, err := runTurn(ctx, cli, coord, req, nil)
	require.NoError(t, err)
	assert.Equal(t, "done", out.final.Content)
	assert.GreaterOrEqual(t, maxInFlight.Load(), int32(2), "two contiguous query operations must execute concurrently")

	// Verify journal recorded both intents before both outcomes, in reply order.
	entries := coord.journalNow().Entries()
	var order []string
	for _, e := range entries {
		if e.Kind == agentrun.KindIntent && e.Name == "call_operation" {
			var a struct {
				Args struct {
					Tag string `json:"tag"`
				} `json:"args"`
			}
			_ = json.Unmarshal([]byte(e.Arguments), &a)
			order = append(order, "intent:"+a.Args.Tag)
		}
		if e.Kind == agentrun.KindOutcome && (e.Name == "c1" || e.Name == "c2") {
			order = append(order, "outcome:"+e.Name)
		}
	}
	assert.Equal(t, []string{"intent:first", "intent:second", "outcome:c1", "outcome:c2"}, order)
}

// TestSubrunDestinationsForwarding verifies that allowed non-notify parent
// destinations (such as git:<repo>) are forwarded to derived sub-run tasks
// while notify destinations are always refused.
func TestSubrunDestinationsForwarding(t *testing.T) {
	coord := newCoordinator(nil, nil, "c1")
	coord.mu.Lock()
	coord.grant = agent.Grant{
		Handle: "h1",
		Terms: &agent.GrantTerms{
			Destinations: []string{"git:/tmp/repo", "notify:some.app", "keelson:apps"},
		},
	}
	coord.mu.Unlock()

	lim := subrunLimits{windows: true, destinations: []string{"git"}}
	got, errMsg := coord.subrunDestinations(map[string]any{}, lim, subrunKindWork, true)
	assert.Empty(t, errMsg)
	assert.Equal(t, []string{"git:/tmp/repo"}, got, "auto-forwards matching non-notify classes from parent grant")

	got, errMsg = coord.subrunDestinations(map[string]any{}, lim, subrunKindVerify, false)
	assert.Empty(t, errMsg)
	assert.Empty(t, got, "windowless verify sub-run does not auto-inherit destinations")

	got, errMsg = coord.subrunDestinations(map[string]any{"destinations": []any{"notify:some.app"}}, lim, subrunKindWork, true)
	assert.NotEmpty(t, errMsg)
	assert.Empty(t, got)

	got, errMsg = coord.subrunDestinations(map[string]any{"destinations": []any{"keelson:apps"}}, lim, subrunKindWork, true)
	assert.NotEmpty(t, errMsg, "unlisted class refused when preset narrows subruns.destinations")
	assert.Empty(t, got)

	got, errMsg = coord.subrunDestinations(map[string]any{"destinations": []any{"git:/tmp/repo"}}, lim, subrunKindWork, true)
	assert.Empty(t, errMsg)
	assert.Equal(t, []string{"git:/tmp/repo"}, got)
}
