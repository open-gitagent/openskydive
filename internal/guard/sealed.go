// Sealed values on their way out and back: each reference in a call's
// arguments swapped for its value, and every value scrubbed out of what
// comes back.

package guard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A reference names a sealed value as ⟪name⟫. A name is lower-case letters,
// digits, _ and -, starting with a letter, at most 40: a workflow's sealed
// cells use _ (⟪account_number_2⟫), and the vault's secrets use -, as the
// vault allows no _ in a secret's name (⟪ebs-password⟫). The mark of a part,
// ⟪part of name⟫, says a text showed part of a value, and stands for none.
var (
	refRe  = regexp.MustCompile(`⟪([a-z][a-z0-9_-]{0,39})⟫`)
	partRe = regexp.MustCompile(`⟪part of ([a-z][a-z0-9_-]{0,39})⟫`)
	nameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)
)

// minLen is the fewest characters a value is found by. A shorter one would
// match ordinary text in every result.
const minLen = 4

// ref returns the reference to name.
func ref(name string) string { return "⟪" + name + "⟫" }

// partMark returns the mark of part of name's value.
func partMark(name string) string { return "⟪part of " + name + "⟫" }

// checkSealed says why a sealed value cannot be kept under name, or nil. Its
// length is counted as it is found on screen: "1-2-3" is found by "123",
// too short.
func checkSealed(name, value string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("sealed value name %q: lower-case letters, digits, _ and -, starting with a letter, at most 40", name)
	}
	if k, _ := key(value); utf8.RuneCountInString(k) < minLen {
		return fmt.Errorf("sealed value %q is shorter than %d characters, too short to tell from ordinary text", name, minLen)
	}
	return nil
}

// swap returns a copy of the arguments of a call of tool with each
// reference swapped for the value it names, where the call types into an
// element (typedInto) or expects a field to hold it, which the driver only
// compares. A reference anywhere else, as in a page to open, a program to
// start, keys, a window's title or a search, is an error: a value goes
// only into a field, never to a place the caller chose. So is a reference
// to no value the guard holds, and the mark of a part. Keys and numbers
// are left as they are, as a reference is only ever a string's text.
//
// The agent types a value only into the element of the step it was handed
// (Rules.Handed), and only a value that step's own value names: a page it
// reads may ask it to type a password into a field the page reads back,
// or another row's account number into the step's own Reply box. A chat,
// with no step, types none.
func (g *Guard) swap(tool string, args map[string]any) (map[string]any, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var unknown, misplaced, elsewhere []string
	part := ""
	notePart := func(s string) {
		if m := partRe.FindStringSubmatch(s); m != nil && part == "" {
			part = m[1]
		}
	}
	put := func(s string) string {
		notePart(s)
		return refRe.ReplaceAllStringFunc(s, func(r string) string {
			name := refRe.FindStringSubmatch(r)[1]
			val, ok := g.values[name]
			if !ok || g.hidden[name] {
				unknown = append(unknown, r)
				return r
			}
			return val
		})
	}
	keep := func(s string) string {
		notePart(s)
		misplaced = append(misplaced, refRe.FindAllString(s, -1)...)
		return s
	}
	away := func(s string) string {
		notePart(s)
		elsewhere = append(elsewhere, refRe.FindAllString(s, -1)...)
		return s
	}
	here := func(args map[string]any) bool { return !g.agent || g.onHanded(args) }
	typed := put
	if g.agent {
		// Only the step's own values: a page the agent reads may name
		// another row's cell or a secret the workflow types elsewhere.
		var own []string
		if g.handed != nil {
			_, value, _ := g.handed()
			for _, m := range refRe.FindAllStringSubmatch(value, -1) {
				own = append(own, m[1])
			}
		}
		typed = func(s string) string {
			for _, m := range refRe.FindAllStringSubmatch(s, -1) {
				if !slices.Contains(own, m[1]) {
					elsewhere = append(elsewhere, m[0])
				}
			}
			return put(s)
		}
	}
	out := swapCall(tool, args, swapping{typed: typed, put: put, keep: keep, away: away, here: here})
	switch {
	case part != "":
		return nil, fmt.Errorf("%s marks where part of a sealed value showed and stands for no value: use %s for the whole value", partMark(part), ref(part))
	case len(misplaced) > 0:
		return nil, fmt.Errorf("%s is a sealed value, which goes only into a field: as fill_field's value, or the text type_keys or paste_into sends to an element_token",
			strings.Join(slices.Compact(misplaced), ", "))
	case len(elsewhere) > 0:
		return nil, fmt.Errorf("%s is a sealed value, which the agent types only into the element of the step it was handed, and only one that step's own value names",
			strings.Join(slices.Compact(elsewhere), ", "))
	case len(unknown) > 0 && len(g.values) == len(g.hidden):
		return nil, fmt.Errorf("no sealed value %s: this session holds none", strings.Join(unknown, ", "))
	case len(unknown) > 0:
		return nil, fmt.Errorf("no sealed value %s in this session", strings.Join(unknown, ", "))
	}
	return out, nil
}

// swapping is how swap treats each string of a call's arguments: typed
// swaps a value in where it is typed into an element here takes, put where
// it is only expected, keep refuses a reference where no value goes, and
// away one typed into an element here says no value may go to.
type swapping struct {
	typed, put, keep, away func(string) string
	here                   func(args map[string]any) bool
}

// swapCall returns a copy of the arguments of a call of tool with sw.typed
// applied to each string a value may be typed from, when sw.here takes the
// element it goes to (else sw.away), sw.put to each value expected, and
// sw.keep to every other: a run_batch's steps each as a call of its own
// tool.
func swapCall(tool string, args map[string]any, sw swapping) map[string]any {
	out := make(map[string]any, len(args))
	for k, v := range args {
		switch {
		case typedInto(tool, k, args) && sw.here(args):
			out[k] = walk(v, false, sw.typed)
		case typedInto(tool, k, args):
			out[k] = walk(v, false, sw.away)
		case k == "expect" && groupOf(tool) == permAct:
			out[k] = swapExpect(v, sw.put, sw.keep)
		case k == "steps" && tool == "run_batch":
			out[k] = swapSteps(v, sw)
		default:
			out[k] = walk(v, false, sw.keep)
		}
	}
	return out
}

// swapExpect returns a copy of an action's expect with put applied to each
// field's value and keep to the rest: a value expected is compared by the
// driver, never typed.
func swapExpect(v any, put, keep func(string) string) any {
	list, ok := v.([]any)
	if !ok {
		return walk(v, false, keep)
	}
	out := make([]any, len(list))
	for i, e := range list {
		field, ok := e.(map[string]any)
		if !ok {
			out[i] = walk(e, false, keep)
			continue
		}
		f := make(map[string]any, len(field))
		for k, x := range field {
			if k == "value" {
				f[k] = walk(x, false, put)
			} else {
				f[k] = walk(x, false, keep)
			}
		}
		out[i] = f
	}
	return out
}

// swapSteps returns a copy of a run_batch's steps, each step's arguments
// swapped as a call of its own tool.
func swapSteps(v any, sw swapping) any {
	list, ok := v.([]any)
	if !ok {
		return walk(v, false, sw.keep)
	}
	out := make([]any, len(list))
	for i, e := range list {
		step, ok := e.(map[string]any)
		if !ok {
			out[i] = walk(e, false, sw.keep)
			continue
		}
		name, _ := step["tool"].(string)
		s := make(map[string]any, len(step))
		for k, x := range step {
			if args, ok := x.(map[string]any); ok && k == "args" {
				s[k] = swapCall(StepTool(name), args, sw)
			} else {
				s[k] = walk(x, false, sw.keep)
			}
		}
		out[i] = s
	}
	return out
}

// typedInto reports whether key, in the arguments args of a call of tool,
// holds what the call types into an element: fill_field's value, and the
// text type_keys or paste_into sends to an element_token. Text type_keys
// sends to a window goes wherever its focus is, so it takes no value.
func typedInto(tool, key string, args map[string]any) bool {
	switch tool {
	case "fill_field":
		return key == "value"
	case "type_keys", "paste_into":
		token, _ := args["element_token"].(string)
		return key == "text" && strings.TrimSpace(token) != ""
	}
	return false
}

// Scrub returns text with every value the guard holds as its reference, for
// any text bound for an event or a log, or compared with a result. A value
// in it that looks sensitive (an IBAN, a card number, an account field's
// value) is sealed first, as a found value, so it comes out as a reference
// too.
//
// Each reference in text to a value the guard holds is first read as that
// value, in memory only, so a text that shows one value, by the value or by
// any reference to it, always comes out as the same reference. Two rows
// that seal one account number hold ⟪account_number_1⟫ and
// ⟪account_number_2⟫, and a result shows the value as the first: both
// references come out as ⟪account_number_1⟫ too, and so does "1234 5678"
// where the value is "12345678". A reference to no value the guard holds,
// and the mark of a part, stay as they are.
func (g *Guard) Scrub(text string) string {
	return g.scrub(g.expand(text))
}

// expand returns text with each reference in it to a value the guard holds
// read as that value. The text it returns holds values, so it must never
// leave the guard unscrubbed.
func (g *Guard) expand(text string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return refRe.ReplaceAllStringFunc(text, func(r string) string {
		if val, ok := g.values[refRe.FindStringSubmatch(r)[1]]; ok {
			return val
		}
		return r
	})
}

// scrub returns text with every value the guard holds as its reference,
// finding first any value in it that looks sensitive. A reference in it
// stays as it is written, so a refusal names the reference the call gave,
// though another stands for the same value.
func (g *Guard) scrub(text string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.keepFound([]string{text})
	return g.replaceIn(text)
}

// scrubJSON returns doc, decoded from b, as JSON with every value scrubbed
// out, or b itself when there was none.
func (g *Guard) scrubJSON(doc any, b []byte) (json.RawMessage, error) {
	out, changed := g.scrubDoc(doc)
	if !changed {
		return b, nil
	}
	return json.Marshal(out)
}

// scrubDoc returns a copy of a decoded JSON document with every value it
// shows as its reference, and whether that changed anything. Every string
// is scrubbed, its objects' keys among them, as a key may show a value too.
// Values that look sensitive are found first, so they are scrubbed too.
//
// A number is never scrubbed: the driver gives the screen's texts as
// strings, and its numbers are ids, places and counts. Scrubbed, a window
// 264412, with a sealed PIN 4412, would come back as the text
// "26⟪approver_pin⟫" where its caller reads a number.
func (g *Guard) scrubDoc(doc any) (any, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	var texts []string
	walk(doc, true, func(s string) string {
		texts = append(texts, s)
		return s
	})
	g.keepFound(texts)
	changed := false
	out := walk(doc, true, func(s string) string {
		scrubbed := g.replaceIn(s)
		changed = changed || scrubbed != s
		return scrubbed
	})
	return out, changed
}

// screenBrackets writes a reference's brackets as others that look alike
// and stand for nothing.
var screenBrackets = strings.NewReplacer("⟪", "⟨", "⟫", "⟩")

// unbracket returns a copy of a decoded JSON document with each ⟪ and ⟫ in
// its strings and keys written as ⟨ and ⟩, and whether there was one. Text
// on screen is the page's or the app's, and a reference in it would be
// typed as the value it names.
func unbracket(doc any) (any, bool) {
	changed := false
	out := walk(doc, true, func(s string) string {
		t := screenBrackets.Replace(s)
		changed = changed || t != s
		return t
	})
	return out, changed
}

// keepFound seals each value texts show that looks sensitive and the guard
// does not hold yet, named found_1, found_2 and on, skipping a name a
// sealed value has. From then on it is scrubbed wherever it shows, and a
// call may type it by its reference. Callers hold g.mu.
func (g *Guard) keepFound(texts []string) {
	vals := sensitive(texts, g.finder.keys)
	if len(vals) == 0 {
		return
	}
	for _, val := range vals {
		name := ""
		for name == "" || g.values[name] != "" {
			g.found++
			name = "found_" + strconv.Itoa(g.found)
		}
		g.values[name] = val
	}
	g.finder = newFinder(g.values)
}

// replaceIn returns text with each value the guard holds as its reference,
// and each part of one as its mark. Callers hold g.mu.
func (g *Guard) replaceIn(text string) string {
	ms := g.finder.matches([]byte(text))
	if len(ms) == 0 {
		return text
	}
	return string(replace([]byte(text), ms))
}

// decode reads a JSON document, keeping its numbers as they are written:
// the guard never scrubs a number, and passes it on exactly, never rounded
// as a float would be.
func decode(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var doc any
	err := d.Decode(&doc)
	return doc, err
}

// walk returns a copy of a decoded JSON document with f applied to each of
// its strings and, with keys, to its objects' keys too. Numbers, true, false
// and null are left as they are, and so is the document itself.
func walk(v any, keys bool, f func(string) string) any {
	switch x := v.(type) {
	case string:
		return f(x)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = walk(e, keys, f)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			if keys {
				k = f(k)
			}
			out[k] = walk(e, keys, f)
		}
		return out
	}
	return v
}
