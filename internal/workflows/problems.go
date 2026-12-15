// What is wrong with a workflow file, and the line each problem is on.

package workflows

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

// Problem is one thing wrong with a workflow file.
type Problem struct {
	// Path is where it is, such as "steps[1].click" or "inputs[0].name";
	// "" for the file as a whole.
	Path string
	// ID is the id of the step it is in; "" outside a step.
	ID string
	// Line is the line it is on, from 1; 0 when the file has nothing to
	// point at, as when a top-level field is missing.
	Line    int
	Message string
}

// Error writes the problem on one line, such as
// "line 6: steps[1].click (save): name the window (part of its title) or its app".
func (p Problem) Error() string {
	var b strings.Builder
	if p.Line > 0 {
		fmt.Fprintf(&b, "line %d: ", p.Line)
	}
	if p.Path != "" {
		b.WriteString(p.Path)
		if p.ID != "" {
			fmt.Fprintf(&b, " (%s)", p.ID)
		}
		b.WriteString(": ")
	}
	b.WriteString(p.Message)
	return b.String()
}

// problems is the error Parse returns: every problem it found, in the
// order of the file.
type problems []Problem

// Error writes each problem on a line of its own.
func (ps problems) Error() string {
	lines := make([]string, len(ps))
	for i, p := range ps {
		lines[i] = p.Error()
	}
	return strings.Join(lines, "\n")
}

// Problems lists the problems in an error Parse returned, also when another
// error wraps it; nil for any other error.
func Problems(err error) []Problem {
	var ps problems
	if errors.As(err, &ps) {
		return slices.Clone(ps)
	}
	return nil
}

// decodeProblem turns an error of the YAML reader into a problem of the
// file, on the line where the reader stopped.
func decodeProblem(err error) Problem {
	var ye yaml.Error
	if !errors.As(err, &ye) {
		return Problem{Message: err.Error()}
	}
	p := Problem{Message: ye.GetMessage()}
	if tk := ye.GetToken(); tk != nil && tk.Position != nil {
		p.Line = tk.Position.Line
	}
	return p
}

// placed puts on each problem the line of its path, and sorts the problems
// by line. A path the file does not have, such as that of a missing field,
// takes the line of the nearest part of it the file has: "steps[0].id" in
// a step with no id takes the step's line.
func placed(found problems, text []byte) problems {
	lines := map[string]int{}
	if f, err := parser.ParseBytes(text, 0); err == nil && len(f.Docs) > 0 {
		lineEach(lines, "", f.Docs[0].Body)
	}
	for i := range found {
		for path := found[i].Path; path != ""; path = parent(path) {
			if line, ok := lines[path]; ok {
				found[i].Line = line
				break
			}
		}
	}
	slices.SortStableFunc(found, func(a, b Problem) int { return cmp.Compare(a.Line, b.Line) })
	return found
}

// lineEach records the line of every key and list item under node, by its
// path: the line of a key is where the key is written, not where its value
// starts, so a block's problem points at its name.
func lineEach(lines map[string]int, path string, node ast.Node) {
	switch n := node.(type) {
	case *ast.AnchorNode:
		lineEach(lines, path, n.Value)
	case *ast.TagNode:
		lineEach(lines, path, n.Value)
	case *ast.MappingNode:
		for _, pair := range n.Values {
			lineEach(lines, path, pair)
		}
	case *ast.MappingValueNode:
		key := n.Key.GetToken().Value
		if path != "" {
			key = path + "." + key
		}
		lines[key] = lineOf(n.Key)
		lineEach(lines, key, n.Value)
	case *ast.SequenceNode:
		for i, item := range n.Values {
			at := fmt.Sprintf("%s[%d]", path, i)
			lines[at] = lineOf(item)
			lineEach(lines, at, item)
		}
	}
}

// lineOf returns the line a node starts on, or 0 when it has no token.
func lineOf(n ast.Node) int {
	if tk := n.GetToken(); tk != nil && tk.Position != nil {
		return tk.Position.Line
	}
	return 0
}

// parent returns the path that holds path: "steps[1]" for
// "steps[1].click", "steps" for "steps[1]", and "" for "steps".
func parent(path string) string {
	i := strings.LastIndexAny(path, ".[")
	if i < 0 {
		return ""
	}
	return path[:i]
}

// unplain is the problem of what a workflow file never needs and a reader
// pays for dearly, nil when there is none: a second document, which
// decoding would leave unread, or an anchor or alias (& and *), whose
// copies multiply, so a file of a few hundred bytes can take hours to read.
// It reads the file's outline, which copies nothing; a file that does not
// parse is left to decoding, which says where.
func unplain(text []byte) *Problem {
	f, err := parser.ParseBytes(text, 0)
	switch {
	case err != nil:
		return nil
	case len(f.Docs) > 1:
		return &Problem{Line: f.Docs[1].Start.Position.Line, Message: "the file holds more than one document"}
	}
	var a aliases
	for _, doc := range f.Docs {
		ast.Walk(&a, doc)
	}
	if a.at != nil {
		return &Problem{Line: a.at.GetToken().Position.Line, Message: "anchors and aliases (& and *) are not taken: write each target out"}
	}
	return nil
}

// aliases walks a YAML outline for its first anchor or alias.
type aliases struct{ at ast.Node }

// Visit keeps the first anchor or alias, and walks on until it finds one.
func (a *aliases) Visit(n ast.Node) ast.Visitor {
	switch n.(type) {
	case *ast.AnchorNode, *ast.AliasNode:
		a.at = n
	}
	if a.at != nil {
		return nil
	}
	return a
}

// notText are the keys whose values are numbers, or true and false, rather
// than texts.
var notText = map[string]bool{"max_steps": true, "max_minutes": true, "count": true, "nth": true, "times": true,
	"gone": true, "checked": true}

// blockKeys are the keys whose values are blocks or lists, which may be
// left empty, as null: an if's else, a step's expect.
var blockKeys = map[string]bool{"steps": true, "inputs": true, "then": true, "else": true, "expect": true, "after": true,
	"in": true, "row": true, "near": true, "urls": true, "columns": true, "sealed_columns": true, "open": true, "find": true, "set": true,
	"click": true, "press": true, "wait_for": true, "for_each": true, "if": true, "shows": true, "retry": true,
	"limits": true, "error_handling": true}

// nulls are how a text out of quotes is written that YAML reads as
// nothing.
var nulls = []string{"null", "Null", "NULL", "~"}

// oddText is a text out of quotes that YAML reads as another value than
// written: where it is, the step it is in, its node, and how it is read.
type oddText struct {
	path, id string
	node     ast.Node
	read     string
}

// oddTexts finds each text out of quotes in the outline f that YAML reads
// as another value than written, such as 012345, an octal number, read as
// 5349, 1.50 read as 1.5, null or ~ read as nothing, and !!str 012, whose
// tag the reader does not keep, read as 10. A text YAML reads as written,
// such as 100 or true, and an empty block are left alone.
func oddTexts(f *ast.File) []oddText {
	var found []oddText
	var visit func(path, id, key string, node ast.Node)
	visit = func(path, id, key string, node ast.Node) {
		switch n := node.(type) {
		case *ast.MappingNode:
			if p := parent(path); strings.HasSuffix(path, "]") && (strings.HasSuffix(p, "steps") || strings.HasSuffix(p, ".then") || strings.HasSuffix(p, ".else")) {
				id = stepID(n)
			}
			for _, pair := range n.Values {
				visit(path, id, key, pair)
			}
		case *ast.MappingValueNode:
			k := n.Key.GetToken().Value
			if notText[k] {
				return
			}
			at := k
			if path != "" {
				at = path + "." + k
			}
			visit(at, id, k, n.Value)
		case *ast.SequenceNode:
			for i, item := range n.Values {
				visit(fmt.Sprintf("%s[%d]", path, i), id, "", item)
			}
		case *ast.TagNode:
			visit(path, id, key, n.Value)
		case *ast.NullNode:
			if written := n.GetToken().Value; !blockKeys[key] && slices.Contains(nulls, written) {
				found = append(found, oddText{path, id, n, "nothing"})
			}
		case *ast.IntegerNode, *ast.FloatNode, *ast.BoolNode, *ast.InfinityNode, *ast.NanNode:
			var read string
			if yaml.NodeToValue(n, &read) == nil && read != n.GetToken().Value {
				found = append(found, oddText{path, id, n, read})
			}
		}
	}
	if len(f.Docs) > 0 {
		visit("", "", "", f.Docs[0].Body)
	}
	return found
}

// retyped is the problem of each text out of quotes in a workflow file
// that YAML reads as another value than written (oddTexts): put in a text
// field, it would be typed as YAML reads it, so a sort code or an amount
// would go into a form changed. A file that does not parse is left to
// decoding, which says where.
func retyped(text []byte) problems {
	f, err := parser.ParseBytes(text, 0)
	if err != nil {
		return nil
	}
	var found problems
	for _, o := range oddTexts(f) {
		written := o.node.GetToken().Value
		found = append(found, Problem{Path: o.path, ID: o.id,
			Message: fmt.Sprintf("%s is read as %s, not as written: put it in quotes, %q", written, o.read, written)})
	}
	return found
}

// Marshal writes a workflow as its file's text, each text as Parse reads
// it back: one the YAML writer leaves out of quotes that YAML reads as
// another value (.inf, .NaN, null) is put in quotes.
func Marshal(w *Workflow) ([]byte, error) {
	b, err := yaml.Marshal(w)
	if err != nil {
		return nil, err
	}
	f, err := parser.ParseBytes(b, 0)
	if err != nil {
		return nil, fmt.Errorf("read the workflow written: %w", err)
	}
	starts := []int{0}
	for i, c := range b {
		if c == '\n' {
			starts = append(starts, i+1)
		}
	}
	odd := oddTexts(f)
	for _, o := range slices.Backward(odd) {
		tk := o.node.GetToken()
		at := starts[tk.Position.Line-1] + tk.Position.Column - 1
		if !bytes.HasPrefix(b[at:], []byte(tk.Value)) {
			return nil, fmt.Errorf("quote %s at line %d: the text is not where its token says", tk.Value, tk.Position.Line)
		}
		b = slices.Concat(b[:at], []byte(strconv.Quote(tk.Value)), b[at+len(tk.Value):])
	}
	return b, nil
}

// stepID is the id a step's mapping gives, or "".
func stepID(m *ast.MappingNode) string {
	for _, pair := range m.Values {
		if pair.Key.GetToken().Value == "id" {
			return pair.Value.GetToken().Value
		}
	}
	return ""
}
