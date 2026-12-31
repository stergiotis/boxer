package eh

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/fxamacker/cbor/v2"
	"github.com/stergiotis/boxer/public/config/env"
)

// FormatError produces a human-readable, terminal-friendly representation of
// an error tree. It walks the error's Unwrap chain, deduplicates messages that
// are embedded by fmt.Errorf's %w wrapping, merges overlapping stack traces
// into annotated stacks, and adapts its output complexity to the error.
//
//   - A simple error with no wrapping prints as a one-liner with a location and stack.
//   - A linear wrap chain prints as a causal chain with a single merged stack.
//   - A tree (errors.Join) prints branches with per-branch stacks.
//
// The output is written to w. If w is nil, os.Stderr is used.
func FormatError(w io.Writer, err error) {
	FormatErrorWithStack(w, err)
}

// FormatErrorS is a convenience wrapper that returns the formatted string.
func FormatErrorS(err error) string {
	var b strings.Builder
	FormatError(&b, err)
	return b.String()
}

// ---------------------------------------------------------------------------
// Internal error tree representation
// ---------------------------------------------------------------------------

// errNode is one node in the unwrapped error tree.
type errNode struct {
	ownMessage  string
	fullMessage string
	location    string
	function    string
	data        string
	trace       StackTrace
	children    []*errNode
}

func (n *errNode) isSimple() bool {
	return len(n.children) == 0
}

func (n *errNode) isLinearChain() bool {
	if len(n.children) != 1 {
		return len(n.children) == 0
	}
	return n.children[0].isLinearChain()
}

// linearChain returns all nodes in a single-wrap chain from outermost to innermost.
func (n *errNode) linearChain() []*errNode {
	chain := []*errNode{n}
	cur := n
	for len(cur.children) == 1 {
		cur = cur.children[0]
		chain = append(chain, cur)
	}
	return chain
}

// isJoinNode returns true if this node is a Join-produced error whose own message
// is just the concatenation of its children (no additional context). These nodes
// are transparent in the tree display.
func (n *errNode) isJoinNode() bool {
	if len(n.children) < 2 {
		return false
	}
	if n.location != "" || n.data != "" {
		return false
	}
	childTexts := make([]string, len(n.children))
	for i, c := range n.children {
		childTexts[i] = c.fullMessage
	}
	return n.fullMessage == strings.Join(childTexts, "\n")
}

func buildErrorTree(err error) *errNode {
	var seen errorSet
	return buildErrorTreeSeen(err, &seen)
}

func buildErrorTreeSeen(err error, seen *errorSet) *errNode {
	if err == nil || !seen.add(err) {
		return nil
	}

	node := &errNode{
		fullMessage: err.Error(),
	}

	if st, ok := err.(stackTracerI); ok {
		trace := st.StackTrace()
		if len(trace) > 0 {
			node.trace = trace
			node.location = shortenPath(trace[0].File) + ":" + strconv.Itoa(trace[0].Line)
			node.function = trace[0].ShortFunction()
		}
	}

	if esd, ok := err.(ErrorWithStructuredDataI); ok {
		data := esd.GetCBORStructuredData()
		if len(data) > 0 {
			diag, diagErr := cbor.Diagnose(data)
			if diagErr == nil {
				node.data = diag
			}
		}
	}

	for _, child := range unwrapChildren(err) {
		if cn := buildErrorTreeSeen(child, seen); cn != nil {
			node.children = append(node.children, cn)
		}
	}

	node.ownMessage = node.fullMessage
	return node
}

// deduplicateMessages strips the child's full message text from the parent's
// message, since fmt.Errorf("%s: %w", ctx, inner) produces "ctx: <inner.Error()>"
// and repeating the full inner text at every level is noise.
func (n *errNode) deduplicateMessages() {
	for _, child := range n.children {
		child.deduplicateMessages()
	}

	if len(n.children) == 1 {
		childFull := n.children[0].fullMessage
		if childFull != "" {
			if idx := strings.LastIndex(n.ownMessage, childFull); idx > 0 {
				prefix := strings.TrimRight(n.ownMessage[:idx], ": ")
				suffix := strings.TrimLeft(n.ownMessage[idx+len(childFull):], ": ")
				switch {
				case prefix != "" && suffix != "":
					n.ownMessage = prefix + " " + suffix
				case prefix != "":
					n.ownMessage = prefix
				case suffix != "":
					n.ownMessage = suffix
				}
			}
		}
	} else if len(n.children) > 1 {
		childTexts := make([]string, len(n.children))
		for i, c := range n.children {
			childTexts[i] = c.fullMessage
		}
		joinedText := strings.Join(childTexts, "\n")
		if joinedText != "" {
			if idx := strings.LastIndex(n.ownMessage, joinedText); idx > 0 {
				prefix := strings.TrimRight(n.ownMessage[:idx], ": ")
				suffix := strings.TrimLeft(n.ownMessage[idx+len(joinedText):], ": ")
				switch {
				case prefix != "" && suffix != "":
					n.ownMessage = prefix + " " + suffix
				case prefix != "":
					n.ownMessage = prefix
				case suffix != "":
					n.ownMessage = suffix
				}
			}
		}
	}
}

// ---------------------------------------------------------------------------
// Path shortening
// ---------------------------------------------------------------------------

func shortenPath(path string) string {
	if goroot := detectedGoRoot(); goroot != "" && strings.HasPrefix(path, goroot) {
		return "$GOROOT" + path[len(goroot):]
	}

	gopath := env.GoPath.Get()
	if gopath == "" {
		gopath = filepath.Join(env.Home.Get(), "go")
	}
	gopathSrc := gopath + "/src/"
	if strings.HasPrefix(path, gopathSrc) {
		return path[len(gopathSrc):]
	}

	if wd, err := os.Getwd(); err == nil && strings.HasPrefix(path, wd+"/") {
		return "./" + path[len(wd)+1:]
	}

	return path
}

// ---------------------------------------------------------------------------
// Output formatters
// ---------------------------------------------------------------------------

const (
	ansiDim    = "\033[2m"
	ansiBold   = "\033[1m"
	ansiRed    = "\033[31m"
	ansiYellow = "\033[33m"
	ansiCyan   = "\033[36m"
	ansiReset  = "\033[0m"
)

func formatSimple(w io.Writer, n *errNode) {
	_, _ = fmt.Fprintf(w, "%s%sError:%s %s\n", ansiBold, ansiRed, ansiReset, n.ownMessage)
	if n.location != "" {
		_, _ = fmt.Fprintf(w, "    %sat %s%s (%s)\n", ansiDim, ansiReset, n.function, n.location)
	}
	if n.data != "" {
		_, _ = fmt.Fprintf(w, "    %sdata:%s %s\n", ansiCyan, ansiReset, n.data)
	}
}

func formatLinearChain(w io.Writer, root *errNode) {
	chain := root.linearChain()

	_, _ = fmt.Fprintf(w, "%s%sError:%s %s\n", ansiBold, ansiRed, ansiReset, chain[0].ownMessage)
	if chain[0].location != "" {
		_, _ = fmt.Fprintf(w, "│   %sat %s%s (%s)\n", ansiDim, ansiReset, chain[0].function, chain[0].location)
	}
	if chain[0].data != "" {
		_, _ = fmt.Fprintf(w, "│   %sdata:%s %s\n", ansiCyan, ansiReset, chain[0].data)
	}

	for i, node := range chain[1:] {
		isLast := i == len(chain)-2
		connector := "├── "
		prefix := "│   "
		if isLast {
			connector = "└── "
			prefix = "    "
		}

		_, _ = fmt.Fprintf(w, "%s%scause:%s %s\n", connector, ansiYellow, ansiReset, node.ownMessage)
		if node.location != "" {
			_, _ = fmt.Fprintf(w, "%s%sat %s%s (%s)\n", prefix, ansiDim, ansiReset, node.function, node.location)
		}
		if node.data != "" {
			_, _ = fmt.Fprintf(w, "%s%sdata:%s %s\n", prefix, ansiCyan, ansiReset, node.data)
		}
	}

	var deepestTrace StackTrace
	for _, node := range chain {
		if len(node.trace) > len(deepestTrace) {
			deepestTrace = node.trace
		}
	}

	if len(deepestTrace) > 0 {
		_, _ = fmt.Fprintln(w)
		printMergedStack(w, deepestTrace, chain)
	}
}

func formatTree(w io.Writer, n *errNode) {
	if n.isJoinNode() {
		_, _ = fmt.Fprintf(w, "%s%sError:%s multiple errors\n", ansiBold, ansiRed, ansiReset)
		formatTreeChildren(w, n, "")
		return
	}
	_, _ = fmt.Fprintf(w, "%s%sError:%s %s\n", ansiBold, ansiRed, ansiReset, n.ownMessage)
	if n.location != "" {
		_, _ = fmt.Fprintf(w, "│   %sat %s%s (%s)\n", ansiDim, ansiReset, n.function, n.location)
	}
	if n.data != "" {
		_, _ = fmt.Fprintf(w, "│   %sdata:%s %s\n", ansiCyan, ansiReset, n.data)
	}
	formatTreeChildren(w, n, "")
}

func formatTreeChildren(w io.Writer, n *errNode, rail string) {
	// Flatten transparent join children while preserving order.
	flat := make([]*errNode, 0, len(n.children))
	var flatten func(children []*errNode)
	flatten = func(children []*errNode) {
		for _, child := range children {
			if child.isJoinNode() {
				flatten(child.children)
			} else {
				flat = append(flat, child)
			}
		}
	}
	flatten(n.children)

	for i, child := range flat {
		isLast := i == len(flat)-1
		connector := "├─"
		childRail := rail + "│ "
		if isLast {
			connector = "└─"
			childRail = rail + "  "
		}

		if len(flat) > 1 {
			_, _ = fmt.Fprintf(w, "%s%s[%d] %s\n", rail, connector, i+1, child.ownMessage)
		} else {
			_, _ = fmt.Fprintf(w, "%s%s %scause:%s %s\n", rail, connector, ansiYellow, ansiReset, child.ownMessage)
		}

		if child.location != "" {
			_, _ = fmt.Fprintf(w, "%s  %sat %s%s (%s)\n", childRail, ansiDim, ansiReset, child.function, child.location)
		}
		if child.data != "" {
			_, _ = fmt.Fprintf(w, "%s  %sdata:%s %s\n", childRail, ansiCyan, ansiReset, child.data)
		}

		if len(child.children) > 0 {
			formatTreeChildren(w, child, childRail)
		}
	}
}

// printMergedStack prints a single merged stack trace, annotating frames where
// errors in the chain were created.
func printMergedStack(w io.Writer, trace StackTrace, chain []*errNode) {
	locationMsgs := make(map[string][]string)
	for _, node := range chain {
		if node.location != "" {
			locationMsgs[node.location] = append(locationMsgs[node.location], node.ownMessage)
		}
	}

	_, _ = fmt.Fprintf(w, "%sStack trace (most recent call last):%s\n", ansiDim, ansiReset)

	for i := len(trace) - 1; i >= 0; i-- {
		frame := trace[i]
		loc := shortenPath(frame.File) + ":" + strconv.Itoa(frame.Line)
		fn := frame.ShortFunction()

		if isRuntimeFrame(frame.Function) && len(locationMsgs[loc]) == 0 {
			continue
		}

		msgs := locationMsgs[loc]
		if len(msgs) > 0 {
			_, _ = fmt.Fprintf(w, "  %s%-30s%s %s %s◄ %s%s\n",
				ansiBold, fn, ansiReset, loc,
				ansiYellow, strings.Join(msgs, "; "), ansiReset)
		} else {
			_, _ = fmt.Fprintf(w, "  %s%-30s%s %s\n", ansiDim, fn, ansiReset, loc)
		}
	}
}

func isRuntimeFrame(fullFn string) bool {
	if fullFn == "" {
		return true
	}
	if strings.HasPrefix(fullFn, "runtime.") || fullFn == "testing.tRunner" || fullFn == "testing.(*T).Run" {
		return true
	}
	short := Frame{Function: fullFn}.ShortFunction()
	return short == "goexit" || short == "goexit1" || short == "tRunner" || short == "(*T).Run"
}

// FormatErrorWithStack renders err as a human-readable causal chain or tree
// followed by merged stack trace(s). If w is nil, os.Stderr is used.
func FormatErrorWithStack(w io.Writer, err error) {
	if w == nil {
		w = os.Stderr
	}
	if err == nil {
		_, _ = fmt.Fprintln(w, "<nil error>")
		return
	}

	tree := buildErrorTree(err)
	tree.deduplicateMessages()

	switch {
	case tree.isSimple():
		formatSimple(w, tree)
		if len(tree.trace) > 0 {
			_, _ = fmt.Fprintln(w)
			printMergedStack(w, tree.trace, []*errNode{tree})
		}
	case tree.isLinearChain():
		formatLinearChain(w, tree)
	default:
		formatTree(w, tree)
		printAllStacks(w, tree)
	}
}

// FormatErrorWithStackS is a convenience wrapper returning a string.
func FormatErrorWithStackS(err error) string {
	var b strings.Builder
	FormatErrorWithStack(&b, err)
	return b.String()
}

// printAllStacks prints one merged stack per distinct call-chain stack in tree.
func printAllStacks(w io.Writer, tree *errNode) {
	var allNodes []*errNode
	var collect func(n *errNode)
	collect = func(n *errNode) {
		allNodes = append(allNodes, n)
		for _, c := range n.children {
			collect(c)
		}
	}
	collect(tree)

	var stacks []StackTrace
	var reps [][]byte
	for _, node := range allNodes {
		if len(node.trace) == 0 {
			continue
		}
		rep := toBinaryRepresentation(node.trace)
		merged := false
		for i := range stacks {
			if isChainSubStack(node.trace, rep, stacks[i], reps[i]) {
				merged = true
				break
			}
			if isChainSubStack(stacks[i], reps[i], node.trace, rep) {
				stacks[i] = node.trace
				reps[i] = rep
				merged = true
				break
			}
		}
		if !merged {
			stacks = append(stacks, node.trace)
			reps = append(reps, rep)
		}
	}
	for _, st := range stacks {
		_, _ = fmt.Fprintln(w)
		printMergedStack(w, st, allNodes)
	}
}

// ---------------------------------------------------------------------------
// Plain text variant (no ANSI codes)
// ---------------------------------------------------------------------------

// FormatErrorPlain produces the same output as FormatErrorWithStack without
// ANSI color codes, suitable for log files or piping. If w is nil, os.Stderr is used.
func FormatErrorPlain(w io.Writer, err error) {
	if w == nil {
		w = os.Stderr
	}
	var b strings.Builder
	FormatErrorWithStack(&b, err)
	_, _ = fmt.Fprint(w, stripAnsi(b.String()))
}

func FormatErrorPlainS(err error) string {
	var b strings.Builder
	FormatErrorPlain(&b, err)
	return b.String()
}

func stripAnsi(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		if s[i] == '\033' && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && s[j] != 'm' {
				j++
			}
			if j < len(s) {
				i = j + 1
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}
