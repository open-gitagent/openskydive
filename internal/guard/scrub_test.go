// Tests of how the guard finds values in a text and scrubs them out: as
// apps group them, as encoders write them, in parts, where they overlap,
// and those it finds that look sensitive.

package guard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

// TestAValueShowsAsItsReferenceHoweverItIsGrouped checks that a sealed value
// of digits comes out as its reference with any spaces or dashes between
// its groups, and inside a longer number; and that a value of other
// characters comes out as it is written.
func TestAValueShowsAsItsReferenceHoweverItIsGrouped(t *testing.T) {
	r := newRig(t, nil, map[string]string{"bank_account": "123456789012", "vendor": `ACME "North" Ltd`})
	for _, shown := range []string{"123456789012", "1234 5678 9012", "1234-5678-9012"} {
		if got := r.g.Scrub(`[2] textbox "Account Number" = "` + shown + `"`); got != `[2] textbox "Account Number" = "⟪bank_account⟫"` {
			t.Errorf("%q: %s", shown, got)
		}
	}
	if got := r.g.Scrub("pid 123456789012345"); got != "pid ⟪bank_account⟫345" {
		t.Errorf("inside a longer number: %s", got)
	}
	if got := r.g.Scrub(`Vendor ACME "North" Ltd.`); got != "Vendor ⟪vendor⟫." {
		t.Errorf("a value of other characters: %s", got)
	}
}

// TestEveryPartOfAResultIsScrubbed checks that a result's strings and its
// objects' keys are all scrubbed, while its numbers stay as they are
// written, one that shows a value's digits among them; and that a result
// with nothing to scrub comes back as the driver sent it.
func TestEveryPartOfAResultIsScrubbed(t *testing.T) {
	r := newRig(t, nil, map[string]string{"bank_account": "123456789012"})
	r.driver.answer = func(json.RawMessage) string {
		return `{"content":[{"type":"text","text":"= 123456789012"}],"isError":false,` +
			`"structuredContent":{"window_id":91234567890123,"pid":98765432109876543,"123456789012":{"n":1}}}`
	}
	out, err := r.call("read_window", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	var back struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Structured map[string]any `json:"structuredContent"`
	}
	d := json.NewDecoder(bytes.NewReader(out))
	d.UseNumber()
	if err := d.Decode(&back); err != nil {
		t.Fatal(err)
	}
	s := back.Structured
	if back.Content[0].Text != "= ⟪bank_account⟫" || s["window_id"] != json.Number("91234567890123") || s["pid"] != json.Number("98765432109876543") ||
		s["⟪bank_account⟫"] == nil {
		t.Fatalf("scrubbed %s", out)
	}

	clean := `{"content":[{"type":"text","text":"nothing here"}],  "isError":false}`
	r.driver.answer = func(json.RawMessage) string { return clean }
	if out, err := r.call("read_window", `{}`); err != nil || string(out) != clean {
		t.Fatalf("a clean result came back as %s: %v", out, err)
	}
}

// TestValuesThatLookSensitiveAreSealedAsFound checks that an IBAN whose check
// digits hold, a card number whose Luhn digit holds, and the value of a
// field labelled as an account are sealed as found values: scrubbed from
// then on, and sent back by their reference. Masked values, wrong check
// digits, ordinary numbers and values already held are not.
func TestValuesThatLookSensitiveAreSealedAsFound(t *testing.T) {
	r := newRig(t, nil, map[string]string{"bank_account": "123456789012"})
	screen := strings.Join([]string{
		`[1] textbox "IBAN" = "GB29 NWBK 6016 1331 9268 19"`,
		`text "Card 4111 1111 1111 1111 on file"`,
		`[2] textbox "Supplier account no." = "00456712"`,
		`[3] textbox "Account Number" = "123456789012"`,
		`[4] textbox "Account Number" = "XXXX9012"`,
		`text "GB00 NWBK 6016 1331 9268 19 is wrong"`,
		`text "Order 4111111111111112 and invoice 20261104"`,
		`[5] textbox "Supplier" = "ACME Supplies"`,
	}, "\n")
	got := r.g.Scrub(screen)
	for _, want := range []string{`"IBAN" = "⟪found_1⟫"`, `Card ⟪found_2⟫ on file`, `"Supplier account no." = "⟪found_3⟫"`,
		`"Account Number" = "⟪bank_account⟫"`, `"XXXX9012"`, `"ACME Supplies"`, "invoice 20261104"} {
		if !strings.Contains(got, want) {
			t.Errorf("the scrubbed screen lacks %s:\n%s", want, got)
		}
	}
	for _, shown := range []string{"NWBK", "4111", "00456712", "found_4"} {
		if strings.Contains(got, shown) {
			t.Errorf("the scrubbed screen shows %s:\n%s", shown, got)
		}
	}
	if again := r.g.Scrub(screen); again != got {
		t.Errorf("a second scrub found more:\n%s", again)
	}
	for ref, want := range map[string]string{"⟪found_1⟫": "GB29 NWBK 6016 1331 9268 19", "⟪found_2⟫": "4111 1111 1111 1111", "⟪found_3⟫": "00456712"} {
		if typed := r.typed(t, ref); typed != want {
			t.Errorf("%s typed %q, want %q", ref, typed, want)
		}
	}
}

// TestOnlyAFieldLabelledAsAnAccountIsSealed checks that the value of a
// field (a textbox, a combo box and the like) labelled as an account is
// sealed as found, and the value of a tab, a window, a document or a link
// with such a name is not: a browser's tab shows its page's address.
func TestOnlyAFieldLabelledAsAnAccountIsSealed(t *testing.T) {
	r := newRig(t, nil, nil)
	screen := strings.Join([]string{
		`tab "Manage Bank Accounts" = "http://192.168.64.1:8787/bank/"`,
		`  [4] link "Bank account settings" = "http://192.168.64.1:8787/bank/edit"`,
		`window "Account number lookup" = "Lookup 2026"`,
		`[5] document "Bank account letter" = "Dear supplier"`,
		`[6] combobox "Bank account" = "00456712"`,
	}, "\n")
	got := r.g.Scrub(screen)
	for _, want := range []string{"http://192.168.64.1:8787/bank/", "http://192.168.64.1:8787/bank/edit", `"Lookup 2026"`, `"Dear supplier"`, `combobox "Bank account" = "⟪found_1⟫"`} {
		if !strings.Contains(got, want) {
			t.Errorf("the scrubbed screen lacks %s:\n%s", want, got)
		}
	}
}

// TestTokensAreSealedAsFound checks that what signs a person or a program
// in, shown anywhere, is sealed as found: a JSON web token, a token after
// "Bearer", and keys of the shapes their issuers give them; and that a
// word that only looks long, as a page's id, is not.
func TestTokensAreSealedAsFound(t *testing.T) {
	jwt := "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJhZGEifQ.c2lnbmF0dXJlLXZhbHVl"
	screen := strings.Join([]string{
		`text "token ` + jwt + `"`,
		`<meta content="Bearer abc123DEF456ghi789JKL0">`,
		`<input value="sk-live-4f9a8b7c6d5e4f3a2b1c">`,
		`text "pay with sk_live_4f9a8b7c6d5e4f3a2b1cXY"`,
		`text "maps key AIzaSyA1234567890abcdefghijklmnopqrstuv"`,
		`text "glpat-abcdefghij1234567890"`,
		`<div id="accordion-panel-settings-advanced">`,
	}, "\n")
	r := newRig(t, nil, nil)
	got := r.g.Scrub(screen)
	for _, secret := range []string{jwt, "abc123DEF456ghi789JKL0", "sk-live-4f9a8b7c6d5e4f3a2b1c", "sk_live_4f9a8b7c6d5e4f3a2b1cXY",
		"AIzaSyA1234567890abcdefghijklmnopqrstuv", "glpat-abcdefghij1234567890"} {
		if strings.Contains(got, secret) {
			t.Errorf("the scrubbed text shows %s:\n%s", secret, got)
		}
	}
	if !strings.Contains(got, "accordion-panel-settings-advanced") {
		t.Errorf("a long id was taken for a token:\n%s", got)
	}
}

// TestATextThatLooksSecretIsToldApart checks LooksSecret, which Comm Head
// asks of a value a recording captured: a key, a web token, a card number
// or an IBAN looks secret, alone or among other words; a name, a date, a
// masked number or a long id does not.
func TestATextThatLooksSecretIsToldApart(t *testing.T) {
	for _, text := range []string{"sk-live-4f9a8b7c6d5e4f3a2b1c", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJhZGEifQ.c2lnbmF0dXJlLXZhbHVl",
		"4111 1111 1111 1111", "GB29 NWBK 6016 1331 9268 19", "key: ghp_abcdefghijklmnop1234"} {
		if !LooksSecret(text) {
			t.Errorf("%q does not look secret", text)
		}
	}
	for _, text := range []string{"", "Ada Lovelace", "2026-11-04", "XXXX9012", "accordion-panel-settings-advanced", "4111 1111 1111 1112"} {
		if LooksSecret(text) {
			t.Errorf("%q looks secret", text)
		}
	}
}

// TestAValueUnderTwoNamesShowsAsOne checks that a value sealed under two
// names, however it is grouped, always comes out as the first name, and
// that a found value takes the next name no sealed value has.
func TestAValueUnderTwoNamesShowsAsOne(t *testing.T) {
	for range 20 {
		r := newRig(t, nil, map[string]string{"payee": "GB29 NWBK 6016 1331 9268 19", "account_2": "GB29NWBK60161331926819", "found_1": "DE89370400440532013000"})
		for _, shown := range []string{"GB29NWBK60161331926819", "GB29 NWBK 6016 1331 9268 19"} {
			if got := r.g.Scrub(`"Account" = "` + shown + `"`); got != `"Account" = "⟪account_2⟫"` {
				t.Fatalf("%s came back as %s", shown, got)
			}
		}
		if got := r.g.Scrub("IBAN DE89370400440532013000 or GB82 WEST 1234 5698 7654 32"); got != "IBAN ⟪found_1⟫ or ⟪found_2⟫" {
			t.Fatal(got)
		}
	}
}

// TestManyValuesAreFoundAsAppsShowThem checks that a guard holding thousands
// of values finds each as an app shows it, with any run of spaces or dashes
// between its letters and digits, the longer of two that overlap winning,
// and part of a value where only part shows; and that a value of spaces and
// dashes alone is found as it is, never between every character.
func TestManyValuesAreFoundAsAppsShowThem(t *testing.T) {
	values := map[string]string{"vendor": `ACME "North" Ltd`, "short": "56789012", "long": "5678901234567"}
	for i := 1; i <= 10000; i++ {
		values["account_"+strconv.Itoa(i)] = "GB29NWBK6016" + strconv.Itoa(1000000000+i)
	}
	r := newRig(t, nil, values)
	for shown, want := range map[string]string{
		"GB29NWBK60161000000007":            "⟪account_7⟫",
		"GB29 NWBK 6016 1000 0000 07":       "⟪account_7⟫",
		"GB29-NWBK-6016-1000-0000-07":       "⟪account_7⟫",
		"GB29  NWBK 6016 - 1000 0000 07":    "⟪account_7⟫",
		"GB29NWBK60161000010000 and more":   "⟪account_10000⟫ and more",
		`Vendor ACME "North" Ltd.`:          "Vendor ⟪vendor⟫.",
		"12345678901234567":                 "⟪part of long⟫⟪long⟫", // its first six are long's last
		"9 5678 9012 0":                     "9 ⟪short⟫ 0",
		"GB29NWBK60161000000007, ⟪short⟫ x": "⟪account_7⟫, ⟪short⟫ x",
	} {
		if got := r.g.Scrub(shown); got != want {
			t.Errorf("%q: %q, want %q", shown, got, want)
		}
	}
	// Not the whole value, but six of its letters and digits and more in a
	// row: part of a value, which thousands share here.
	for shown, kept := range map[string]string{"GB29.NWBK60161000000007": "GB29.", "gb29nwbk60161000000007": "gb29nwbk"} {
		if got := r.g.Scrub(shown); !strings.HasPrefix(got, kept+"⟪part of account_") || !strings.HasSuffix(got, "⟫") || strings.Count(got, "⟪") != 1 {
			t.Errorf("%q: %q", shown, got)
		}
	}
	if got := newRig(t, nil, map[string]string{"rule": "-- --"}).g.Scrub("a-b -- -- c"); got != "a-b ⟪rule⟫ c" {
		t.Fatalf("dashes: %q", got)
	}
}

// TestEveryStringOfAResultIsSearched checks that values that look sensitive
// are found in every string of a result, however deep and however far into
// a long one, an object's keys among them.
func TestEveryStringOfAResultIsSearched(t *testing.T) {
	r := newRig(t, nil, nil)
	long := strings.Repeat("Pay the supplier by transfer each month. ", 3) + "Account GB82WEST12345698765432."
	r.driver.answer = func(json.RawMessage) string {
		return `{"content":[{"type":"text","text":` + strconv.Quote(long) + `}],"isError":false,` +
			`"structuredContent":{"rows":[{"DE89370400440532013000":{"n":1}}]}}`
	}
	out, err := r.call("read_window", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	if strings.Contains(got, "GB82WEST") || strings.Contains(got, "DE8937") || !strings.Contains(got, "Account ⟪found_") || !strings.Contains(got, `{"⟪found_`) {
		t.Fatalf("scrubbed %s", got)
	}
	refs := []string{r.g.Scrub("GB82 WEST 1234 5698 7654 32"), r.g.Scrub("DE89 3704 0044 0532 0130 00")}
	slices.Sort(refs)
	if !slices.Equal(refs, []string{"⟪found_1⟫", "⟪found_2⟫"}) {
		t.Fatalf("found %q", refs)
	}
}

// TestEveryGapAnAppWritesIsAGap checks that a gap between a value's groups is
// any space (a no-break space, a narrow or figure space, a tab, a new line)
// or any dash, as apps write them: a value is found and scrubbed whichever
// it shows, and kept as it was shown. A value of other characters is found
// with any run of spaces as one space, and its digits alone as a part.
func TestEveryGapAnAppWritesIsAGap(t *testing.T) {
	const iban = "GB82WEST12345698765432"
	for _, shown := range []string{
		"GB82\u00a0WEST\u00a01234\u00a05698\u00a07654\u00a032",
		"GB82\u202fWEST\u202f1234\u202f5698\u202f7654\u202f32",
		"GB82\u2007WEST\u20071234\u20075698\u20077654\u200732",
		"GB82\tWEST\t1234\t5698\t7654\t32",
		"GB82 WEST 1234\n5698 7654 32",
		"GB82\u2013WEST\u20131234\u20135698\u20137654\u201332",
		"GB82\u2212WEST \u2014 1234 5698 7654 32",
	} {
		r := newRig(t, nil, nil)
		if got := r.g.Scrub("Payee " + shown + " EUR 100.00"); got != "Payee ⟪found_1⟫ EUR 100.00" {
			t.Errorf("%q: scrubbed %q", shown, got)
		}
		if typed := r.typed(t, "⟪found_1⟫"); typed != shown {
			t.Errorf("%q: kept %q", shown, typed)
		}
		held := newRig(t, nil, map[string]string{"account_1": iban})
		if got := held.g.Scrub("Payee " + shown + "."); got != "Payee ⟪account_1⟫." {
			t.Errorf("%q: scrubbed %q", shown, got)
		}
	}
	for _, shown := range []string{"4111\u20131111\u20131111\u20131111", "4111\u00a01111\u00a01111\u00a01111", "4111\t1111\n1111 1111"} {
		r := newRig(t, nil, nil)
		if got := r.g.Scrub("qty 2 " + shown + " 23"); got != "qty 2 ⟪found_1⟫ 23" {
			t.Errorf("%q: scrubbed %q", shown, got)
		}
		if typed := r.typed(t, "⟪found_1⟫"); typed != shown {
			t.Errorf("%q: kept %q", shown, typed)
		}
	}
	// An IBAN at the end of a line, with more groups on the next.
	r := newRig(t, nil, nil)
	if got := r.g.Scrub("IBAN GB82WEST12345698765432\nBIC NWBKGB2L"); got != "IBAN ⟪found_1⟫\nBIC NWBKGB2L" || r.typed(t, "⟪found_1⟫") != iban {
		t.Errorf("beside the next line: %q", got)
	}
	// A value found by its label holds punctuation: a read runs its spaces
	// together, and an app keeps them as they were.
	r = newRig(t, nil, nil)
	if got := r.g.Scrub(`[1] textbox "Bank account" = "Smith & Co. 12345678"`); got != `[1] textbox "Bank account" = "⟪found_1⟫"` {
		t.Fatalf("by its label: %q", got)
	}
	for _, held := range []string{"Smith &  Co.\n12345678", "Smith\t& Co.  12345678", "Smith & Co. 12345678"} {
		if got := r.g.Scrub("= " + held + "!"); got != "= ⟪found_1⟫!" {
			t.Errorf("%q: scrubbed %q", held, got)
		}
	}
	if got := r.g.Scrub("Smith&Co. 12345678"); got != "Smith&Co. ⟪part of found_1⟫" {
		t.Errorf("not the whole value, but its digits: %q", got)
	}
}

// TestAValueJSONEscapesIsScrubbed checks that a value holding characters
// JSON escapes (& < > for some encoders, a quote and a backslash for all) is
// scrubbed from a result all the same, and found there by its label.
func TestAValueJSONEscapesIsScrubbed(t *testing.T) {
	for _, val := range []string{"Smith & Co 12345678", "<North> Ltd 1234", `ACME "North" Ltd`, `C:\vendors\acme`} {
		r := newRig(t, nil, map[string]string{"vendor": val})
		r.driver.answer = func(json.RawMessage) string { return textResult("Vendor " + val + ".") }
		out, err := r.call("read_window", `{}`)
		if err != nil {
			t.Fatal(err)
		}
		if got := firstText(t, out); got != "Vendor ⟪vendor⟫." {
			t.Errorf("%q: scrubbed %s", val, got)
		}
	}
	r := newRig(t, nil, nil)
	r.driver.answer = func(json.RawMessage) string { return textResult(`[1] textbox "Bank account" = "Smith & Co 12345678"`) }
	out, err := r.call("read_window", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := firstText(t, out); got != `[1] textbox "Bank account" = "⟪found_1⟫"` {
		t.Fatalf("scrubbed %s", got)
	}
	if typed := r.typed(t, "⟪found_1⟫"); typed != "Smith & Co 12345678" {
		t.Fatalf("kept %q", typed)
	}
}

// TestAValueAQuotedLineWritesIsScrubbed checks that a value a read of a
// window quotes, its quotes and backslashes escaped, is found by its label
// as it is, and scrubbed both as the line writes it and as it is.
func TestAValueAQuotedLineWritesIsScrubbed(t *testing.T) {
	val := `Ref "A\B" 12345678`
	line := `[1] textbox "Bank account" = ` + strconv.Quote(val)
	r := newRig(t, nil, nil)
	if got := r.g.Scrub(line); got != `[1] textbox "Bank account" = "⟪found_1⟫"` {
		t.Fatalf("scrubbed %s", got)
	}
	if typed := r.typed(t, "⟪found_1⟫"); typed != val {
		t.Fatalf("kept %q", typed)
	}
	if got := r.g.Scrub("Note: " + val); got != "Note: ⟪found_1⟫" {
		t.Fatalf("as it is: %s", got)
	}
}

// asciiJSON is a string's inside as a JSON encoder that writes ASCII only
// writes it: every other character as \u, two for one past U+FFFF.
func asciiJSON(s string) string {
	b, _ := json.Marshal(s)
	var out strings.Builder
	for _, r := range string(b[1 : len(b)-1]) {
		if r < utf8.RuneSelf {
			out.WriteRune(r)
			continue
		}
		for _, u := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&out, `\u%04x`, u)
		}
	}
	return out.String()
}

// TestAValueIsScrubbedInEveryFormItIsWrittenIn checks that a value is
// scrubbed, and found by its label, in each form an encoder writes it: as
// it is, as Go's JSON escapes it (& < > too), as Go quotes it, and as JSON
// written in ASCII. A result that repeats the arguments the guard sent is
// scrubbed of the value they held; a backslash that starts no escape, or
// an escape that stands for no character, is read as it is.
func TestAValueIsScrubbedInEveryFormItIsWrittenIn(t *testing.T) {
	for _, val := range []string{"Smith & Co 12345678", "<ACME> Ltd 1234", `ACME "North" Ltd`, `C:\vendors\acme`, "Müller & Söhne 4821", "Acme \U0001d49c Ltd 4821"} {
		marshalled, _ := json.Marshal(val)
		quoted := strconv.Quote(val)
		for _, form := range []string{val, string(marshalled[1 : len(marshalled)-1]), quoted[1 : len(quoted)-1], asciiJSON(val)} {
			held := newRig(t, nil, map[string]string{"vendor": val})
			if got := held.g.Scrub("bad arguments: " + form + "."); got != "bad arguments: ⟪vendor⟫." {
				t.Errorf("%q written %s: scrubbed %q", val, form, got)
			}
			if form == val {
				continue // a read quotes a value it shows
			}
			field := `[1] textbox "Bank account" = "` + form + `"`
			r := newRig(t, nil, nil)
			if got := r.g.Scrub(field); got != `[1] textbox "Bank account" = "⟪found_1⟫"` {
				t.Errorf("%q written %s: scrubbed %q", val, form, got)
			}
			if typed := r.typed(t, "⟪found_1⟫"); typed != val {
				t.Errorf("%q written %s: kept %q", val, form, typed)
			}
			if got := held.g.Scrub(field); got != `[1] textbox "Bank account" = "⟪vendor⟫"` {
				t.Errorf("%q written %s: found again as %q", val, form, got)
			}
		}
		r := newRig(t, nil, map[string]string{"vendor": val})
		r.driver.answer = func(args json.RawMessage) string { return textResult("received " + string(args)) }
		out, err := r.call("fill_field", `{"element_token":"s1:1","value":"⟪vendor⟫"}`)
		if err != nil {
			t.Fatal(err)
		}
		if got := firstText(t, out); got != `received {"_verify":"required","element_token":"s1:1","value":"⟪vendor⟫"}` {
			t.Errorf("%q: the arguments came back as %q", val, got)
		}
	}
	r := newRig(t, nil, map[string]string{"path": `C:\zz\ud800 1234`})
	if got := r.g.Scrub(`at C:\zz\ud800 1234.`); got != "at ⟪path⟫." {
		t.Errorf("scrubbed %q", got)
	}
}

// TestAnEscapedGapIsAGap checks that a gap an encoder writes escaped (a
// no-break space as \u00a0 or \xa0, a tab and a new line as \t and \n, a
// dash as \u2013) is a gap all the same: the value is found as it reads, and
// scrubbed, whichever of its forms the guard holds.
func TestAnEscapedGapIsAGap(t *testing.T) {
	const iban = "GB82WEST12345698765432"
	nbsp := "GB82\u00a0WEST\u00a01234\u00a05698\u00a07654\u00a032"
	for _, c := range []struct{ shown, value, scrubbed string }{
		{"bad value " + strconv.Quote(nbsp), nbsp, `bad value "⟪found_1⟫"`},
		{"bad value " + `"` + asciiJSON(nbsp) + `"`, nbsp, `bad value "⟪found_1⟫"`},
		{`input_value='GB82\xa0WEST\xa01234\xa05698\xa07654\xa032'`, nbsp, `input_value='⟪found_1⟫'`},
		{`{"v":"GB82\tWEST\t1234\t5698\t7654\t32"}`, "GB82\tWEST\t1234\t5698\t7654\t32", `{"v":"⟪found_1⟫"}`},
		{`{"v":"GB82 WEST 1234\n5698 7654 32"}`, "GB82 WEST 1234\n5698 7654 32", `{"v":"⟪found_1⟫"}`},
		{`{"v":"GB82\u2013WEST\u20131234\u20135698\u20137654\u201332"}`, "GB82\u2013WEST\u20131234\u20135698\u20137654\u201332", `{"v":"⟪found_1⟫"}`},
		{`card '4111\xa01111\xa01111\xa01111' refused`, "4111\u00a01111\u00a01111\u00a01111", `card '⟪found_1⟫' refused`},
	} {
		r := newRig(t, nil, nil)
		if got := r.g.Scrub(c.shown); got != c.scrubbed {
			t.Errorf("%s: scrubbed %s", c.shown, got)
		}
		if typed := r.typed(t, "⟪found_1⟫"); typed != c.value {
			t.Errorf("%s: kept %q", c.shown, typed)
		}
		if c.value[0] != 'G' {
			continue
		}
		for _, held := range []string{iban, nbsp} {
			want := strings.ReplaceAll(c.scrubbed, "found_1", "account_1")
			if got := newRig(t, nil, map[string]string{"account_1": held}).g.Scrub(c.shown); got != want {
				t.Errorf("%s: holding %q, scrubbed %s", c.shown, held, got)
			}
		}
	}
}

// TestOverlappingValuesAreAllFoundAndNoneShows checks that a value starting
// inside another in the same run of groups is found too, and that where
// values overlap, each character goes to the longest, of two as long the
// first, so none of them shows.
func TestOverlappingValuesAreAllFoundAndNoneShows(t *testing.T) {
	// 4000 0004 4111 1111 passes the card checks, and so does the card that
	// starts at its third group.
	r := newRig(t, nil, nil)
	if got := r.g.Scrub("Ref 4000 0004 4111 1111 1111 1111."); got != "Ref ⟪found_1⟫⟪found_2⟫." {
		t.Fatalf("scrubbed %q", got)
	}
	if one, two := r.typed(t, "⟪found_1⟫"), r.typed(t, "⟪found_2⟫"); one != "4000 0004 4111 1111" || two != "4111 1111 1111 1111" {
		t.Fatalf("kept %q and %q", one, two)
	}
	if got := r.g.Scrub("card 4111 1111 1111 1111"); got != "card ⟪found_2⟫" {
		t.Fatalf("the card alone: %q", got)
	}
	held := newRig(t, nil, map[string]string{"vendor": "ACME Ltd 1234", "account": "1234 5678 9012"})
	if got := held.g.Scrub("Pay ACME Ltd 1234 5678 9012 now"); got != "Pay ⟪vendor⟫⟪account⟫ now" {
		t.Fatalf("overlapping values: %q", got)
	}
}

// TestANumberIsNeverScrubbed checks that a number in a result stays the
// number the driver sent, though its digits hold a sealed value or look
// like a card number, while a text beside it that shows the value is
// scrubbed: a window 264412, with a sealed PIN 4412, is still window
// 264412 to whoever reads the result.
func TestANumberIsNeverScrubbed(t *testing.T) {
	r := newRig(t, nil, map[string]string{"approver_pin": "4412"})
	r.driver.answer = func(json.RawMessage) string {
		return `{"content":[{"type":"text","text":"window 264412: Report 4412"}],"isError":false,` +
			`"structuredContent":{"windows":[{"window_id":264412,"title":"Report 4412"}],"card":4111111111111111}}`
	}
	out, err := r.call("find_windows", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"content":[{"text":"window 26⟪approver_pin⟫: Report ⟪approver_pin⟫","type":"text"}],"isError":false,` +
		`"structuredContent":{"card":4111111111111111,"windows":[{"title":"Report ⟪approver_pin⟫","window_id":264412}]}}`
	if string(out) != want {
		t.Fatalf("scrubbed %s\nwant %s", out, want)
	}
	if got := r.g.Scrub("card 4111111111111111"); got != "card ⟪found_1⟫" {
		t.Errorf("the card number in a text: %s", got)
	}
}

// TestAPartOfAValueIsHidden checks that six or more of a value's letters and
// digits in a row, one of them a digit, are hidden wherever they show, gaps
// aside, as ⟪part of name⟫; that the whole value is still its reference;
// that a shorter run, or letters alone, stay as they are; that where a whole
// value shows beside part of another, the part covers the rest; that a
// number showing a part stays a number; and that a part is named by the
// value whose own digits it shows.
func TestAPartOfAValueIsHidden(t *testing.T) {
	r := newRig(t, nil, map[string]string{"iban": "GB29 NWBK 6016 1331 9268 19", "account": "31926819", "vendor": "Riverside Holdings 4821"})
	for shown, want := range map[string]string{
		`[2] textbox "Target" = "GB29 NWBK 6016"`:    `[2] textbox "Target" = "⟪part of iban⟫"`,
		`[2] textbox "Target" = "GB29NWBK6016"`:      `[2] textbox "Target" = "⟪part of iban⟫"`,
		"ref:NWBK-6016-13/x":                         "ref:⟪part of iban⟫/x",
		"Sort code 60-16-13":                         "Sort code ⟪part of iban⟫",
		"IBAN GB29 NWBK 6016 1331 9268 19 on file":   "IBAN ⟪iban⟫ on file",
		"Account 3192 6819":                          "Account ⟪account⟫",
		"Paid from 1331 9268 19":                     "Paid from ⟪part of iban⟫⟪account⟫",
		"GB29N and 2026 and 60161":                   "GB29N and 2026 and 60161",
		"Riverside Holdings, a riverside walk":       "Riverside Holdings, a riverside walk",
		`{"v":"NWBK 6016 1331","n":"Holdings 4821"}`: `{"v":"⟪part of iban⟫","n":"Hol⟪part of vendor⟫"}`,
	} {
		if got := r.g.Scrub(shown); got != want {
			t.Errorf("%s: scrubbed %s, want %s", shown, got, want)
		}
	}
	numbers := `{"content":[],"isError":false,"structuredContent":{"sort":601613,"count":3}}`
	r.driver.answer = func(json.RawMessage) string { return numbers }
	if out, err := r.call("read_window", `{}`); err != nil || string(out) != numbers {
		t.Fatalf("a number that shows a part is a number all the same: %s %v", out, err)
	}
	bank := newRig(t, nil, map[string]string{"payee": "GB29 NWBK 6016 1331 9268 19", "supplier": "GB94 NWBK 6016 5544 3322 11"})
	if got := bank.g.Scrub("NWBK 6016 5544 33"); got != "⟪part of supplier⟫" {
		t.Fatalf("a part of the second of two: %s", got)
	}
	short := newRig(t, nil, map[string]string{"pin": "48213", "code": "A1B2C3"})
	if got := short.g.Scrub("pins 4821 and A1B2C and A1B2C3"); got != "pins 4821 and A1B2C and ⟪code⟫" {
		t.Fatalf("short values: %s", got)
	}
}

// TestAReferenceIsScrubbedAsTheValueItNames checks that Scrub reads each
// reference to a value the guard holds as that value, so a text that shows
// one value, by the value or by any reference to it, comes out as the same
// reference as a result shows it: the value under two names, grouped or
// not, and a found value. A reference to no value, and the mark of a part,
// stay as they are; and a refusal names the reference it refused, as it is
// written, and none the session holds.
func TestAReferenceIsScrubbedAsTheValueItNames(t *testing.T) {
	r := newRig(t, nil, map[string]string{"account_number_1": "12345678", "account_number_2": "1234 5678", "pin": "2026"})
	r.driver.answer = func(json.RawMessage) string { return textResult(`[3] textbox "Account Number" = "1234 5678"`) }
	out, err := r.call("read_window", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := firstText(t, out); got != `[3] textbox "Account Number" = "⟪account_number_1⟫"` {
		t.Fatalf("the result shows %s", got)
	}
	for text, want := range map[string]string{
		"⟪account_number_2⟫": "⟪account_number_1⟫",
		"⟪account_number_1⟫": "⟪account_number_1⟫",
		"12345678":           "⟪account_number_1⟫",
		"Report ⟪pin⟫":       "Report ⟪pin⟫",
		"Report 2026":        "Report ⟪pin⟫",
		"⟪iban⟫ and ⟪part of account_number_2⟫":    "⟪iban⟫ and ⟪part of account_number_2⟫",
		"Pay GB29 NWBK 6016 1331 9268 19 by ⟪pin⟫": "Pay ⟪found_1⟫ by ⟪pin⟫",
		"⟪found_1⟫": "⟪found_1⟫",
	} {
		if got := r.g.Scrub(text); got != want {
			t.Errorf("%s: scrubbed %s, want %s", text, got, want)
		}
	}
	_, err = r.call("type_keys", `{"element_token":"s1:1","text":"⟪iban⟫"}`)
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "no sealed value ⟪iban⟫") || strings.Contains(err.Error(), "⟪pin⟫") {
		t.Errorf("the refusal: %v", err)
	}
}

// TestAReferenceTheScreenShowsStandsForNothing checks that a result's text
// that spells a reference, as a page that shows "⟪ebs-password⟫" does,
// comes back with other brackets, so a step that types what it read types
// that text and never the secret; a value the guard holds still comes back
// as its own reference.
func TestAReferenceTheScreenShowsStandsForNothing(t *testing.T) {
	r := newRig(t, nil, map[string]string{"ebs-password": "vault-value-4417"})
	r.driver.results = map[string]string{"read_window": textResult(`[2] text "⟪ebs-password⟫" [3] textbox "Password" = "vault-value-4417"`)}
	out, err := r.call("read_window", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	text := firstText(t, out)
	if shown := strings.Split(text, `"`)[1]; r.typed(t, shown) != shown {
		t.Errorf("the screen's text %s was typed as the secret", shown)
	}
	if want := `[2] text "⟨ebs-password⟩" [3] textbox "Password" = "⟪ebs-password⟫"`; text != want {
		t.Fatalf("the result shows %s, want %s", text, want)
	}
}
