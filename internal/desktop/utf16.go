// Counting a span of text in UTF-16 units, as Windows, Java and macOS's
// Accessibility API count text, where the core counts characters.

package desktop

import "unicode/utf16"

// UTF16Span turns a span of text in characters (runes), from start up to
// but not including end, into the same span in UTF-16 units: a character
// beyond the Basic Multilingual Plane, like most emoji, is two units, so
// characters 2 to 3 of "a😀b" are units 3 to 4. It is for the backends
// whose systems count text so, as SameName is, so they count alike.
func UTF16Span(text string, start, end int) (int, int) {
	var s16, e16, i int
	for _, r := range text {
		n := utf16.RuneLen(r) // a rune ranged from a string is always valid
		if i < start {
			s16 += n
		}
		if i < end {
			e16 += n
		}
		i++
	}
	return s16, e16
}
