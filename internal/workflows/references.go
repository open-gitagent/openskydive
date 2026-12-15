// References: how a sealed value or a secret is written wherever the model
// may see it, ⟪name⟫.

package workflows

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

var (
	// nameRule is the rule for a name an expression carries: an input's,
	// a captured value's.
	nameRule = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	// referenceRule finds a reference, its name in the first group. A
	// reference's name may also hold "-", as a secret in the vault is
	// named with letters, digits and "-": ⟪ebs-password⟫.
	referenceRule = regexp.MustCompile(`⟪([a-z][a-z0-9_-]{0,39})⟫`)
)

// Reference writes name as its reference: "⟪account_number_1⟫".
func Reference(name string) string {
	return "⟪" + name + "⟫"
}

// referencesIn returns the names of the references in text, in order.
func referencesIn(text string) []string {
	var names []string
	for _, m := range referenceRule.FindAllStringSubmatch(text, -1) {
		names = append(names, m[1])
	}
	return names
}

// isReference reports whether text is one reference and nothing else.
func isReference(text string) bool {
	m := referenceRule.FindStringIndex(text)
	return m != nil && m[0] == 0 && m[1] == len(text)
}

// ColumnName is a rows file's header cell, as a person writes it, as the
// name of a column: lower case, accents dropped, each run of characters
// other than the letters a to z and digits one _, none at either end.
// "E-mail Address" is e_mail_address, "Café" cafe; a name already so is
// itself. The page names a header's cells by the same rule, so the two
// agree. A cell of no letters or digits gives "".
func ColumnName(cell string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(cell) {
		if base, ok := unaccented[r]; ok {
			r = base
		}
		b.WriteRune(r)
	}
	return strings.Trim(nonName.ReplaceAllString(b.String(), "_"), "_")
}

// ColumnNames are a rows file's header cells named as columns
// (ColumnName), in order. A cell whose name the format does not take (none,
// one starting with a digit, one over 30 characters), and two cells giving
// one name, are refused, naming them.
func ColumnNames(header []string) ([]string, error) {
	columns := make([]string, len(header))
	for i, cell := range header {
		columns[i] = ColumnName(cell)
		if !columnRule.MatchString(columns[i]) {
			return nil, fmt.Errorf("the rows file's column %q gives the name %q, which is not a column's: start it with a letter, at most 30 letters, digits and _", cell, columns[i])
		}
		if j := slices.Index(columns[:i], columns[i]); j >= 0 {
			return nil, fmt.Errorf("the rows file's columns %q and %q both give the name %s: rename one", header[j], cell, columns[i])
		}
	}
	return columns, nil
}

// nonName finds each run of characters a column's name may not hold.
var nonName = regexp.MustCompile(`[^a-z0-9]+`)

// unaccented maps each lower-case Latin letter with an accent to the
// letter without it, as a person reads "é" as "e": those that decompose
// into a letter and its accents, as the page drops accents, so "ß", "ø"
// or "ł", which do not, stay other characters there and here.
var unaccented = func() map[rune]rune {
	m := map[rune]rune{}
	for base, accented := range map[rune]string{
		'a': "àáâãäåāăą", 'c': "çćĉċč", 'd': "ď", 'e': "èéêëēĕėęě", 'g': "ĝğġģ", 'h': "ĥ", 'i': "ìíîïĩīĭį",
		'j': "ĵ", 'k': "ķ", 'l': "ĺļľ", 'n': "ñńņň", 'o': "òóôõöōŏő", 'r': "ŕŗř", 's': "śŝşš", 't': "ţť",
		'u': "ùúûüũūŭůűų", 'w': "ŵ", 'y': "ýÿŷ", 'z': "źżž",
	} {
		for _, r := range accented {
			m[r] = base
		}
	}
	return m
}()
