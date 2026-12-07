package doclint

import (
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func collectFindings(t *testing.T, rule RuleI, roots []string) (out []Finding) {
	t.Helper()
	for f, err := range rule.Check(roots) {
		require.NoError(t, err)
		out = append(out, f)
	}
	return
}

func TestRuleDL005DetectsBannedFilenames(t *testing.T) {
	rule := NewRuleDL005()
	findings := collectFindings(t, rule, []string{"testdata/dl005"})
	bases := map[string]bool{}
	for _, f := range findings {
		require.Equal(t, "DL005", f.RuleId)
		require.Equal(t, FindingSeverityError, f.Severity)
		bases[filepath.Base(f.Path)] = true
	}
	require.True(t, bases["SPEC.md"], "SPEC.md should be flagged")
	require.True(t, bases["DESIGN.md"], "DESIGN.md should be flagged")
	require.False(t, bases["ok.md"], "ok.md must not be flagged")
}

func TestRuleDL001ValidatesFrontMatter(t *testing.T) {
	rule := NewRuleDL001()
	findings := collectFindings(t, rule, []string{"testdata/dl001"})

	type bucket struct {
		base string
		msg  string
	}
	var buckets []bucket
	for _, f := range findings {
		require.Equal(t, "DL001", f.RuleId)
		require.Equal(t, FindingSeverityError, f.Severity)
		buckets = append(buckets, bucket{filepath.Base(f.Path), f.Message})
	}

	hasFor := func(base string) bool {
		for _, b := range buckets {
			if b.base == base {
				return true
			}
		}
		return false
	}

	require.True(t, hasFor("no_frontmatter.md"), "missing front-matter must be flagged")
	require.True(t, hasFor("invalid_status.md"), "invalid status must be flagged")
	require.True(t, hasFor("invalid_type.md"), "invalid type must be flagged")
	require.False(t, hasFor("compliant.md"), "compliant fixture must not be flagged")
	require.False(t, hasFor("compliant_adr.md"), "compliant ADR fixture must not be flagged")
}

func TestExtractFrontMatter(t *testing.T) {
	cases := []struct {
		name string
		in   string
		fm   string
		body string
		ok   bool
	}{
		{"none", "# Hello\n", "", "", false},
		{"basic", "---\ntype: reference\nstatus: stable\n---\n# Body\n", "type: reference\nstatus: stable", "# Body\n", true},
		{"crlf", "---\r\ntype: reference\r\nstatus: stable\r\n---\r\n# Body\r\n", "type: reference\nstatus: stable", "# Body\n", true},
		{"no_close", "---\ntype: reference\n", "", "", false},
		{"empty_meta", "---\n---\n# Body\n", "", "# Body\n", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fm, body, ok := ExtractFrontMatter([]byte(c.in))
			require.Equal(t, c.ok, ok)
			require.Equal(t, c.fm, string(fm))
			require.Equal(t, c.body, string(body))
		})
	}
}

func TestRuleDL003ChecksReviewMetadata(t *testing.T) {
	rule := NewRuleDL003()
	findings := collectFindings(t, rule, []string{"testdata/dl003"})
	type entry struct {
		base string
		msg  string
	}
	var entries []entry
	for _, f := range findings {
		require.Equal(t, "DL003", f.RuleId)
		entries = append(entries, entry{filepath.Base(f.Path), f.Message})
	}

	hasFor := func(base string) bool {
		for _, e := range entries {
			if e.base == base {
				return true
			}
		}
		return false
	}
	severityFor := func(base string) FindingSeverityE {
		for _, f := range findings {
			if filepath.Base(f.Path) == base {
				return f.Severity
			}
		}
		return 0
	}

	require.True(t, hasFor("missing_reviewed_by.md"))
	require.True(t, hasFor("missing_reviewed_date.md"))
	require.True(t, hasFor("invalid_date.md"))
	require.Equal(t, FindingSeverityWarn, severityFor("invalid_date.md"))
	require.False(t, hasFor("compliant.md"))
	require.False(t, hasFor("draft_no_review_needed.md"))
}

func TestRuleDL004ChecksBannerConsistency(t *testing.T) {
	rule := NewRuleDL004()
	findings := collectFindings(t, rule, []string{"testdata/dl004"})
	bases := map[string]bool{}
	for _, f := range findings {
		require.Equal(t, "DL004", f.RuleId)
		require.Equal(t, FindingSeverityError, f.Severity)
		bases[filepath.Base(f.Path)] = true
	}
	require.True(t, bases["draft_no_banner.md"])
	require.True(t, bases["draft_wrong_banner.md"])
	require.True(t, bases["stable_with_banner.md"])
	require.False(t, bases["draft_with_banner.md"])
	require.False(t, bases["stable_no_banner.md"])
	require.False(t, bases["proposed_with_banner.md"])
}

func TestDetectStatusBanner(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		found bool
		state string
	}{
		{"none", "# Hello\n", false, ""},
		{"canonical_draft", "> **Status: draft — pre-human-review.** Not verified; do not cite as authoritative.\n\n# Body\n", true, "draft"},
		{"canonical_proposed", "> **Status: proposed — pre-human-review.** Decision under consideration.\n", true, "proposed"},
		{"trailing_prose", "> **Status: draft — pre-human-review.** Not verified against the current documentation standard; migrated from `FFFI.md`. Do not cite as authoritative.\n", true, "draft"},
		{"leading_blanks", "\n\n> **Status: draft — pre-human-review.** ok.\n", true, "draft"},
		{"first_blockquote_not_banner", "> a regular blockquote\n\nbody\n", false, ""},
		{"first_line_not_blockquote", "# Heading\n\n> **Status: draft — pre-human-review.** later.\n", false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			found, state := DetectStatusBanner([]byte(c.body))
			require.Equal(t, c.found, found)
			require.Equal(t, c.state, state)
		})
	}
}

func TestRuleDL010ChecksAdrSections(t *testing.T) {
	rule := NewRuleDL010()
	findings := collectFindings(t, rule, []string{"testdata/dl010"})
	type entry struct {
		base string
		msg  string
	}
	var entries []entry
	for _, f := range findings {
		require.Equal(t, "DL010", f.RuleId)
		require.Equal(t, FindingSeverityError, f.Severity)
		entries = append(entries, entry{filepath.Base(f.Path), f.Message})
	}

	countFor := func(base string) (n int) {
		for _, e := range entries {
			if e.base == base {
				n++
			}
		}
		return
	}

	require.Equal(t, 0, countFor("compliant_adr.md"))
	require.Equal(t, 1, countFor("missing_consequences.md"))
	require.Equal(t, 2, countFor("missing_multiple.md"))
	require.Equal(t, 0, countFor("non_adr.md"), "non-ADR files must not be checked by DL010")
	require.Equal(t, 0, countFor("descriptive_status.md"), "descriptive section suffix must satisfy presence check")
}

func TestRuleDL011ReportsOpenDrafts(t *testing.T) {
	rule := NewRuleDL011()
	findings := collectFindings(t, rule, []string{"testdata/dl011"})
	bases := map[string]string{}
	for _, f := range findings {
		require.Equal(t, "DL011", f.RuleId)
		require.Equal(t, FindingSeverityInfo, f.Severity)
		bases[filepath.Base(f.Path)] = f.Message
	}
	require.Contains(t, bases, "draft_doc.md")
	require.Contains(t, bases["draft_doc.md"], "draft")
	require.Contains(t, bases, "proposed_adr.md")
	require.Contains(t, bases["proposed_adr.md"], "proposed")
	require.NotContains(t, bases, "stable_doc.md")
	require.NotContains(t, bases, "accepted_adr.md")
}

func TestExtractH2TitlesAndPresence(t *testing.T) {
	body := []byte("# H1\n\n## Context\n\nfoo\n\n## Status — overridden\n\nbar\n\n## Decision\n")
	titles := extractH2Titles(body)
	require.True(t, isSectionPresent(titles, "Context"))
	require.True(t, isSectionPresent(titles, "Decision"))
	require.True(t, isSectionPresent(titles, "Status"), "descriptive suffix should still satisfy 'Status'")
	require.False(t, isSectionPresent(titles, "Consequences"))
}

func TestRuleDL006FlagsBareDirectoryNames(t *testing.T) {
	rule := NewRuleDL006()
	findings := collectFindings(t, rule, []string{"testdata/dl006"})
	bases := map[string][]string{}
	for _, f := range findings {
		require.Equal(t, "DL006", f.RuleId)
		require.Equal(t, FindingSeverityWarn, f.Severity)
		bases[filepath.Base(f.Path)] = append(bases[filepath.Base(f.Path)], f.Message)
	}
	require.Contains(t, bases, "bare_name.md")
	require.NotContains(t, bases, "qualified.md")
	require.NotContains(t, bases, "file_link.md")
	require.NotContains(t, bases, "external.md")
	require.NotContains(t, bases, "anchor.md")
}

func TestRuleDL007FlagsBrokenLinks(t *testing.T) {
	rule := NewRuleDL007()
	findings := collectFindings(t, rule, []string{"testdata/dl007"})
	bases := map[string]bool{}
	for _, f := range findings {
		require.Equal(t, "DL007", f.RuleId)
		require.Equal(t, FindingSeverityError, f.Severity)
		bases[filepath.Base(f.Path)] = true
	}
	require.True(t, bases["broken_link.md"])
	require.False(t, bases["all_resolve.md"])
	require.False(t, bases["external_only.md"])
	require.False(t, bases["anchor_only.md"])
	require.False(t, bases["sibling.md"])
	require.False(t, bases["notebook_figure.md"], "a val: figure names a value, not a file")
}

func TestIsExternalUrlSkipsNotebookFigures(t *testing.T) {
	require.True(t, isExternalUrl("val:stats.rows"))
	require.True(t, isExternalUrl("val:stats.p99@gloss/duration"))
	require.False(t, isExternalUrl("./val.md"))
	require.False(t, isExternalUrl("values/val:x.md"))
}

func TestIsGitIgnoredTreeMatchesAncestors(t *testing.T) {
	// gitIgnoredSet collapses a fully-ignored directory to one entry, so the
	// files beneath it are only reachable by walking up.
	ignored := map[string]struct{}{
		filepath.Join("/repo", "doc", "leeway-map"): {},
		filepath.Join("/repo", "notes.md"):          {},
	}
	require.True(t, isGitIgnoredTree(ignored, "/repo/doc/leeway-map"))
	require.True(t, isGitIgnoredTree(ignored, "/repo/doc/leeway-map/VALUE-PROPOSITION.md"))
	require.True(t, isGitIgnoredTree(ignored, "/repo/doc/leeway-map/nested/deep/x.svg"))
	require.True(t, isGitIgnoredTree(ignored, "/repo/notes.md"))
	require.False(t, isGitIgnoredTree(ignored, "/repo/doc/leeway-mapping.md"),
		"prefix match must not count as an ancestor")
	require.False(t, isGitIgnoredTree(ignored, "/repo/doc/adr/0001-x.md"))
	require.False(t, isGitIgnoredTree(nil, "/repo/doc/leeway-map/x.md"),
		"empty set (git unavailable) matches nothing")
}

func TestRuleDL007FlagsGitIgnoredTargets(t *testing.T) {
	// A link into a git-ignored directory stat's fine here and is absent from
	// every clean checkout, so it must be reported like a missing target
	// rather than passing locally and failing first in CI.
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "ignored"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "tracked"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ignored", "notes.md"), []byte("x\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "tracked", "notes.md"), []byte("x\n"), 0o644))
	doc := filepath.Join(dir, "doc.md")
	require.NoError(t, os.WriteFile(doc, []byte(
		"[gone](./ignored/notes.md)\n[dir](./ignored)\n[kept](./tracked/notes.md)\n"), 0o644))

	ignored := map[string]struct{}{filepath.Join(dir, "ignored"): {}}
	var findings []Finding
	cont, err := checkOneDL007(doc, ignored, func(f Finding, e error) bool {
		require.NoError(t, e)
		findings = append(findings, f)
		return true
	})
	require.NoError(t, err)
	require.True(t, cont)
	require.Len(t, findings, 2, "both the file and the directory link are ignored; ./tracked is not")
	for _, f := range findings {
		require.Equal(t, "DL007", f.RuleId)
		require.Equal(t, FindingSeverityError, f.Severity)
		require.Contains(t, f.Message, "git-ignored")
	}
	require.Equal(t, int32(1), findings[0].Line)
	require.Equal(t, int32(2), findings[1].Line)

	// Same document, no ignored set: the rule degrades to plain existence.
	findings = nil
	_, err = checkOneDL007(doc, nil, func(f Finding, e error) bool {
		findings = append(findings, f)
		return true
	})
	require.NoError(t, err)
	require.Empty(t, findings)
}

func TestExtractInlineLinks(t *testing.T) {
	body := []byte("intro [first](./a.md) prose\n[second](https://example.com)\n[`third`](../b)\n")
	links := extractInlineLinks(body)
	require.Len(t, links, 3)
	require.Equal(t, "first", links[0].Text)
	require.Equal(t, "./a.md", links[0].URL)
	require.Equal(t, int32(1), links[0].Line)
	require.Equal(t, "second", links[1].Text)
	require.Equal(t, int32(2), links[1].Line)
	require.Equal(t, "`third`", links[2].Text)
	require.Equal(t, "../b", links[2].URL)
}

func TestExtractInlineLinksSkipsFencedCodeBlocks(t *testing.T) {
	body := []byte("real [outside](./real.md)\n\n```markdown\nfake [inside](./nope.md)\n```\n\nreal [after](./real2.md)\n")
	links := extractInlineLinks(body)
	require.Len(t, links, 2, "links inside ```...``` blocks must be skipped")
	require.Equal(t, "outside", links[0].Text)
	require.Equal(t, "after", links[1].Text)
}

func TestRuleDL009ChecksGoDocComments(t *testing.T) {
	rule := NewRuleDL009()
	findings := collectFindings(t, rule, []string{"testdata/dl009"})
	type entry struct {
		base     string
		msg      string
		severity FindingSeverityE
	}
	var entries []entry
	for _, f := range findings {
		require.Equal(t, "DL009", f.RuleId)
		entries = append(entries, entry{filepath.Base(f.Path), f.Message, f.Severity})
	}

	hasOn := func(base, want string) bool {
		for _, e := range entries {
			if e.base == base && strings.Contains(e.msg, want) {
				return true
			}
		}
		return false
	}
	severityOn := func(base, want string) FindingSeverityE {
		for _, e := range entries {
			if e.base == base && strings.Contains(e.msg, want) {
				return e.severity
			}
		}
		return 0
	}
	countFor := func(base string) (n int) {
		for _, e := range entries {
			if e.base == base {
				n++
			}
		}
		return
	}

	require.Equal(t, 0, countFor("compliant.go"), "compliant fixture must produce no findings")

	require.True(t, hasOn("missing_doc.go", "Foo"))
	require.True(t, hasOn("missing_doc.go", "ExportedType"))
	require.True(t, hasOn("missing_doc.go", "ExportedConst"))
	require.Equal(t, FindingSeverityInfo, severityOn("missing_doc.go", "Foo"),
		"missing doc comments are info-severity (baseline cleanup gap)")

	require.True(t, hasOn("wrong_prefix.go", "does not begin with 'Bar'"))
	require.Equal(t, FindingSeverityWarn, severityOn("wrong_prefix.go", "does not begin with 'Bar'"),
		"existing comment with wrong prefix is warn-severity (active style violation)")

	require.True(t, hasOn("no_period.go", "does not end with"))
	require.Equal(t, FindingSeverityWarn, severityOn("no_period.go", "does not end with"))

	require.Equal(t, 0, countFor("unexported.go"))
}

func TestEndsWithSentenceTerminator(t *testing.T) {
	require.True(t, endsWithSentenceTerminator("Foo does X."))
	require.True(t, endsWithSentenceTerminator("Stop!"))
	require.True(t, endsWithSentenceTerminator("Why?"))
	require.False(t, endsWithSentenceTerminator("Foo does X"))
	require.False(t, endsWithSentenceTerminator(""))
}

func TestIsInScopeForDL009(t *testing.T) {
	require.True(t, IsInScopeForDL009("public/foo/bar.go"))
	require.False(t, IsInScopeForDL009("public/foo/bar_test.go"))
	require.False(t, IsInScopeForDL009("public/foo/bar.gen.go"))
	require.False(t, IsInScopeForDL009("public/foo/bar.out.go"))
	require.False(t, IsInScopeForDL009("public/foo/bar.idl.go"))
	require.False(t, IsInScopeForDL009("doc/standard.md"))
}

func TestIsInScopeForDL001ModuleRootReadme(t *testing.T) {
	moduleRoot := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(moduleRoot, "go.mod"), []byte("module x\n"), 0o644))
	rootReadme := filepath.Join(moduleRoot, "README.md")
	require.NoError(t, os.WriteFile(rootReadme, []byte("# x\n"), 0o644))
	require.False(t, IsInScopeForDL001(rootReadme, "README.md"),
		"module-root README.md (sibling of go.mod) must be out of scope")

	pkgDir := filepath.Join(moduleRoot, "pkg")
	require.NoError(t, os.Mkdir(pkgDir, 0o755))
	pkgReadme := filepath.Join(pkgDir, "README.md")
	require.NoError(t, os.WriteFile(pkgReadme, []byte("# pkg\n"), 0o644))
	require.True(t, IsInScopeForDL001(pkgReadme, "README.md"),
		"package-level README.md (no sibling go.mod) must remain in scope")
}

func TestIsInScopeForDL001ClaudeShim(t *testing.T) {
	require.False(t, IsInScopeForDL001(filepath.Join("repo", "CLAUDE.md"), "CLAUDE.md"),
		"CLAUDE.md agent-instruction shim must be out of scope")
	require.True(t, IsInScopeForDL001(filepath.Join("repo", "AGENTS.md"), "AGENTS.md"),
		"AGENTS.md carries front-matter and must remain in scope")
}

func TestRuleDL008ChecksGoDocLinks(t *testing.T) {
	rule := NewRuleDL008()
	findings := collectFindings(t, rule, []string{"testdata/dl008"})
	type entry struct {
		base string
		msg  string
	}
	var entries []entry
	for _, f := range findings {
		require.Equal(t, "DL008", f.RuleId)
		require.Equal(t, FindingSeverityWarn, f.Severity)
		entries = append(entries, entry{filepath.Base(f.Path), f.Message})
	}

	hasOn := func(base, want string) bool {
		for _, e := range entries {
			if e.base == base && strings.Contains(e.msg, want) {
				return true
			}
		}
		return false
	}
	countFor := func(base string) (n int) {
		for _, e := range entries {
			if e.base == base {
				n++
			}
		}
		return
	}

	require.Equal(t, 0, countFor("compliant.go"), "compliant fixture must produce no findings")
	require.True(t, hasOn("broken.go", "[DoesNotExist]"))
	require.True(t, hasOn("broken.go", "[AlsoMissing]"))
	require.False(t, hasOn("broken.go", "[Foo]"), "valid same-package reference must not be flagged")
	require.Equal(t, 0, countFor("excluded_forms.go"),
		"qualified [pkg.Sym], lowercase, generic [T], slice/array brackets must all be ignored in v1")
}

func TestFindDL008CandidatesSkipsCodeBlocks(t *testing.T) {
	text := "Foo references [Real].\n\n\tindented code uses [FakeInBlock]\n\nplain prose [AnotherReal]\n"
	cands := findDL008Candidates(text, token.Position{Line: 1})
	got := make([]string, 0, len(cands))
	for _, c := range cands {
		got = append(got, c.name)
	}
	require.Equal(t, []string{"Real", "AnotherReal"}, got)
}

func TestFindDL008CandidatesSkipsBacktickSpans(t *testing.T) {
	text := "describing the `[Name]` syntax matches no candidate, but [RealRef] does"
	cands := findDL008Candidates(text, token.Position{Line: 1})
	require.Len(t, cands, 1)
	require.Equal(t, "RealRef", cands[0].name)
}

func TestParseFormatAndSeverity(t *testing.T) {
	f, err := ParseFormat("json")
	require.NoError(t, err)
	require.Equal(t, FormatJson, f)
	_, err = ParseFormat("xml")
	require.Error(t, err)

	s, err := ParseSeverity("error")
	require.NoError(t, err)
	require.Equal(t, FindingSeverityError, s)
	_, err = ParseSeverity("panic")
	require.Error(t, err)
}

// SetExclude is the per-repository policy surface that replaced a `grep -Ev`
// duplicated between a consumer's lint script and its editor hook (ADR-0179).
func TestSetExcludeDropsFindingsByPath(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "attic"), 0o755))
	// Both lack front-matter, so both trip DL001.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "kept.md"), []byte("# kept\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "attic", "old.md"), []byte("# old\n"), 0o644))

	count := func(l *Linter) (paths []string) {
		paths = make([]string, 0, 4)
		for f, err := range l.Run([]string{dir}) {
			require.NoError(t, err)
			if f.RuleId == "DL001" {
				paths = append(paths, filepath.Base(f.Path))
			}
		}
		return
	}

	plain := NewLinter()
	plain.Register(NewRuleDL001())
	assert.ElementsMatch(t, []string{"kept.md", "old.md"}, count(plain))

	filtered := NewLinter()
	filtered.Register(NewRuleDL001())
	filtered.SetExclude([]string{"attic/"})
	assert.Equal(t, []string{"kept.md"}, count(filtered))
}

// DL015 reports a stable stamp older than the file's last edit. The last-edit
// date is stated here rather than read from git: the fixtures and this
// assertion land in one commit, so their real history is younger than either.
func TestRuleDL015ReportsStaleStamps(t *testing.T) {
	rule := newRuleDL015With(func(path string) (string, bool) {
		switch filepath.Base(path) {
		case "stale_stamp.md":
			return "2026-06-30", true
		case "fresh_stamp.md":
			return "2026-06-01", true // same day as the stamp: the restamp itself
		}
		return "2026-06-30", true
	})
	findings := collectFindings(t, rule, []string{"testdata/dl015"})
	bases := map[string]string{}
	for _, f := range findings {
		require.Equal(t, "DL015", f.RuleId)
		require.Equal(t, FindingSeverityWarn, f.Severity)
		bases[filepath.Base(f.Path)] = f.Message
	}
	require.Contains(t, bases, "stale_stamp.md")
	require.Contains(t, bases["stale_stamp.md"], "2026-01-10")
	require.Contains(t, bases["stale_stamp.md"], "2026-06-30")
	require.NotContains(t, bases, "fresh_stamp.md", "a same-day edit is the restamp, not drift")
	require.NotContains(t, bases, "draft_doc.md", "a draft makes no verification claim")
	require.NotContains(t, bases, "placeholder_stamp.md", "a template placeholder is not a date")
}

// Without a last-edit date — no repository, no history, no git — the rule says
// nothing rather than guessing.
func TestRuleDL015IsSilentWithoutHistory(t *testing.T) {
	rule := newRuleDL015With(func(string) (string, bool) { return "", false })
	findings := collectFindings(t, rule, []string{"testdata/dl015"})
	require.Empty(t, findings)
}

func TestRuleDL007PercentDecodesLinkTargets(t *testing.T) {
	// A link is a URL: a file with a space in its name is linked as
	// 'Architecture%20Overview.md'. Stat'ing the encoded form reported an
	// existing file as missing.
	rule := NewRuleDL007()
	findings := collectFindings(t, rule, []string{"testdata/dl007"})
	bases := map[string]bool{}
	for _, f := range findings {
		bases[filepath.Base(f.Path)] = true
	}
	require.False(t, bases["percent_encoded.md"], "decoded target exists; must not be flagged")
	require.True(t, bases["percent_encoded_broken.md"], "decoding must not conjure a missing file")
	require.Equal(t, "Architecture Overview.md", percentDecodePath("Architecture%20Overview.md"))
	require.Equal(t, "plain.md", percentDecodePath("plain.md"))
	require.Equal(t, "bad%zz.md", percentDecodePath("bad%zz.md"), "malformed escape is left as written")
}

func TestForEachBacktickToken(t *testing.T) {
	body := []byte("a `one` and `two words`\n```\n`fenced`\n```\n[`linked`](./x.md) ``\n")
	var got []backtickToken
	forEachBacktickToken(body, func(tok backtickToken) bool {
		got = append(got, tok)
		return true
	})
	require.Len(t, got, 3)
	require.Equal(t, backtickToken{Text: "one", Line: 1}, got[0])
	require.Equal(t, backtickToken{Text: "two words", Line: 1}, got[1])
	require.Equal(t, backtickToken{Text: "linked", Line: 5, InLinkText: true}, got[2])
}

// newDL017Repo stands up a repository-shaped tree: a '.git' marker, the
// top-level directories the fixture names, and the files that must resolve.
// The fixture Markdown is copied in so the rule sees the same text a
// checked-in doc would, against a tree the test controls.
func newDL017Repo(t *testing.T, fixture string) (dir string) {
	t.Helper()
	dir = t.TempDir()
	for _, d := range []string{".git", "doc", filepath.Join("public", "pkg"), "scripts"} {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, d), 0o755))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "doc", "existing.md"), []byte("x\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "doc", "sibling.md"), []byte("x\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "public", "pkg", "file.go"), []byte("package pkg\n"), 0o644))
	src, err := os.ReadFile(filepath.Join("testdata", "dl017", fixture))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "doc", fixture), src, 0o644))
	return
}

func TestRuleDL017FlagsUnresolvedBacktickedPaths(t *testing.T) {
	dir := newDL017Repo(t, "paths.md")
	findings := collectFindings(t, NewRuleDL017(), []string{filepath.Join(dir, "doc")})
	var msgs []string
	var lines []int32
	for _, f := range findings {
		require.Equal(t, "DL017", f.RuleId)
		require.Equal(t, FindingSeverityWarn, f.Severity)
		require.Equal(t, "paths.md", filepath.Base(f.Path))
		msgs = append(msgs, f.Message)
		lines = append(lines, f.Line)
	}
	require.Len(t, findings, 2, "exactly the two missing paths: %v", msgs)
	require.Contains(t, msgs[0], "'doc/phantom/2026_07_31__x.md'")
	require.Contains(t, msgs[1], "'./nope.md'")
	require.Equal(t, []int32{13, 14}, lines, "front-matter offset applied")
}

func TestRuleDL017ReportsGitIgnoredPaths(t *testing.T) {
	dir := newDL017Repo(t, "paths.md")
	doc := filepath.Join(dir, "doc", "ignored.md")
	require.NoError(t, os.WriteFile(doc, []byte("see `doc/existing.md` and `doc/sibling.md`\n"), 0o644))
	ignored := map[string]struct{}{filepath.Join(dir, "doc", "sibling.md"): {}}
	var findings []Finding
	rule := NewRuleDL017()
	cont, err := rule.checkOne(doc, ignored, func(f Finding, e error) bool {
		require.NoError(t, e)
		findings = append(findings, f)
		return true
	})
	require.NoError(t, err)
	require.True(t, cont)
	require.Len(t, findings, 1)
	require.Contains(t, findings[0].Message, "git-ignored")
	require.Contains(t, findings[0].Message, "'doc/sibling.md'")
}

func TestClassifyBacktickPath(t *testing.T) {
	top := map[string]struct{}{"doc": {}, "public": {}}
	cases := []struct {
		tok       string
		path      string
		candidate bool
	}{
		{"doc/x.md", "doc/x.md", true},
		{"doc/", "doc/", true},
		{"./x.md", "./x.md", true},
		{"public/gov/doclint/gov_doclint.go:42", "public/gov/doclint/gov_doclint.go", true},
		{"../boxer/doc/x.md", "", false},
		{"/etc/passwd", "", false},
		{"doc/adr/NNNN-<slug>.md", "", false},
		{"public/*/README.md", "", false},
		{"doc/{a,b}.md", "", false},
		{"scripts/$name.sh", "", false},
		{"doc/adr/0001-….md", "", false},
		{"doc/a b.md", "", false},
		{"github.com/stergiotis/boxer", "", false},
		{"doc", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		path, cand := classifyBacktickPath(c.tok, top)
		assert.Equal(t, c.candidate, cand, c.tok)
		if c.candidate {
			assert.Equal(t, c.path, path, c.tok)
		}
	}
	_, cand := classifyBacktickPath("doc/x.md", nil)
	assert.False(t, cand, "outside any repository only './' spans are candidates")
	_, cand = classifyBacktickPath("./x.md", nil)
	assert.True(t, cand)
}

func TestRuleDL016FlagsLinePins(t *testing.T) {
	dir := newDL017Repo(t, "pins.md")
	findings := collectFindings(t, NewRuleDL016(), []string{filepath.Join(dir, "doc")})
	var pinned []string
	for _, f := range findings {
		require.Equal(t, "DL016", f.RuleId)
		require.Equal(t, FindingSeverityInfo, f.Severity)
		require.Equal(t, "pins.md", filepath.Base(f.Path))
		require.Contains(t, f.Message, "name the symbol")
		pinned = append(pinned, f.Message)
	}
	require.Len(t, findings, 3, "%v", pinned)
	require.Contains(t, pinned[0], "'statemanagement.go:244'")
	require.Contains(t, pinned[1], "'public/gov/doclint/gov_doclint.go:10-20'")
	require.Contains(t, pinned[2], "'doc/DOCUMENTATION_STANDARD.md:406'")
	require.Equal(t, int32(10), findings[0].Line)
}

func TestMatchLinePin(t *testing.T) {
	for tok, want := range map[string]string{
		"a.go:1":               "a.go",
		"dir/b.md:12-14":       "dir/b.md",
		"localhost:8080":       "",
		"example.com:443":      "",
		"file.go":              "",
		"file.go:abc":          "",
		"pkg.Type.Method:1":    "",
		"x.go:1:2":             "",
		"src/main.rs:99":       "src/main.rs",
		"scripts/ci/lint.sh:5": "scripts/ci/lint.sh",
	} {
		path, pinned := matchLinePin(tok)
		assert.Equal(t, want != "", pinned, tok)
		assert.Equal(t, want, path, tok)
	}
}

func TestDefaultLinterCarriesNewRules(t *testing.T) {
	ids := map[string]bool{}
	for _, r := range NewDefaultLinter().rules {
		ids[r.Id()] = true
	}
	require.True(t, ids["DL016"])
	require.True(t, ids["DL017"])
	require.True(t, ids["DL018"])
}

func TestRuleDL018ReportsProposedDocsAcceptedOnesLinkTo(t *testing.T) {
	findings := collectFindings(t, NewRuleDL018(), []string{"testdata/dl018"})
	bases := map[string]string{}
	var order []string
	for _, f := range findings {
		require.Equal(t, "DL018", f.RuleId)
		require.Equal(t, FindingSeverityWarn, f.Severity)
		bases[filepath.Base(f.Path)] = f.Message
		order = append(order, filepath.Base(f.Path))
	}
	require.Equal(t, []string{"proposed spaced.md", "proposed_target.md"}, order, "one finding per target, sorted by path")

	msg := bases["proposed_target.md"]
	require.Contains(t, msg, "linked from 2 accepted docs")
	require.Contains(t, msg, "accepted_a.md:12", "first link of a source, a fragment link folded into it")
	require.Contains(t, msg, "accepted_b.md:15", "a link without ./ resolves the same way")
	require.Contains(t, bases["proposed spaced.md"], "linked from 1 accepted doc: ")
	require.Contains(t, bases["proposed spaced.md"], "accepted_c.md:12", "percent-decoded, resolved from a subdirectory")

	require.NotContains(t, bases, "proposed_other.md", "linked only from a fence and from a proposed doc")
	require.NotContains(t, bases, "accepted_target.md", "an accepted target is settled")
	require.NotContains(t, bases, "proposed_source.md", "nothing links to it")
}

// A file reached through two roots is one file: its links are not counted twice.
func TestRuleDL018CountsEachSourceOnce(t *testing.T) {
	findings := collectFindings(t, NewRuleDL018(), []string{"testdata/dl018", "testdata/dl018/sub", "testdata/dl018"})
	require.Len(t, findings, 2)
	for _, f := range findings {
		if filepath.Base(f.Path) == "proposed_target.md" {
			require.Contains(t, f.Message, "linked from 2 accepted docs")
		}
	}
}

func TestDL018MessageCapsTheSourceList(t *testing.T) {
	var sources []dl018Source
	for i := range 7 {
		sources = append(sources, dl018Source{path: "a" + string(rune('0'+i)) + ".md", line: int32(i + 1)})
	}
	msg := dl018Message(sources)
	require.Contains(t, msg, "linked from 7 accepted docs: a0.md:1, a1.md:2, a2.md:3, a3.md:4, a4.md:5, +2 more")
	require.NotContains(t, msg, "a5.md")
}
