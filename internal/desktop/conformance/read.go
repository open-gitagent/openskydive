// The real-desktop checks of reading: read_table, and read_window's wait.

package conformance

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// tableRow matches row n of read_table's text holding the cells in order,
// each a face with its token: the row's number and any states, then each
// cell, its text in quotes, after whatever its line shows before it.
func tableRow(n int, cells ...string) *regexp.Regexp {
	var b strings.Builder
	fmt.Fprintf(&b, `(?m)^%d(?: \([^)\n]*\))?:`, n)
	for i, c := range cells {
		if i > 0 {
			b.WriteString(` \|`)
		}
		b.WriteString(` \[\d+\] [^|\n]*` + regexp.QuoteMeta(strconv.Quote(c)) + `[^|\n]*`)
	}
	return regexp.MustCompile(b.String() + `$`)
}

// ReadTable checks read_table on a window's table, "Ledger", of the columns
// "Invoice", "Supplier" and "Amount" and the rows INV-1 Acme 100.00, INV-2
// Globex 200.00 and INV-3 Initech 300.00. Read from one cell's token, it
// gives the column headers and every row's cells in order; a page of it
// gives only the rows asked for; and a cell's token from it is found again
// by an expect, which refuses a value the cell does not hold.
func ReadTable(t *testing.T, b desktop.Backend, pid int) {
	t.Helper()
	s := New(t, b)
	rows := []*regexp.Regexp{
		tableRow(1, "INV-1", "Acme", "100.00"),
		tableRow(2, "INV-2", "Globex", "200.00"),
		tableRow(3, "INV-3", "Initech", "300.00"),
	}
	read := s.Read(pid, `"Globex"`)
	a := s.OK("read_table", map[string]any{"element_token": s.Token(read, `"Globex"`)})
	t.Logf("read_table:\n%s", a.Text)
	var headers []string
	s.decode(a.Structured["headers"], &headers)
	if a.Structured["rows"] != float64(3) || a.Structured["columns"] != float64(3) || a.Structured["given"] != float64(3) ||
		!slices.Equal(headers, []string{"Invoice", "Supplier", "Amount"}) {
		t.Fatalf("read_table of the ledger: %v", a.Structured)
	}
	for i, row := range rows {
		if !row.MatchString(a.Text) {
			t.Fatalf("read_table of the ledger lacks row %d as %s", i+1, row)
		}
	}
	cell := s.Token(a.Text, `"INV-2"`)

	page := s.OK("read_table", map[string]any{"element_token": cell, "start_row": 2, "max_rows": 1})
	if page.Structured["start_row"] != float64(2) || page.Structured["given"] != float64(1) || page.Structured["more"] != float64(1) ||
		!rows[1].MatchString(page.Text) || strings.Contains(page.Text, "INV-1") || strings.Contains(page.Text, "INV-3") {
		t.Fatalf("the ledger's second row alone:\n%s\n%v", page.Text, page.Structured)
	}

	wrong := []any{map[string]any{"element_token": cell, "value": "INV-9"}}
	if a := s.Call("send_key", map[string]any{"pid": pid, "key": "end", "expect": wrong}); !refused(a) {
		t.Fatalf("an expect of a value the cell does not hold was not refused: %s", a.Text)
	}
	there := []any{map[string]any{"element_token": cell}}
	if a := s.OK("send_key", map[string]any{"pid": pid, "key": "end", "expect": there}); a.Structured["checked"] != float64(1) {
		t.Fatalf("an expect of the cell: %s %v", a.Text, a.Structured)
	}
}

// WaitFor checks read_window's wait on a window with a "Later" button whose
// press changes the text "not yet" to "done later" a moment after (a second
// or two): the wait for the old text to go, then for the new one to show,
// each met; and one for a text that never shows, an error with the whole
// window as it is at the end.
func WaitFor(t *testing.T, b desktop.Backend, pid int) {
	t.Helper()
	s := New(t, b)
	type waited struct {
		Seconds float64 `json:"seconds"`
		Met     bool    `json:"met"`
		Gone    bool    `json:"gone"`
	}
	waitOf := func(a Answer) waited {
		t.Helper()
		var w waited
		s.decode(a.Structured["waited"], &w)
		return w
	}
	read := s.Read(pid, `"not yet"`)
	s.OK("click_element", map[string]any{"element_token": s.Token(read, `button "Later"`)})
	gone := s.OK("read_window", map[string]any{"pid": pid, "query": "not yet", "wait": 20, "gone": true})
	if w := waitOf(gone); !w.Met || !w.Gone || w.Seconds < 0.5 {
		t.Fatalf("a wait for a text to go: %+v\n%s", w, gone.Text)
	}
	shown := s.OK("read_window", map[string]any{"pid": pid, "query": "done later", "wait": 20})
	if w := waitOf(shown); !w.Met || w.Gone || !strings.Contains(shown.Text, `"done later"`) {
		t.Fatalf("a wait for a text to show: %+v\n%s", w, shown.Text)
	}
	never := s.Call("read_window", map[string]any{"pid": pid, "query": "never shown", "wait": 1})
	if w := waitOf(never); !never.IsError || w.Met || !strings.Contains(never.Text, `button "Later"`) {
		t.Fatalf("a wait for what never shows: %+v\n%s", w, never.Text)
	}
}
