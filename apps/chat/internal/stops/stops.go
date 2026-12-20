// Package stops holds the UI-free domain logic for conversation stops
// (ADR-0370): stop declarations, action precedence, RE2/SQL compilation,
// security vetting against the four run relations, and journal fold state.
// It must never import egui2, bindings, or widgets.
package stops

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/antlr4-go/antlr/v4"

	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/grammar1"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass"
	"github.com/stergiotis/boxer/public/db/clickhouse/dsl/nanopass/analysis"
	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

// ActionE is what a stop does when it fires, weakest first. Several stops
// firing at one check combine by maximum.
type ActionE uint8

const (
	ActionNone ActionE = iota
	// ActionPause holds the turn; the window offers Continue and Stop.
	ActionPause
	// ActionAsk holds the turn and asks in the host's queue as well.
	ActionAsk
	// ActionStop ends the turn as stopped; the conversation stays open.
	ActionStop
	// ActionEnd ends the turn and closes the conversation's run.
	ActionEnd
	// ActionClose ends the conversation and closes its window.
	ActionClose
)

var actionNames = map[ActionE]string{
	ActionPause: "pause", ActionAsk: "ask", ActionStop: "stop", ActionEnd: "end", ActionClose: "close",
}

// AllActions lists every valid stop action, weakest first.
var AllActions = []ActionE{ActionPause, ActionAsk, ActionStop, ActionEnd, ActionClose}

func (inst ActionE) String() string {
	if s, ok := actionNames[inst]; ok {
		return s
	}
	return "none"
}

// Holds reports whether the action keeps the turn waiting on the person.
func (inst ActionE) Holds() bool { return inst == ActionPause || inst == ActionAsk }

// Describe returns the plain-language explanation of the action.
func (inst ActionE) Describe() string {
	switch inst {
	case ActionPause:
		return "holds the turn until you continue it here"
	case ActionAsk:
		return "holds the turn and asks you, here and in the queue"
	case ActionStop:
		return "ends the turn; the conversation stays open"
	case ActionEnd:
		return "ends the conversation; the window stays"
	case ActionClose:
		return "ends the conversation and closes the window"
	}
	return ""
}

// ParseAction parses a stop action name.
func ParseAction(s string) (a ActionE, ok bool) {
	for k, name := range actionNames {
		if name == s {
			return k, true
		}
	}
	return
}

// Spec is a declared stop: a name, an action, and exactly one condition kind.
// Chatlet frontmatter and the Stops tab both write this JSON shape.
type Spec struct {
	Name           string   `json:"name"`
	Then           string   `json:"then"`
	After          string   `json:"after,omitempty"`
	ArtefactBytes  int      `json:"artefact_bytes,omitempty"`
	ArtefactMatch  string   `json:"artefact_match,omitempty"`
	JournalMatch   string   `json:"journal_match,omitempty"`
	In             []string `json:"in,omitempty"`
	ToolMatch      string   `json:"tool_match,omitempty"`
	ArgumentsMatch string   `json:"arguments_match,omitempty"`
	SQL            string   `json:"sql,omitempty"`
}

// Bounds on a conversation's stops (ADR-0370 §SD7).
const (
	MaxStops   = 16
	MaxName    = 40
	MaxSQL     = 4096
	MaxPattern = 512
	MaxRows    = 256
	MaxShown   = 8
	MatchClip  = 200
	MinAfter   = time.Second
)

// The four relations a stop SELECT may read.
const (
	RelJournal   = "journal"
	RelToolcalls = "toolcalls"
	RelArtefact  = "artefact"
	RelClock     = "clock"
)

var Relations = []string{RelJournal, RelToolcalls, RelArtefact, RelClock}

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// OriginE records whether a stop came from a chatlet preset or the person.
type OriginE uint8

const (
	OriginPerson OriginE = iota
	OriginPreset
)

// Compiled is a validated stop with its generated SELECT statement.
type Compiled struct {
	Spec   Spec
	Then   ActionE
	Kind   string
	Origin OriginE
	What   string
	SQL    string
}

var journalKindsDefault = []string{"reply", "outcome"}
var journalKindsAllowed = []string{"user", "reply", "outcome", "note", "completed"}

// SQLString quotes s as a ClickHouse string literal.
func SQLString(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}

// Compile constructs and validates a stop declaration.
func (inst Spec) Compile(origin OriginE) (s Compiled, err error) {
	fail := func(what string) (Compiled, error) {
		return Compiled{}, eb.Build().Str("stop", inst.Name).Errorf("stop: %s", what)
	}
	if !nameRe.MatchString(inst.Name) || len(inst.Name) > MaxName {
		return fail("a name is lower-case letters, digits and dashes, at most " + strconv.Itoa(MaxName))
	}
	then, ok := ParseAction(inst.Then)
	if !ok {
		return fail("then must be pause, ask, stop, end or close")
	}
	s = Compiled{Spec: inst, Then: then, Origin: origin}
	kinds := 0
	for _, set := range []bool{inst.After != "", inst.ArtefactBytes != 0, inst.ArtefactMatch != "", inst.JournalMatch != "", inst.ToolMatch != "", strings.TrimSpace(inst.SQL) != ""} {
		if set {
			kinds++
		}
	}
	if kinds != 1 {
		return fail("names exactly one of after, artefact_bytes, artefact_match, journal_match, tool_match and sql")
	}
	if inst.JournalMatch == "" && len(inst.In) > 0 {
		return fail("in belongs to journal_match")
	}
	if inst.ToolMatch == "" && inst.ArgumentsMatch != "" {
		return fail("arguments_match belongs to tool_match")
	}
	switch {
	case inst.After != "":
		d, derr := time.ParseDuration(inst.After)
		if derr != nil || d < MinAfter {
			return fail("after is a duration of at least " + MinAfter.String() + ", such as 90s or 15m")
		}
		ms := strconv.FormatInt(d.Milliseconds(), 10)
		s.Kind, s.What = "after", "each "+d.String()+" of the turn's working time"
		s.SQL = "SELECT turn,\n       intDiv(working_ms, " + ms + ") AS periods\nFROM clock\nWHERE working_ms >= " + ms
	case inst.ArtefactBytes != 0:
		if inst.ArtefactBytes < 0 {
			return fail("artefact_bytes is a positive number")
		}
		n := strconv.Itoa(inst.ArtefactBytes)
		s.Kind, s.What = "artefact_bytes", "each "+n+" bytes the artefact reaches"
		s.SQL = "SELECT intDiv(bytes, " + n + ") AS steps\nFROM artefact\nWHERE bytes >= " + n
	case inst.ArtefactMatch != "":
		if err = CheckPattern(inst.Name, inst.ArtefactMatch); err != nil {
			return
		}
		re := SQLString(inst.ArtefactMatch)
		s.Kind, s.What = "artefact_match", "each match of "+inst.ArtefactMatch+" in the artefact"
		s.SQL = "SELECT n,\n       substring(m[n], 1, " + strconv.Itoa(MatchClip) + ") AS match\nFROM (\n  SELECT extractAll(text, " + re + ") AS m\n  FROM artefact\n)\nARRAY JOIN arrayEnumerate(m) AS n"
	case inst.JournalMatch != "":
		if err = CheckPattern(inst.Name, inst.JournalMatch); err != nil {
			return
		}
		kindsIn := inst.In
		if len(kindsIn) == 0 {
			kindsIn = journalKindsDefault
		}
		quoted := make([]string, 0, len(kindsIn))
		for _, k := range kindsIn {
			if !slices.Contains(journalKindsAllowed, k) {
				return fail("in names " + strconv.Quote(k) + "; the kinds are " + strings.Join(journalKindsAllowed, ", "))
			}
			quoted = append(quoted, SQLString(k))
		}
		re := SQLString(inst.JournalMatch)
		s.Kind, s.What = "journal_match", "each "+strings.Join(kindsIn, " or ")+" of the turn that matches "+inst.JournalMatch
		s.SQL = "SELECT ordinal, kind,\n       substring(extract(body, " + re + "), 1, " + strconv.Itoa(MatchClip) + ") AS match\nFROM journal" +
			"\nWHERE turn = (SELECT turn FROM clock)\n  AND kind IN (" + strings.Join(quoted, ", ") + ")\n  AND match(body, " + re + ")"
	case inst.ToolMatch != "":
		if err = CheckPattern(inst.Name, inst.ToolMatch); err != nil {
			return
		}
		s.Kind, s.What = "tool_match", "each tool call of the turn named like "+inst.ToolMatch
		s.SQL = "SELECT ordinal, position, name,\n       substring(arguments, 1, " + strconv.Itoa(MatchClip) + ") AS arguments\nFROM toolcalls" +
			"\nWHERE turn = (SELECT turn FROM clock)\n  AND match(name, " + SQLString(inst.ToolMatch) + ")"
		if inst.ArgumentsMatch != "" {
			if err = CheckPattern(inst.Name, inst.ArgumentsMatch); err != nil {
				return
			}
			s.What += " with arguments like " + inst.ArgumentsMatch
			s.SQL += "\n  AND match(arguments, " + SQLString(inst.ArgumentsMatch) + ")"
		}
	default:
		s.Kind, s.What = "sql", "the rows its statement returns"
		s.SQL = CleanSQL(inst.SQL)
	}
	if err = VetSQL(inst.Name, s.SQL); err != nil {
		return Compiled{}, err
	}
	return
}

// CleanSQL strips surrounding whitespace and trailing semicolons from a stop statement.
func CleanSQL(sql string) string {
	return strings.TrimRight(strings.TrimSpace(sql), "; \t\r\n")
}

// CheckPattern validates pattern length and RE2 syntax.
func CheckPattern(name string, pattern string) (err error) {
	if len(pattern) > MaxPattern {
		return eb.Build().Str("stop", name).Int("max", MaxPattern).Errorf("stop: the pattern is too long")
	}
	if _, cerr := regexp.Compile(pattern); cerr != nil {
		return eb.Build().Str("stop", name).Str("pattern", pattern).Errorf("stop: the pattern does not compile: %w", cerr)
	}
	return
}

var unstableFunctions = []string{
	"now", "now64", "nowinblock", "today", "yesterday", "utctimestamp", "utc_timestamp", "current_timestamp", "current_date", "curdate",
	"rand", "rand32", "rand64", "randcanonical", "randconstant", "randuniform", "randnormal",
	"generateuuidv4", "generateuuidv7", "generateulid", "generatesnowflakeid",
	"sleep", "sleepeachrow",
}

// VetSQL enforces ADR-0370 §SD7: one plain-read SELECT with no SETTINGS/FORMAT,
// reading only CTEs and the four run relations, and calling no unstable functions.
func VetSQL(name string, sql string) (err error) {
	fail := func(format string, args ...any) error {
		return eb.Build().Str("stop", name).Errorf("stop: "+format, args...)
	}
	if strings.TrimSpace(sql) == "" {
		return fail("the statement is empty")
	}
	if len(sql) > MaxSQL {
		return fail("the statement is longer than %d bytes", MaxSQL)
	}
	if n := len(analysis.SplitStatements(sql)); n != 1 {
		return fail("one statement, not %d", n)
	}
	pr, perr := nanopass.Parse(sql)
	if perr != nil {
		return fail("the statement does not parse as a SELECT: %w", perr)
	}
	class, witnesses, cerr := analysis.ClassifyQuerySecurity(pr)
	if cerr != nil {
		return fail("the statement cannot be classified: %w", cerr)
	}
	if class != analysis.QuerySecurityRead {
		why := class.String()
		if len(witnesses) > 0 {
			why = witnesses[0].Describe() + " " + witnesses[0].Name
		}
		return fail("the statement must only read the run's relations: %s", why)
	}
	if len(nanopass.FindAll(pr.Tree, func(ctx antlr.ParserRuleContext) bool { _, is := ctx.(*grammar1.SettingsClauseContext); return is })) > 0 {
		return fail("the statement may carry no SETTINGS clause")
	}
	if len(nanopass.FindAll(pr.Tree, func(ctx antlr.ParserRuleContext) bool {
		q, is := ctx.(*grammar1.QueryStmtContext)
		return is && q.FORMAT() != nil
	})) > 0 {
		return fail("the statement may carry no FORMAT clause")
	}
	scopes, serr := nanopass.BuildScopes(pr, "")
	if serr != nil {
		return fail("the statement's tables cannot be resolved: %w", serr)
	}
	foreign := func(database string, table string) (name string, is bool) {
		if database != "" {
			return database + "." + table, true
		}
		return table, !slices.Contains(Relations, table)
	}
	// Scope by scope: a WITH name stands for its query only where it is
	// visible, and for a table everywhere else.
	for _, sc := range nanopass.FlattenScopes(scopes) {
		for _, ts := range sc.Tables {
			if ts.IsCTE || ts.IsSubquery || ts.IsFunction {
				continue
			}
			if name, is := foreign(ts.Database, ts.Table); is {
				return fail("the statement reads %s; it may read %s", name, strings.Join(Relations, ", "))
			}
		}
	}
	if fns := analysis.TableFunctionsReadingNamed(pr); len(fns) > 0 {
		return fail("the statement reads a table through %s(); it may read %s", fns[0], strings.Join(Relations, ", "))
	}
	for _, ref := range analysis.InOperandTables(pr) {
		if name, is := foreign(ref.Database, ref.Table); is {
			return fail("the statement may read %s as a table on the right of IN; it may read %s. Use has(%s, …) for an array column", name, strings.Join(Relations, ", "), name)
		}
	}
	for _, fn := range analysis.ExtractFunctions(pr) {
		if slices.Contains(unstableFunctions, strings.ToLower(fn.Name)) {
			return fail("%s() differs at every check, so the stop would fire at every check; read the clock relation for time", fn.Name)
		}
	}
	return
}

// Set is the ordered list of stops in force in a conversation.
type Set []Compiled

// CompileSet constructs a list of declarations of one origin, rejecting duplicate names.
func CompileSet(specs []Spec, origin OriginE) (set Set, err error) {
	for _, spec := range specs {
		s, cerr := spec.Compile(origin)
		if cerr != nil {
			return nil, cerr
		}
		set = append(set, s)
	}
	return set, set.Check()
}

// Check rejects a set that exceeds MaxStops or contains duplicate names.
func (inst Set) Check() (err error) {
	if len(inst) > MaxStops {
		return eb.Build().Int("count", len(inst)).Int("max", MaxStops).Errorf("stop: too many stops")
	}
	seen := make(map[string]struct{}, len(inst))
	for _, s := range inst {
		if _, dup := seen[s.Spec.Name]; dup {
			return eb.Build().Str("stop", s.Spec.Name).Errorf("stop: two stops share a name")
		}
		seen[s.Spec.Name] = struct{}{}
	}
	return
}

// Specs returns the set's underlying declarations.
func (inst Set) Specs() (out []Spec) {
	for _, s := range inst {
		out = append(out, s.Spec)
	}
	return
}

// Find returns the stop with the given name.
func (inst Set) Find(name string) (s Compiled, ok bool) {
	for _, c := range inst {
		if c.Spec.Name == name {
			return c, true
		}
	}
	return
}
