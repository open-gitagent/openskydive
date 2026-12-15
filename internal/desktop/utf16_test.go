// Tests of counting a span of text in UTF-16 units.

package desktop

import "testing"

// TestASpanOfCharactersBecomesUTF16Units checks that a span counted in
// characters is counted again in UTF-16 units: the same for text inside
// the Basic Multilingual Plane, accents and the euro sign among it, and
// longer past an emoji, which is two units.
func TestASpanOfCharactersBecomesUTF16Units(t *testing.T) {
	for _, c := range []struct {
		text       string
		start, end int
		s16, e16   int
	}{
		{"Grace Hopper", 6, 12, 6, 12},
		{"Héllo, Wörld! €5", 7, 12, 7, 12},
		{"a😀b", 2, 3, 3, 4},
		{"a😀b", 0, 2, 0, 3},
		{"a😀b😀c", 2, 4, 3, 6},
		{"😀", 0, 1, 0, 2},
		{"", 0, 0, 0, 0},
	} {
		if s16, e16 := UTF16Span(c.text, c.start, c.end); s16 != c.s16 || e16 != c.e16 {
			t.Errorf("UTF16Span(%q, %d, %d) = %d, %d, want %d, %d", c.text, c.start, c.end, s16, e16, c.s16, c.e16)
		}
	}
}
