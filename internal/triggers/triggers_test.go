// Tests for a trigger's call: its signature, the records it carries and
// their check against the workflow's columns, when a callback is tried
// again, and which callback addresses are taken.

package triggers

import (
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestACallIsSignedAndChecked checks that a call signed with the secret
// at a time within five minutes is taken, and that a wrong secret, a body
// changed after signing, a time too far off, or a missing header is
// refused.
func TestACallIsSignedAndChecked(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	body := []byte(`{"records":[{"id":"req-1","fields":{"name":"Ada"}}]}`)
	ts := strconv.FormatInt(now.Unix(), 10)
	sig := Sign("trs_secret", now.Unix(), body)
	if !strings.HasPrefix(sig, "sha256=") || len(sig) != len("sha256=")+64 {
		t.Fatalf("the signature is %q", sig)
	}
	if err := Verify("trs_secret", ts, sig, body, now.Add(4*time.Minute)); err != nil {
		t.Errorf("a good call was refused: %v", err)
	}
	for name, c := range map[string]struct {
		secret, ts, sig string
		body            []byte
		at              time.Time
	}{
		"another secret":     {"trs_other", ts, sig, body, now},
		"a changed body":     {"trs_secret", ts, sig, []byte(`{"records":[]}`), now},
		"a time too far off": {"trs_secret", ts, sig, body, now.Add(6 * time.Minute)},
		"no timestamp":       {"trs_secret", "", sig, body, now},
		"no signature":       {"trs_secret", ts, "", body, now},
	} {
		if err := Verify(c.secret, c.ts, c.sig, c.body, c.at); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}

// TestASignatureIsRememberedOnceItsCallIsKept checks that a signature is
// remembered only once its call is kept, so a call that failed before may
// be sent again as it was signed; that a kept one is told while its time
// could still be taken, then forgotten; and that another is its own.
func TestASignatureIsRememberedOnceItsCallIsKept(t *testing.T) {
	r := NewReplays()
	now := time.Unix(1_800_000_000, 0)
	if r.Kept("sha256=aa", now) {
		t.Fatal("a signature no call was kept with is told kept")
	}
	r.Keep("sha256=aa", now)
	if !r.Kept("sha256=aa", now.Add(9*time.Minute)) {
		t.Error("a kept call's signature is forgotten within its window")
	}
	if r.Kept("sha256=bb", now.Add(time.Minute)) {
		t.Error("another signature is told kept")
	}
	if r.Kept("sha256=aa", now.Add(2*Skew+time.Second)) {
		t.Error("a signature was remembered past its window")
	}
}

// TestRecordsAreReadAndChecked checks that a call's body is read as a list
// of records or one record bare; that a record needs an id and fields, at
// most 100 records and a short context; and that the fields are checked
// against the workflow's columns, naming the columns and never a value.
func TestRecordsAreReadAndChecked(t *testing.T) {
	rs, err := Read([]byte(`{"records":[{"id":"req-1","fields":{"name":"Ada","code":"7"},"context":"form 1"}]}`))
	if err != nil || len(rs) != 1 || rs[0].ID != "req-1" || rs[0].Fields["name"] != "Ada" || rs[0].Context != "form 1" {
		t.Fatalf("read %+v, %v", rs, err)
	}
	if rs, err := Read([]byte(`{"id":"req-2","fields":{"name":"Grace","code":"8"}}`)); err != nil || len(rs) != 1 || rs[0].ID != "req-2" {
		t.Errorf("one record bare: %+v, %v", rs, err)
	}
	many := `{"records":[` + strings.Repeat(`{"id":"x","fields":{"name":"a"}},`, 100) + `{"id":"y","fields":{"name":"b"}}]}`
	for name, body := range map[string]string{
		"not JSON":       `records`,
		"no id":          `{"records":[{"fields":{"name":"Ada"}}]}`,
		"no fields":      `{"records":[{"id":"req-1"}]}`,
		"no records":     `{"records":[]}`,
		"over 100":       many,
		"a long context": `{"id":"req-1","fields":{"name":"Ada"},"context":"` + strings.Repeat("x", 1025) + `"}`,
	} {
		if _, err := Read([]byte(body)); err == nil {
			t.Errorf("%s was read", name)
		}
	}
	if err := Check(rs, []string{"name", "code"}); err != nil {
		t.Errorf("records with every column were refused: %v", err)
	}
	err = Check([]Record{{ID: "req-3", Fields: map[string]string{"name": "Secret Value", "colour": "red"}}}, []string{"name", "code"})
	if err == nil || !strings.Contains(err.Error(), "code") || !strings.Contains(err.Error(), "colour") || strings.Contains(err.Error(), "Secret Value") {
		t.Errorf("a record missing a column and giving another: %v, want both named and no value", err)
	}
}

// TestACallbackIsTriedAgainForAboutAnHour checks the waits between a
// callback's attempts, and that it is given up after its eighth.
func TestACallbackIsTriedAgainForAboutAnHour(t *testing.T) {
	want := []time.Duration{15 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 25 * time.Minute}
	for i, w := range want {
		if got, again := Retry(i + 1); !again || got != w {
			t.Errorf("after attempt %d: %v, %v; want %v", i+1, got, again, w)
		}
	}
	if _, again := Retry(MaxAttempts); again {
		t.Error("the eighth attempt is tried again")
	}
}

// TestACallbackAddressIsPublicHTTPS checks that a callback goes to an
// https address that is not private, unless private ones are allowed, as
// on a development box; and that a private address is told apart.
func TestACallbackAddressIsPublicHTTPS(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://hooks.example.com/bank":    true,
		"http://hooks.example.com/bank":     false,
		"https://127.0.0.1/bank":            false,
		"https://10.0.0.5/bank":             false,
		"https://localhost/bank":            false,
		"ftp://hooks.example.com/bank":      false,
		"https://user:pw@hooks.example.com": false,
		"":                                  false,
	} {
		if err := CallbackAddress(raw, false); (err == nil) != ok {
			t.Errorf("%q: %v, want taken %v", raw, err, ok)
		}
	}
	if err := CallbackAddress("http://127.0.0.1:9000/hook", true); err != nil {
		t.Errorf("a private address on a box that allows them: %v", err)
	}
	for addr, private := range map[string]bool{"10.1.2.3": true, "192.168.64.1": true, "127.0.0.1": true, "169.254.1.1": true, "::1": true, "8.8.8.8": false,
		"100.100.100.200": true, "168.63.129.16": true, "64:ff9b::a00:1": true, "fd00::1": true, "2001:4860:4860::8888": false} {
		if got := Private(netip.MustParseAddr(addr)); got != private {
			t.Errorf("%s private %v, want %v", addr, got, private)
		}
	}
}

// TestARecordEndsAsItsRowDidWithNoField checks that a row done, skipped,
// waiting for a person or failed ends its record so, and that a field's value in why is put as
// its column's reference, a value too short to tell from a word left.
func TestARecordEndsAsItsRowDidWithNoField(t *testing.T) {
	for outcome, want := range map[string]string{"done": Done, "skipped": Skipped, "needs_person": NeedsPerson, "failed": Failed, "stopped": Failed} {
		if got, _ := Ended(outcome, ""); got != want {
			t.Errorf("a row %s ends its record %s, want %s", outcome, got, want)
		}
	}
	got := Mask("no bank 999999999 for Payroll USD to a", map[string]string{"bank_number": "999999999", "account_name": "Payroll USD", "x": "to"})
	if want := "no bank ⟪bank_number⟫ for ⟪account_name⟫ to a"; got != want {
		t.Errorf("masked %q, want %q", got, want)
	}
	long := strings.Repeat("a long note ", 8)
	got = Mask(`set "say \"hi\"" and "`+strings.Join(strings.Fields(long), " ")[:60]+`…"`, map[string]string{"greeting": `say "hi"`, "note": long})
	if strings.Contains(got, "hi") || strings.Contains(got, "a long note") {
		t.Errorf("masked %q: a value quoted with its escapes, or cut short, is left", got)
	}
	call, callback := NewSecrets()
	if !strings.HasPrefix(call, "trs_") || !strings.HasPrefix(callback, "tcs_") || len(call) != 68 || call[4:] == callback[4:] {
		t.Errorf("the secrets are %q and %q", call, callback)
	}
}

// TestAScheduleSaysWhenItLastAndNextPlays checks a schedule's times on its
// days in its zone: the last at or before a moment, the next after it,
// none on a day it leaves out, and a schedule with a wrong day, time or
// zone refused.
func TestAScheduleSaysWhenItLastAndNextPlays(t *testing.T) {
	s := Schedule{Days: []string{"mon", "wed"}, Times: []string{"17:30", "09:00"}, Zone: "Asia/Kolkata"}
	if err := s.Check(); err != nil {
		t.Fatal(err)
	}
	ist, _ := time.LoadLocation("Asia/Kolkata")
	at := func(d, h, m int) time.Time { return time.Date(2026, 11, d, h, m, 0, 0, ist) } // 16 Nov 2026 is a Monday
	for _, c := range []struct {
		now, last, next time.Time
	}{
		{at(16, 9, 0), at(16, 9, 0), at(16, 17, 30)},  // at a time: that time is the last
		{at(16, 12, 0), at(16, 9, 0), at(16, 17, 30)}, // between two on a day
		{at(17, 12, 0), at(16, 17, 30), at(18, 9, 0)}, // a day it leaves out
		{at(16, 8, 0), at(11, 17, 30), at(16, 9, 0)},  // before the first of the week: last Wednesday's
		{at(18, 23, 0), at(18, 17, 30), at(23, 9, 0)}, // after the last of the week: next Monday's
	} {
		if got := s.Last(c.now); !got.Equal(c.last) {
			t.Errorf("last at or before %s: %s, want %s", c.now, got, c.last)
		}
		if got := s.Next(c.now); !got.Equal(c.next) {
			t.Errorf("next after %s: %s, want %s", c.now, got, c.next)
		}
	}
	every := Schedule{Times: []string{"06:00"}} // every day, in UTC
	if got, want := every.Next(time.Date(2026, 11, 17, 7, 0, 0, 0, time.UTC)), time.Date(2026, 11, 18, 6, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("every day: next %s, want %s", got, want)
	}
	for name, bad := range map[string]Schedule{
		"no time":      {Days: []string{"mon"}},
		"a bad time":   {Times: []string{"25:00"}},
		"a bad day":    {Days: []string{"funday"}, Times: []string{"09:00"}},
		"a bad zone":   {Times: []string{"09:00"}, Zone: "Mars/Olympus"},
		"a time twice": {Times: []string{"09:00", "09:00"}},
	} {
		if err := bad.Check(); err == nil {
			t.Errorf("%s was taken: %+v", name, bad)
		}
	}
}
