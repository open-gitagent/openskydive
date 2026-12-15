// What the guard takes for sensitive in a text though nobody sealed it: an
// IBAN, a card number, the value of a field labelled as an account, and a
// token that signs a person or a program in.

package guard

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ibanRe and cardRe find runs of groups split by spaces, every gap read as
// a space, each then searched for an IBAN or a card number. fieldRe finds
// an element as a read of a window writes it, `role "label" = "value"`,
// its label and value each quoted as Go quotes a string. maskedRe matches a value an app shows
// masked, such as "XXXX9012", which is no value to keep.
var (
	ibanRe    = regexp.MustCompile(`\b[A-Z]{2}[0-9]{2}[A-Z0-9]*(?: +[A-Z0-9]+)*\b`)
	cardRe    = regexp.MustCompile(`\b[0-9]+(?: +[0-9]+)*\b`)
	groupRe   = regexp.MustCompile(`[^ ]+`)
	ibanShape = regexp.MustCompile(`^[A-Z]{2}[0-9]{2}[A-Z0-9]{11,30}$`)
	fieldRe   = regexp.MustCompile(`\b([a-z]+) "((?:[^"\\\n]|\\.){1,80})" = "((?:[^"\\\n]|\\.){` + strconv.Itoa(minLen) + `,80})"`)
	maskedRe  = regexp.MustCompile(`^[*xX•#. ]*[0-9]{0,4}$`)
	// tokenRes find what signs a person or a program in: a JSON web token
	// (three base64url parts, the first a JSON header), a token after
	// "Bearer", and keys in the shapes their issuers give them (a prefix
	// such as "sk-", "sk_live_" or "ghp_", then a long run of letters and
	// digits).
	tokenRes = []*regexp.Regexp{
		regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`),
		regexp.MustCompile(`(?i)\bbearer\s+([A-Za-z0-9._~+/-]{16,}=*)`),
		regexp.MustCompile(`\b(?:sk|pk|rk)[-_][A-Za-z0-9_-]{20,}`),
		regexp.MustCompile(`\b(?:ghp|gho|ghs|ghu|github_pat|glpat-|xox[abeprs]|AKIA|ASIA|AIza)[A-Za-z0-9_-]{16,}`),
	}
)

// labels are the words of a field's label whose value is always sensitive.
var labels = []string{"account number", "account no", "acct no", "iban", "sort code", "routing number", "card number", "bank account"}

// fieldRoles are the roles of the elements a person types a value into, the
// only ones whose value a label marks as sensitive. A tab, a window, a
// document or a link named "Bank Accounts" shows a page's address or its
// text, not an account.
var fieldRoles = map[string]bool{"textbox": true, "searchbox": true, "combobox": true, "spinbutton": true}

// sensitive returns the values texts show that look sensitive, each once
// and as the text shows it, leaving out those whose key held has: an IBAN
// whose check digits hold, a card number whose Luhn digit and issuer hold,
// and the value of a field whose label is one of labels. A value an
// encoder escaped is kept as it reads.
func sensitive(texts []string, held map[string]bool) []string {
	seen := map[string]bool{}
	var out []string
	keep := func(val string) {
		val = strings.TrimSpace(val)
		k, _ := key(val)
		if utf8.RuneCountInString(k) < minLen || held[k] || seen[k] || refRe.MatchString(val) || maskedRe.MatchString(asSpaces(val)) {
			return
		}
		seen[k] = true
		out = append(out, val)
	}
	for _, text := range texts {
		for _, rd := range readings([]byte(text)) {
			keepValid(ibanRe, 34, ibanValid, string(rd.b), keep)
			keepValid(cardRe, 19, cardValid, string(rd.b), keep)
		}
		for _, m := range fieldRe.FindAllStringSubmatch(text, -1) {
			if fieldRoles[m[1]] && labelled(unquote(m[2])) {
				keep(unquote(m[3]))
			}
		}
		for _, re := range tokenRes {
			for _, m := range re.FindAllStringSubmatch(text, -1) {
				keep(m[len(m)-1]) // the token itself: after "Bearer", the part that follows
			}
		}
	}
	return out
}

// LooksSecret reports whether text shows a value the guard takes for
// sensitive though nobody sealed it: a key or token that signs in, a card
// number, an IBAN. Comm Head asks it of a value a recording captured,
// which passes no guard, so a secret typed into a field the screen does
// not mark as a password is still kept as one.
func LooksSecret(text string) bool {
	return len(SecretsIn(text)) > 0
}

// SecretsIn returns the values in text that LooksSecret takes for
// sensitive, each once and as the text shows it, wherever they are in it,
// for the Console to hide them from what it sends a model.
func SecretsIn(text string) []string {
	return sensitive([]string{text}, nil)
}

// labelled reports whether a field's label holds one of labels, in any
// case.
func labelled(label string) bool {
	l := strings.ToLower(label)
	return slices.ContainsFunc(labels, func(want string) bool { return strings.Contains(l, want) })
}

// keepValid keeps, in each run of groups re finds in text, the longest
// value valid takes from each group on, at most most characters without
// its gaps, as text shows it. So a value beside other groups is found all
// the same (an IBAN before a currency, a card number after a count), and so
// is one that starts inside another.
func keepValid(re *regexp.Regexp, most int, valid func(string) bool, text string, keep func(string)) {
	flat := asSpaces(text)
	for _, run := range re.FindAllStringIndex(flat, -1) {
		at := run[0]
		gs := groupRe.FindAllStringIndex(flat[at:run[1]], -1)
		for i := range gs {
			best, n := -1, 0
			for j := i; j < len(gs); j++ {
				if n += gs[j][1] - gs[j][0]; n > most {
					break
				}
				if valid(flat[at+gs[i][0] : at+gs[j][1]]) {
					best = j
				}
			}
			if best >= 0 {
				keep(text[at+gs[i][0] : at+gs[best][1]])
			}
		}
	}
}

// asSpaces returns text with each gap's bytes as spaces, so a pattern reads
// any gap as a space at the place text has it.
func asSpaces(text string) string {
	b := []byte(text)
	for i := 0; i < len(b); {
		r, n := utf8.DecodeRune(b[i:])
		if gap(r) {
			for k := i; k < i+n; k++ {
				b[k] = ' '
			}
		}
		i += n
	}
	return string(b)
}

// unquote returns the text a quoted field's s stands for, its escapes read
// as a search reads them.
func unquote(s string) string {
	if rd, ok := unescape([]byte(s)); ok {
		return string(rd.b)
	}
	return s
}

// ibanValid reports whether s is an IBAN: its shape, its length and its
// mod-97 check digits.
func ibanValid(s string) bool {
	s = canon(s)
	if !ibanShape.MatchString(s) {
		return false
	}
	rem := 0
	for _, c := range s[4:] + s[:4] {
		switch {
		case c >= '0' && c <= '9':
			rem = (rem*10 + int(c-'0')) % 97
		case c >= 'A' && c <= 'Z':
			rem = (rem*100 + int(c-'A') + 10) % 97
		default:
			return false
		}
	}
	return rem == 1
}

// cardValid reports whether s is a payment card's number: its issuer's
// prefix, its length and its Luhn check digit.
func cardValid(s string) bool {
	d := canon(s)
	if len(d) < 13 || len(d) > 19 {
		return false
	}
	issuer := slices.ContainsFunc([]string{"4", "34", "37", "51", "52", "53", "54", "55", "6011", "65"}, func(p string) bool { return strings.HasPrefix(d, p) })
	if !issuer && !(len(d) == 16 && d[:2] >= "22" && d[:2] <= "27") {
		return false
	}
	sum := 0
	for i := range d {
		n := int(d[len(d)-1-i] - '0')
		if i%2 == 1 {
			if n *= 2; n > 9 {
				n -= 9
			}
		}
		sum += n
	}
	return sum%10 == 0
}
