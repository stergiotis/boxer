package configview

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/stergiotis/boxer/public/config/env"
	"github.com/stergiotis/boxer/public/keelson/runtime/help/search"
	"github.com/stergiotis/boxer/public/keelson/runtime/problems"
)

// masked stands for a secret value. Its width is fixed, so it does not give
// the length away.
const masked = "********"

// varRow is one variable as of one read.
type varRow struct {
	spec env.Spec
	// raw is what the environment holds, set whether it holds anything.
	raw string
	set bool
	// value is what the program uses and source where it comes from.
	value  string
	source env.ValueSourceE
	// invalid says why raw is not a value of the variable, so that the default
	// is used instead; "" when it is.
	invalid string
	// file is the variable that can name a file to read a secret from.
	file string
}

// isSet reports whether anything sets the variable: the environment, even to
// a value that is not valid, a flag, a file or the program.
func (inst *varRow) isSet() bool {
	return inst.set || inst.source != env.ValueSourceDefault
}

// readVars reads every declared variable, sorted by category and name.
func readVars() (rows []varRow) {
	specs := env.All()
	rows = make([]varRow, 0, len(specs))
	for _, s := range specs {
		v, ok := env.LookupVar(s.Name)
		if !ok {
			continue
		}
		r := varRow{spec: s}
		r.raw, r.set = v.Lookup()
		r.value, r.source = env.Effective(v)
		if err := env.CheckValue(s, r.raw); err != nil {
			r.invalid = err.Error()
		}
		if sv, isString := v.(*env.StringVar); isString && sv.FileVar() != nil {
			r.file = sv.FileVar().Spec().Name
		}
		rows = append(rows, r)
	}
	sortVars(rows)
	return
}

func sortVars(rows []varRow) {
	slices.SortFunc(rows, func(a, b varRow) int {
		return cmp.Or(cmp.Compare(a.spec.Category, b.spec.Category), cmp.Compare(a.spec.Name, b.spec.Name))
	})
}

// matcher is a search as a battery: patterns separated by spaces, all of which
// have to match the name, the description or the flag of a variable.
type matcher struct{ search.Battery }

func matcherOf(query string) matcher { return matcher{search.ParseQuery(query)} }

func (inst matcher) literal() bool {
	return slices.ContainsFunc(inst.Patterns, func(p search.PatternT) bool { return p.Literal })
}

func (inst matcher) matches(s *env.Spec) bool {
	for i := range inst.Patterns {
		p := &inst.Patterns[i]
		if !p.Matches(s.Name) && !p.Matches(s.Description) && !p.Matches(s.CliFlagName) {
			return false
		}
	}
	return true
}

// filterVars is the rows that match, in their order; an empty category keeps
// every one.
func filterVars(rows []varRow, m matcher, onlySet bool, category string) (out []varRow) {
	for i := range rows {
		r := &rows[i]
		if (onlySet && !r.isSet()) || (category != "" && string(r.spec.Category) != category) || !m.matches(&r.spec) {
			continue
		}
		out = append(out, *r)
	}
	return
}

// counts is a number of variables and how many of them something sets.
type counts struct{ all, set int }

func countMatches(rows []varRow, m matcher) (n counts) {
	for i := range rows {
		if m.matches(&rows[i].spec) {
			n.add(&rows[i])
		}
	}
	return
}

func (inst *counts) add(r *varRow) {
	inst.all++
	if r.isSet() {
		inst.set++
	}
}

// section is the variables of one category.
type section struct {
	category string
	title    string
	rows     []varRow
	n        counts
}

// groupBySection splits rows sorted by category into sections, by title.
func groupBySection(rows []varRow) (out []section) {
	out = []section{}
	for i := range rows {
		cat := string(rows[i].spec.Category)
		if n := len(out); n == 0 || out[n-1].category != cat {
			out = append(out, section{category: cat, title: sectionTitle(cat)})
		}
		s := &out[len(out)-1]
		s.rows = append(s.rows, rows[i])
		s.n.add(&rows[i])
	}
	slices.SortStableFunc(out, func(a, b section) int {
		return cmp.Compare(strings.ToLower(a.title), strings.ToLower(b.title))
	})
	return
}

// sectionTitles words the categories whose token does not say it.
var sectionTitles = map[string]string{
	string(env.CategoryDev):             "Development",
	string(env.CategoryDocgen):          "Documentation",
	string(env.CategoryLLM):             "Language models",
	string(env.CategoryTestIntegration): "Integration tests",
	"boxer-sqlapplet":                   "SQL applets",
	"boxer-agentconsole":                "Agent console",
	"boxer-imagescope":                  "Image viewer",
	"boxer-mdedit":                      "Markdown editor",
	"boxer-remoteview":                  "Remote viewer",
	"boxer-sqlappletcreator":            "SQL applet creator",
	"boxer-lading":                      "File snapshots",
	"runinfo":                           "Run identity",
}

// sectionTitle is a category as a heading. Categories are an open vocabulary
// (ADR-0009 §2), so one nobody worded here is made readable: "boxer-play" is
// Play.
func sectionTitle(category string) (title string) {
	if title = sectionTitles[category]; title != "" {
		return
	}
	title = strings.ReplaceAll(strings.TrimPrefix(category, "boxer-"), "-", " ")
	first, size := utf8.DecodeRuneInString(title)
	if size == 0 {
		return "Other"
	}
	return string(unicode.ToUpper(first)) + title[size:]
}

// shownValue is a value as the window shows it, and whether something in it is
// withheld: a secret, or the password in an address (env.RedactURL).
func shownValue(s *env.Spec, value string, reveal bool) (text string, withheld bool) {
	switch {
	case value == "" || reveal:
		return value, false
	case s.Sensitive:
		return masked, true
	}
	text = env.RedactURL(value)
	return text, text != value
}

// sourceText says where the value in use comes from.
func sourceText(r *varRow) string {
	switch r.source {
	case env.ValueSourceEnv:
		return "The environment the program was started in"
	case env.ValueSourceFlag:
		if r.spec.CliFlagName != "" {
			return "The command line, --" + r.spec.CliFlagName
		}
		return "The command line"
	case env.ValueSourceFile:
		return "The file " + r.file + " names"
	case env.ValueSourceOverride:
		return "The program itself, which set it after it started"
	}
	if r.set {
		return "The default, because what the environment holds is not valid"
	}
	return "The default: nothing sets it"
}

// typeText names a type to the person.
func typeText(t env.TypeE) string {
	switch t {
	case env.TypeString:
		return "Text"
	case env.TypeBool:
		return "true or false"
	case env.TypeInt64:
		return "Whole number"
	case env.TypeFloat64:
		return "Number"
	case env.TypeDuration:
		return "Duration"
	case env.TypePath:
		return "Path"
	case env.TypeCategorialString:
		return "One of a list"
	}
	return string(t)
}

// exampleOf is a line that sets the variable, with a value of its type.
func exampleOf(s *env.Spec) string {
	value := "text"
	switch s.Type {
	case env.TypeBool:
		value = "true"
		if s.Default == "true" {
			value = "false"
		}
	case env.TypeInt64, env.TypeFloat64:
		value = "10"
	case env.TypeDuration:
		value = "30s"
	case env.TypePath:
		value = "/path/to/it"
	case env.TypeCategorialString:
		value = s.Allowed[0]
		if value == s.Default && len(s.Allowed) > 1 {
			value = s.Allowed[1]
		}
	}
	if s.Default != "" && !s.Sensitive && s.Type != env.TypeBool && s.Type != env.TypeCategorialString {
		value = env.RedactURL(s.Default)
	}
	return s.Name + "=" + shellWord(value)
}

var plainWord = regexp.MustCompile(`^[\w./:@%+=,-]+$`)

// shellWord quotes a value for a shell where it needs it.
func shellWord(s string) string {
	if plainWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

const (
	srcInvalid = "invalid"
	srcUnread  = "unread"
)

// publishProblems puts on the board what somebody set and the program does not
// use: a value of the wrong type, and a name nothing reads.
func publishProblems(board *problems.Board, rows []varRow, findings []env.EnvFinding) {
	var ps []problems.Problem
	for i := range rows {
		if r := &rows[i]; r.invalid != "" {
			ps = append(ps, problems.Problem{Code: "value_not_valid", Severity: problems.SeverityWarning, Anchor: r.spec.Name,
				Message: r.spec.Name + " has no effect: " + r.invalid + ". " + usedInstead(&r.spec)})
		}
	}
	board.Set(srcInvalid, ps...)
	ps = nil
	for _, f := range findings {
		msg := f.Name + " is set, but no program here reads it. Check its spelling."
		if f.Kind == env.EnvFindingRetired {
			msg = f.Name + " is set, but it is no longer read."
			if f.Retired.ReplacedBy != "" {
				msg += " Set " + f.Retired.ReplacedBy + " instead."
			}
		}
		ps = append(ps, problems.Problem{Code: "name_not_read", Severity: problems.SeverityWarning, Anchor: f.Name, Message: msg})
	}
	board.Set(srcUnread, ps...)
}

// usedInstead says what stands in for a value that is not valid.
func usedInstead(s *env.Spec) string {
	if s.Default == "" {
		return "The variable counts as not set."
	}
	return fmt.Sprintf("The default, %s, is used.", s.Default)
}
