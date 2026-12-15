// How the guard finds the values it holds in a text, in one pass however
// many it holds, and puts each one's reference in its place.

package guard

import (
	"bytes"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// A value of letters and digits, with or without gaps between them, is
// found by its letters and digits alone, whatever gaps a text puts between
// them, as an app groups an account or a card number ("GB29 NWBK 6016 …",
// "1234-5678"). Any other value is found as it is, each run of spaces as
// one space, as a read of a window runs them together.
//
// A text that holds escapes is read twice, as it is and as a quoted string
// reads, since an encoder may write a value's characters escaped: Go's JSON
// writes & < > as & < >, and Go and Python write a no-break
// space as   and \xa0.
//
// Part of a value is found too: partLen of its letters and digits in a
// row, one of them a digit. Where values overlap, each character goes to
// the longest whole value, and what no whole value covers to the longest
// run of parts, so nothing of any of them shows.

// gap reports whether an app may put r between a value's groups: any space
// (a no-break space, a tab and a new line among them) or any dash (the
// hyphen-minus, the dashes U+2010 to U+2015, the minus sign).
func gap(r rune) bool {
	return unicode.IsSpace(r) || r == '-' || (r >= '‐' && r <= '―') || r == '−'
}

// key returns the form a value is found by, and whether the value is
// grouped: letters and digits, with gaps anywhere between them. A grouped
// value's key is its letters and digits alone; any other's is itself,
// trimmed, each run of spaces as one space. Two values with one key are one
// value to the guard.
func key(s string) (string, bool) {
	var b strings.Builder
	for _, r := range s {
		switch {
		case gap(r):
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			return strings.Join(strings.Fields(s), " "), false
		}
	}
	if b.Len() == 0 {
		return strings.Join(strings.Fields(s), " "), false
	}
	return b.String(), true
}

// canon returns a value without its gaps.
func canon(s string) string {
	return strings.Map(func(r rune) rune {
		if gap(r) {
			return -1
		}
		return r
	}, s)
}

// partLen is how many letters and digits in a row of a value count as part
// of it. A part copied out of a field, or a field cut short, never shows
// six. Fewer are ordinary text as often as a value's (a year, a postcode,
// the last four digits of a card), and a run of letters alone is a word, so
// a part holds a digit.
const partLen = 6

// parts returns a value's runs of partLen letters and digits that hold a
// digit, each once, its gaps left out as key leaves them; any other
// character ends a run. A value whose runs are all shorter has no parts,
// and is found whole only.
func parts(val string) map[string]bool {
	out := map[string]bool{}
	for run := range bytes.SplitSeq(letters(reading{b: []byte(val)}).b, []byte{0}) {
		rs := []rune(string(run))
		for i := 0; i+partLen <= len(rs); i++ {
			if w := rs[i : i+partLen]; slices.ContainsFunc(w, unicode.IsDigit) {
				out[string(w)] = true
			}
		}
	}
	return out
}

// finder finds the values the guard holds in a text. It is never changed
// once made: the guard makes a new one when it finds a value.
type finder struct {
	keys    map[string]bool // each value's key, to tell a value held from a new one
	grouped table           // values found by their letters and digits
	exact   table           // values found as they are, spaces aside
	parts   table           // each value's parts, found as grouped values are
}

// newFinder returns a finder of values, by name.
func newFinder(values map[string]string) *finder {
	f := &finder{keys: map[string]bool{}}
	grouped, exact, part := map[string]entry{}, map[string]entry{}, map[string]entry{}
	for name, val := range values {
		val = strings.TrimSpace(val)
		k, isGrouped := key(val)
		f.keys[k] = true
		if isGrouped {
			file(grouped, k, name, len(canon(val)))
		} else {
			file(exact, k, name, len(canon(val)))
		}
		for p := range parts(val) {
			file(part, p, name, 0)
		}
	}
	f.grouped, f.exact, f.parts = makeTable(grouped), makeTable(exact), makeTable(part)
	return f
}

// file files name under k. Of two names for one value, the first by name
// is kept, so a text shows the same reference every time; a part counts
// how many other values hold it too.
func file(keys map[string]entry, k, name string, rank int) {
	e, ok := keys[k]
	if ok {
		e.shared++
	}
	if !ok || name < e.name {
		e.name, e.rank = name, rank
	}
	keys[k] = e
}

// entry is what a key stands for: a value's name, and how long the value
// is without its gaps, which decides between values that overlap; for a
// part, how many other values hold it too, which decides which value a run
// of parts is named by.
type entry struct {
	name   string
	rank   int
	shared int
}

// table finds keys in a search text. Every key starts with one of heads,
// the first head bytes of each, which a place in the search text must
// start with before it is looked up at each key length.
type table struct {
	keys  map[int]map[string]entry // by length
	lens  []int
	head  int
	heads map[string]bool
}

// makeTable returns a table of keys.
func makeTable(keys map[string]entry) table {
	t := table{keys: map[int]map[string]entry{}, heads: map[string]bool{}, head: 4}
	for k := range keys {
		t.head = min(t.head, len(k))
	}
	for k, e := range keys {
		if t.keys[len(k)] == nil {
			t.keys[len(k)] = map[string]entry{}
			t.lens = append(t.lens, len(k))
		}
		t.keys[len(k)][k] = e
		t.heads[k[:t.head]] = true
	}
	return t
}

// match is a value found in a text, at text[from:to]: the whole value, or a
// run of its parts.
type match struct {
	from, to int
	entry
	part bool
}

// each calls f at each place the search text holds one of the table's
// keys, in its order: where the key starts in it, its length, and its
// entry.
func (t *table) each(h searchText, f func(i, l int, e entry)) {
	for i := 0; i+t.head <= len(h.b); i++ {
		if !t.heads[string(h.b[i:i+t.head])] {
			continue
		}
		for _, l := range t.lens {
			if i+l > len(h.b) {
				continue
			}
			if e, ok := t.keys[l][string(h.b[i:i+l])]; ok {
				f(i, l, e)
			}
		}
	}
}

// find adds to ms each of the table's keys the search text holds, at the
// places in the text its bytes came from.
func (t *table) find(h searchText, ms []match) []match {
	t.each(h, func(i, l int, e entry) { ms = append(ms, match{from: h.from[i], to: h.to[i+l-1], entry: e}) })
	return ms
}

// runs adds to ms the runs of parts in hits, which are places in h:
// parts that overlap make one match, ranked by its letters and digits, so a
// part pasted whole reads as one mark. A run is named by the value of its
// part the fewest other values hold: of many account numbers that share a
// bank's digits, the one the text shows.
func runs(h searchText, hits []match, ms []match) []match {
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].from < hits[j].from })
	for i := 0; i < len(hits); {
		r := hits[i]
		for i++; i < len(hits) && hits[i].from < r.to; i++ {
			if r.to = max(r.to, hits[i].to); hits[i].shared < r.shared {
				r.name, r.shared = hits[i].name, hits[i].shared
			}
		}
		ms = append(ms, match{from: h.from[r.from], to: h.to[r.to-1], entry: entry{name: r.name, rank: r.to - r.from}, part: true})
	}
	return ms
}

// searchText is a text in the form a table searches: only the bytes a key
// is compared with (its letters and digits, or the text with each run of
// spaces as one), each with where it starts and ends in the text, so a key
// found in it maps back to the place the text shows it.
type searchText struct {
	b        []byte
	from, to []int
}

// add adds a byte to the search text, from text[from:to].
func (h *searchText) add(c byte, from, to int) {
	h.b, h.from, h.to = append(h.b, c), append(h.from, from), append(h.to, to)
}

// reading is a text as a search reads it: its bytes, and where each starts
// in the text, with the text's end last; with no places, the text itself.
type reading struct {
	b  []byte
	at []int
}

// pos returns where the reading's byte i starts in the text.
func (rd reading) pos(i int) int {
	if rd.at == nil {
		return i
	}
	return rd.at[i]
}

// readings returns the ways a text may show a value: as it is and, when it
// holds escapes, as a quoted string reads, since a result may repeat what
// a call was sent as its encoder wrote it.
func readings(text []byte) []reading {
	rs := []reading{{b: text}}
	if rd, ok := unescape(text); ok {
		rs = append(rs, rd)
	}
	return rs
}

// unescape returns text as a quoted string reads, each escape that JSON, Go
// or Python writes read as the character it stands for: \" \' \\ \/, \a \b
// \f \n \r \t \v, \xXX (as Python writes a no-break space), \uXXXX (two for
// a character past U+FFFF, as JSON writes it) and \UXXXXXXXX. Any other
// backslash is itself. ok reports whether text holds an escape.
func unescape(text []byte) (rd reading, ok bool) {
	if bytes.IndexByte(text, '\\') < 0 {
		return reading{}, false
	}
	for i := 0; i < len(text); {
		r, n := escape(text[i:])
		if n == 0 {
			rd.b, rd.at = append(rd.b, text[i]), append(rd.at, i)
			i++
			continue
		}
		ok = true
		for range utf8.RuneLen(r) {
			rd.at = append(rd.at, i)
		}
		rd.b = utf8.AppendRune(rd.b, r)
		i += n
	}
	rd.at = append(rd.at, len(text))
	return rd, ok
}

// escape returns the character an escape at the start of s stands for, and
// the escape's length, or 0 when s starts with none.
func escape(s []byte) (rune, int) {
	if len(s) < 2 || s[0] != '\\' {
		return 0, 0
	}
	switch c := s[1]; c {
	case '"', '\'', '\\', '/':
		return rune(c), 2
	case 'a', 'b', 'f', 'n', 'r', 't', 'v':
		return rune("\a\b\f\n\r\t\v"[strings.IndexByte("abfnrtv", c)]), 2
	case 'x':
		return hex(s, 2)
	case 'U':
		if r, n := hex(s, 8); utf8.ValidRune(r) {
			return r, n
		}
	case 'u':
		r, n := hex(s, 4)
		if !utf16.IsSurrogate(r) {
			return r, n
		}
		if lo, m := hex(s[n:], 4); bytes.HasPrefix(s[n:], []byte(`\u`)) {
			if pair := utf16.DecodeRune(r, lo); pair != unicode.ReplacementChar {
				return pair, n + m
			}
		}
	}
	return 0, 0
}

// hex reads the k hex digits after an escape's backslash and letter, and
// returns the character they make and the escape's length, or 0.
func hex(s []byte, k int) (rune, int) {
	if len(s) < 2+k {
		return 0, 0
	}
	v, err := strconv.ParseUint(string(s[2:2+k]), 16, 32)
	if err != nil {
		return 0, 0
	}
	return rune(v), 2 + k
}

// letters returns a reading's letters and digits as a search text: those
// split only by gaps together, the rest apart, with a 0 byte between,
// which no key holds.
func letters(rd reading) searchText {
	var h searchText
	for i := 0; i < len(rd.b); {
		r, n := utf8.DecodeRune(rd.b[i:])
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			for k := range n {
				h.add(rd.b[i+k], rd.pos(i), rd.pos(i+n))
			}
		case gap(r):
		case len(h.b) > 0 && h.b[len(h.b)-1] != 0:
			h.add(0, rd.pos(i), rd.pos(i))
		}
		i += n
	}
	return h
}

// spaced returns a reading as a search text with each run of spaces as one
// space.
func spaced(rd reading) searchText {
	var h searchText
	run := false
	for i := 0; i < len(rd.b); {
		r, n := utf8.DecodeRune(rd.b[i:])
		space := unicode.IsSpace(r)
		switch {
		case !space:
			for k := range n {
				h.add(rd.b[i+k], rd.pos(i), rd.pos(i+n))
			}
		case run: // the run goes on
			h.to[len(h.to)-1] = rd.pos(i + n)
		default:
			h.add(' ', rd.pos(i), rd.pos(i+n))
		}
		run = space
		i += n
	}
	return h
}

// matches returns the places text shows any of the values, whole or in
// part, in any of its readings.
func (f *finder) matches(text []byte) []match {
	if len(f.keys) == 0 {
		return nil
	}
	var ms []match
	for _, rd := range readings(text) {
		grouped := letters(rd)
		ms = f.grouped.find(grouped, ms)
		if len(f.exact.lens) > 0 {
			ms = f.exact.find(spaced(rd), ms)
		}
		var hits []match // parts, as places in the search text
		f.parts.each(grouped, func(i, l int, e entry) { hits = append(hits, match{from: i, to: i + l, entry: e}) })
		ms = runs(grouped, hits, ms)
	}
	return ms
}

// replace returns text with each match as its value's reference, or as the
// mark of a part. Each byte a whole value covers goes to the longest that
// covers it, of two as long the first; a byte no whole value covers, to the
// longest run of parts that covers it; and each run of bytes one match has
// becomes its reference or mark. So where values overlap, the shorter
// covers what the longer leaves, a part what the wholes leave, and nothing
// of any of them shows.
func replace(text []byte, ms []match) []byte {
	sort.SliceStable(ms, func(i, j int) bool {
		switch {
		case ms[i].part != ms[j].part:
			return !ms[i].part
		case ms[i].rank != ms[j].rank:
			return ms[i].rank > ms[j].rank
		}
		return ms[i].from < ms[j].from
	})
	owner := make([]int, len(text)) // the index in ms of a byte's match, plus one
	for i, m := range ms {
		for k := m.from; k < m.to; k++ {
			if owner[k] == 0 {
				owner[k] = i + 1
			}
		}
	}
	out := make([]byte, 0, len(text))
	for k := 0; k < len(text); {
		o := owner[k]
		if o == 0 {
			out = append(out, text[k])
			k++
			continue
		}
		if m := ms[o-1]; m.part {
			out = append(out, partMark(m.name)...)
		} else {
			out = append(out, ref(m.name)...)
		}
		for k < len(text) && owner[k] == o {
			k++
		}
	}
	return out
}
