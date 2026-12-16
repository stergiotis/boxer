package llm

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/agentrun"
	"github.com/stergiotis/boxer/public/keelson/runtime/cell"
	"github.com/stergiotis/boxer/public/keelson/runtime/queryengine"
	"github.com/stergiotis/boxer/public/llm/openaichat"
)

// What describe foretells is what the walls do, for every tier, confined or
// not, on both lanes, under two declared boundaries.
func TestTheForecastOfALaneIsWhatItsWallsDo(t *testing.T) {
	managed := cell.Defaults()
	managed.Clearances.ModelRoute = agentrun.TierGreen
	for name, decl := range map[string]cell.Declaration{"defaults": cell.Defaults(), "cleared to green": managed} {
		t.Run(name, func(t *testing.T) {
			seen := map[AdmissionE]bool{}
			cli, svc, _ := serve(t, Config{Endpoint: "http://127.0.0.1:1/v1", Model: "small", Client: &fakeProvider{}, Cell: &decl,
				Far: LaneConfig{Endpoint: "https://api.example.net/v1", Model: "big", Client: &fakeProvider{}}})
			d, err := cli.Describe(context.Background())
			require.NoError(t, err)
			assert.Equal(t, svc.Describe().Lanes[1].Admits, d.Lanes[1].Admits, "the wire carries it")
			for _, lane := range Routes {
				l, ok := d.Lane(lane)
				require.True(t, ok)
				for tier := agentrun.TierClear; tier <= agentrun.TierRed; tier++ {
					for _, s := range []queryengine.SensitivityE{queryengine.SensitivityOrdinary, queryengine.SensitivityConfined} {
						_, err := cli.Complete(context.Background(), Request{Purpose: "test/admission", Route: lane, Tier: uint8(tier), Sensitivity: s,
							Messages: []openaichat.Message{{Role: openaichat.ChatRoleUser, Content: "hi"}}})
						got := AdmissionFree
						var refused *RefusedError
						if errors.As(err, &refused) {
							got = AdmissionRefused
							if refused.NeedsApproval() {
								got = AdmissionAsks
							}
						} else {
							require.NoError(t, err)
						}
						want := l.Admits.Of(uint8(tier), s == queryengine.SensitivityConfined)
						assert.Equal(t, got, want, "%s, %s, %v", lane, tier, s)
						seen[want] = true
					}
				}
			}
			assert.True(t, seen[AdmissionFree] && seen[AdmissionRefused])
			if name != "defaults" {
				assert.True(t, seen[AdmissionAsks], "the boundary has a tier the person may approve")
			}
		})
	}
	assert.Equal(t, AdmissionUnknown, LaneAdmissions{}.Of(0, false), "a service that does not say")
}
