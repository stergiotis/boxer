package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/stergiotis/boxer/public/keelson/runtime/app"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops"
	"github.com/stergiotis/boxer/public/keelson/runtime/appops/opengine"
)

func TestPolicyStandingConsentWhenTaintedAndTestGrants(t *testing.T) {
	ctx := context.Background()

	type gitRunArgs struct {
		Repo string `json:"repo"`
	}
	gitOps := func() *appops.Set[*doc, docSnap] {
		s := appops.NewSet(func(d *doc) docSnap { return docSnap{text: d.text} })
		s.Resource("text", "the text", func(d *doc) any { return d.text })
		appops.Query(s, app.OperationSpec{Name: "get_text", Version: 1, Summary: "read the text", Reads: []string{"text"}, Agents: true, Untrusted: true},
			func(sn docSnap, _ appops.None) (textResult, error) { return textResult{Text: sn.text}, nil })
		appops.Command(s, app.OperationSpec{Name: "git_exec", Version: 1, Summary: "run a command in a git repo",
			Effect: app.OperationEffectConsequential, Reads: []string{"text"}, Agents: true,
			Consent: app.OperationConsent{Class: app.ConsentClassGit, Arg: "repo"}},
			func(d *doc, _ app.OperationCall, _ gitRunArgs) (appops.None, error) { return appops.None{}, nil })
		appops.Command(s, app.OperationSpec{Name: "publish_text", Version: 1, Summary: "publish text under a name",
			Effect: app.OperationEffectConsequential, Reads: []string{"text"}, Agents: true,
			Consent: app.OperationConsent{Class: app.ConsentClassPublish, Arg: "name"}},
			func(d *doc, _ app.OperationCall, _ publishArgs) (appops.None, error) { return appops.None{}, nil })
		return s
	}()

	setup := func(t *testing.T, testGrants bool, policy Policy) (*rig, Grant) {
		t.Helper()
		reg := app.NewRegistry()
		require.NoError(t, reg.RegisterFactory(app.Manifest{Id: docAppId, Display: "Doc", Summary: "edit a doc",
			Surface: app.SurfaceWindowed, Topics: []app.TopicT{app.Topics()[0]}, Operations: gitOps.Catalog()},
			func() (app.AppI, error) { return nil, nil }))
		r := newRigWith(t, func(cfg *Config) {
			cfg.Registry = reg
			cfg.TestGrants = testGrants
			cfg.Coordinators = []string{"test.coordinator"}
			cfg.Policy = policy
		})
		r.host.mu.Lock()
		d := r.host.docs[r.docKey]
		r.host.engines[r.docKey] = opengine.New(t.Context(), gitOps.Catalog(), gitOps.Bind(d))
		r.host.mu.Unlock()
		r.host.frame(r.docKey)

		if !testGrants {
			go func() { r.person(true, nil) }()
		}
		g, err := r.cli.Request(ctx, GrantRequest{
			Plan:         "work in repo and publish",
			Entries:      []GrantEntry{{Instance: r.docKey, Mode: ModeAct}},
			Destinations: []string{"git:/tmp/work", "publish:rep_"},
		})
		require.NoError(t, err)
		return r, g
	}

	t.Run("standing consent allowed only for listed class after taint", func(t *testing.T) {
		r, g := setup(t, false, Policy{
			StandingConsentWhenTainted: []string{app.ConsentClassGit},
			UnattendedWhenTainted:      true,
		})
		// Taint conversation by reading untrusted content.
		q := r.call(g, "q1", "get_text", "{}")
		require.Equal(t, "completed", q.Phase)
		_, err := r.cli.Read(ctx, g.Handle, q.ResultRef)
		require.NoError(t, err)

		// git_exec is covered by StandingConsentWhenTainted=["git"] and git:/tmp/work.
		out := r.call(g, "g1", "git_exec", `{"repo":"/tmp/work"}`)
		assert.Equal(t, "accepted", out.Phase, "listed class retains standing consent after taint")

		// Non-matching path still requires confirmation.
		outOther := r.call(g, "g2", "git_exec", `{"repo":"/tmp/other"}`)
		assert.Equal(t, "proposed", outOther.Phase, "ungranted path must not be covered")

		// publish_text is NOT listed in StandingConsentWhenTainted so taint still gates it.
		outPub := r.call(g, "p1", "publish_text", `{"name":"rep_1"}`)
		assert.Equal(t, "proposed", outPub.Phase, "unlisted consent class remains gated after taint")
		assert.Contains(t, outPub.Reason, "untrusted")

		// UnattendedWhenTainted permits autoDecides when unattended is enabled.
		r.svc.mu.Lock()
		tk := r.svc.tasks[g.Handle]
		c := Unlimited()
		req := &request{state: reqStatePending, task: tk, ceiling: &c}
		r.svc.cfg.Unattended = true
		auto := r.svc.autoDecides(req)
		r.svc.mu.Unlock()
		if Unattended {
			assert.True(t, auto, "UnattendedWhenTainted admits autoDecides within ceiling")
		} else {
			assert.False(t, auto)
		}
	})

	t.Run("test grants allow consented consequential only when opted in", func(t *testing.T) {
		rStrict, gStrict := setup(t, true, Policy{})
		outStrict := rStrict.call(gStrict, "g1", "git_exec", `{"repo":"/tmp/work"}`)
		assert.Equal(t, "input_required", outStrict.Phase, "zero-value policy keeps TestGrants consequential refusal")

		rOpt, gOpt := setup(t, true, Policy{
			StandingConsentWhenTainted: []string{app.ConsentClassGit},
			TestGrantsAllowConsented:   true,
		})
		outOpt := rOpt.call(gOpt, "g1", "git_exec", `{"repo":"/tmp/work"}`)
		assert.Equal(t, "accepted", outOpt.Phase, "TestGrantsAllowConsented admits covered consequential op")

		outMissing := rOpt.call(gOpt, "g2", "git_exec", `{"repo":"/tmp/other"}`)
		assert.Equal(t, "input_required", outMissing.Phase, "TestGrantsAllowConsented still refuses uncovered path")
	})
}

func TestGitDestinationPathBoundary(t *testing.T) {
	cap, err := ParseDestination("git:/srv/app")
	require.NoError(t, err)
	assert.Equal(t, DestKindConsent, cap.Kind)

	// Exact directory, trailing slash, and nested subdirectories match.
	for _, okVal := range []string{"/srv/app", "/srv/app/", "/srv/app/sub", "/srv/app/sub/deep"} {
		assert.True(t, cap.Matches("git:"+okVal), "Matches should admit %s", okVal)
		assert.True(t, cap.MatchesConsentValue(app.ConsentClassGit, okVal), "MatchesConsentValue should admit %s", okVal)
	}
	// Sibling directories using '-', '_', '.', ':' or traversal MUST be refused.
	for _, badVal := range []string{
		"/srv/app-prod",
		"/srv/app_secrets",
		"/srv/app.bak",
		"/srv/app:x",
		"/srv/application",
		"/srv/app/../other",
		"/srv/other",
	} {
		assert.False(t, cap.Matches("git:"+badVal), "Matches must refuse sibling/traversal %s", badVal)
		assert.False(t, cap.MatchesConsentValue(app.ConsentClassGit, badVal), "MatchesConsentValue must refuse sibling/traversal %s", badVal)
	}
}
