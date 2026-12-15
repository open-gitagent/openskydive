// Expressions in a step's values and an if's condition: ${{ inputs.x }},
// ${{ row.column }}, ${{ captured.x }}, literals, and comparisons.

package workflows

import (
	"fmt"
	"strconv"
	"strings"
)

// Values are what a step's expressions read while a session plays. Every
// value is text; a sealed one is its reference, as the runner holds it.
type Values struct {
	// Inputs are the bound inputs, by name.
	Inputs map[string]string
	// Row is the row being played, by column; nil outside a for_each.
	Row map[string]string
	// Captured are the values steps have captured so far, by name.
	Captured map[string]string
}

// Fill returns text with each ${{ }} replaced by its value: what a path
// names, a literal's text, or "true" or "false" for a comparison. Its error
// names a path it has no value for, such as a value a skipped step would
// have captured: filled as blank, a window or a name would match more than
// the step meant.
func (v Values) Fill(text string) (string, error) {
	var b strings.Builder
	rest := text
	for {
		before, inner, after, ok := cutExpression(rest)
		if !ok {
			break
		}
		value, err := v.resolve(inner)
		if err != nil {
			return "", err
		}
		b.WriteString(before)
		b.WriteString(textOf(value))
		rest = after
	}
	b.WriteString(rest)
	return b.String(), nil
}

// Holds judges a condition, such as an if's when, written with or without
// ${{ }}. A comparison holds when it is true; a value alone when it is not
// blank, not 0 and not false, whether a literal or a text: a row's cell
// "0" or "False" does not hold.
func (v Values) Holds(condition string) (bool, error) {
	value, err := v.resolve(bare(condition))
	if err != nil {
		return false, err
	}
	return truthy(value), nil
}

// resolve returns an expression's value: a comparison's result, a
// literal's value, or the text a path names.
func (v Values) resolve(expr string) (any, error) {
	expr = strings.TrimSpace(expr)
	if lhs, op, rhs, ok := splitComparison(expr); ok {
		a, err := v.resolve(lhs)
		if err != nil {
			return nil, err
		}
		b, err := v.resolve(rhs)
		if err != nil {
			return nil, err
		}
		return compare(a, op, b), nil
	}
	if value, ok := literal(expr); ok {
		return value, nil
	}
	root, name, _ := strings.Cut(expr, ".")
	var from map[string]string
	switch root {
	case "inputs":
		from = v.Inputs
	case "row":
		from = v.Row
	case "captured":
		from = v.Captured
	}
	value, ok := from[name]
	if !ok {
		return nil, fmt.Errorf("%s has no value", expr)
	}
	return value, nil
}

// cutExpression cuts text around its first ${{ }}: the text before it, what
// is inside, and the text after. ok is false when text has no ${{, or none
// closed by }}.
func cutExpression(text string) (before, inner, after string, ok bool) {
	before, rest, found := strings.Cut(text, "${{")
	if !found {
		return text, "", "", false
	}
	inner, after, found = strings.Cut(rest, "}}")
	if !found {
		return text, "", "", false
	}
	return before, inner, after, true
}

// expressionsIn returns what is inside each ${{ }} of text. closed is false
// when a ${{ has no }} after it.
func expressionsIn(text string) (inners []string, closed bool) {
	rest := text
	for {
		_, inner, after, ok := cutExpression(rest)
		if !ok {
			return inners, !strings.Contains(rest, "${{")
		}
		inners = append(inners, inner)
		rest = after
	}
}

// bare returns a condition without the ${{ }} around it, if it has them.
func bare(condition string) string {
	t := strings.TrimSpace(condition)
	if inner, ok := strings.CutPrefix(t, "${{"); ok {
		if inner, ok := strings.CutSuffix(inner, "}}"); ok && !strings.Contains(inner, "${{") {
			return strings.TrimSpace(inner)
		}
	}
	return t
}

// splitComparison splits expr at its first operator outside quotes:
// "row.note == 'a == b'" at the first ==.
func splitComparison(expr string) (lhs, op, rhs string, ok bool) {
	var quote byte
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		default:
			for _, o := range []string{"==", "!=", ">=", "<=", ">", "<"} {
				if strings.HasPrefix(expr[i:], o) {
					return expr[:i], o, expr[i+len(o):], true
				}
			}
		}
	}
	return "", "", "", false
}

// literal returns what a literal stands for: a quoted text, a number,
// true, false, or null as nil. ok is false for anything else, such as a
// path.
func literal(s string) (value any, ok bool) {
	if len(s) >= 2 && (s[0] == '\'' || s[0] == '"') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1], true
	}
	switch s {
	case "true":
		return true, true
	case "false":
		return false, true
	case "null":
		return nil, true
	}
	if n, ok := number(s); ok {
		return n, true
	}
	return nil, false
}

// number reads s as a number. s must start as a number does, since
// strconv also reads words such as "inf" and "nan", which are paths here.
func number(s string) (float64, bool) {
	if s == "" || !strings.ContainsAny(s[:1], "0123456789+-.") {
		return 0, false
	}
	n, err := strconv.ParseFloat(s, 64)
	return n, err == nil
}

// asNumber returns a value as a number: a number literal, or text that
// reads as one ("25000", not "1,250.00").
func asNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case string:
		return number(strings.TrimSpace(x))
	}
	return 0, false
}

// compare judges a op b. Equality is of text, or of numbers when a side
// is a number literal, so "25000" == 25000.0 holds but "25000" == '25000.0'
// does not; a text equals true or false when it says that word, in any
// case and spaces aside, as a row's cell " FALSE " == false. An order
// holds only between two numbers.
func compare(a any, op string, b any) bool {
	x, xNumber := asNumber(a)
	y, yNumber := asNumber(b)
	_, aLiteral := a.(float64)
	_, bLiteral := b.(float64)
	same := a == b || (aLiteral || bLiteral) && xNumber && yNumber && x == y || saysBool(a, b) || saysBool(b, a)
	switch op {
	case "==":
		return same
	case "!=":
		return !same
	}
	if !xNumber || !yNumber {
		return false
	}
	switch op {
	case ">":
		return x > y
	case ">=":
		return x >= y
	case "<":
		return x < y
	}
	return x <= y
}

// saysBool reports whether a is a text that says the word of b, a true or
// false: "True" says true.
func saysBool(a, b any) bool {
	text, isText := a.(string)
	word, isBool := b.(bool)
	return isText && isBool && strings.EqualFold(strings.TrimSpace(text), strconv.FormatBool(word))
}

// textOf writes a value as the text a step's value holds.
func textOf(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

// truthy reports whether a value holds as a condition alone. A row's cells
// and captured values are always text, so the text "0" or "false", in any
// case, does not hold, just as the number 0 and the literal false do not.
func truthy(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case float64:
		return x != 0
	case string:
		t := strings.TrimSpace(x)
		return t != "" && t != "0" && !strings.EqualFold(t, "false")
	}
	return false
}
