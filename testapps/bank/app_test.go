// Tests for the bank app: its search, its lists and the accounts it saves.

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// TestMatch checks the app's search: the value's start, case and all,
// with % for any run.
func TestMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, value string
		want           bool
	}{
		{"", "United States", true},
		{"United S", "United States", true},
		{"united s", "United States", false},
		{"States", "United States", false},
		{"%States", "United States", true},
		{"United%es", "United States", true},
		{"XB National", "XB NATIONAL", false},
		{"XB%National", "XB Union National", true},
		{"XB%National", "XB National", true},
		{"0.1(", "0.1(x", true}, // a pattern's other characters are themselves
		{"0.1(", "011(x", false},
	} {
		if got := match(c.pattern, c.value); got != c.want {
			t.Errorf("match(%q, %q) = %v", c.pattern, c.value, got)
		}
	}
}

// get is the JSON at path of the app srv serves.
func get[T any](t *testing.T, srv *httptest.Server, path string) T {
	t.Helper()
	res, err := http.Get(srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var v T
	if err := json.NewDecoder(res.Body).Decode(&v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return v
}

// TestLists checks that the bank list holds near-duplicate names in pages
// of 15, searched by any column, and that a branch list is a bank's alone.
func TestLists(t *testing.T) {
	srv := httptest.NewServer((&app{}).handler("/bank"))
	defer srv.Close()
	xb := get[results](t, srv, "/bank/lov/bank?by=Bank+Name&q=XB")
	if xb.Total != 19 || len(xb.Rows) != pageSize || xb.Page != 0 || strings.Join(xb.Columns, ",") != "Bank Name,Bank Number,Country" {
		t.Fatalf("%+v", xb)
	}
	next := get[results](t, srv, "/bank/lov/bank?by=Bank+Name&q=XB&page=1")
	if len(next.Rows) != 4 || next.Page != 1 {
		t.Fatalf("page 2: %+v", next)
	}
	// a name search's first page shows two banks of the workflow's name
	// and country, another's first, and the row a file names past it on
	// the next page of a search by the name's start
	for _, q := range []string{"XB", "XB+National"} {
		first := get[results](t, srv, "/bank/lov/bank?by=Bank+Name&q="+q)
		var us []string
		for _, r := range first.Rows {
			if r[0] == "XB National" && r[2] == "United States" {
				us = append(us, r[1])
			}
		}
		if len(us) < 2 || us[0] == "021000021" || us[1] != "021000021" {
			t.Fatalf("%s: the first page's XB National in the United States: %v", q, us)
		}
	}
	if !strings.Contains(fmt.Sprint(next.Rows), "021000018") {
		t.Fatalf("page 2: %+v", next.Rows)
	}
	names := map[string]int{}
	for _, r := range append(xb.Rows, next.Rows...) {
		names[r[0]]++
	}
	if names["XB National"] < 5 || names["XB NATIONAL"] != 2 || names["XB Union National"] != 2 || names["XB Union"] != 1 {
		t.Fatalf("near-duplicates %v", names)
	}
	if got := get[results](t, srv, "/bank/lov/bank?by=Bank+Name&q=xb"); got.Total != 0 {
		t.Fatalf("a lower-case search found %d", got.Total)
	}
	if got := get[results](t, srv, "/bank/lov/bank?by=Bank+Number&q=021000021"); got.Total != 1 || got.Rows[0][0] != "XB National" || got.Rows[0][2] != "United States" {
		t.Fatalf("by number %+v", got)
	}
	if got := get[results](t, srv, "/bank/lov/country?by=Country&q=%25Kingdom"); got.Total != 1 || got.Rows[0][1] != "GB" {
		t.Fatalf("a part %+v", got)
	}
	branches := get[results](t, srv, "/bank/lov/branch?q=Main&bank=021000021")
	if branches.Total != 4 || branches.Rows[0][0] != "Main Branch" || branches.Rows[1][0] != "Main Street" {
		t.Fatalf("branches %+v", branches)
	}
	if got := get[results](t, srv, "/bank/lov/branch?q=Main"); got.Total != 0 {
		t.Fatalf("branches of no bank %+v", got)
	}
	if res, _ := http.Get(srv.URL + "/bank/lov/nothing"); res.StatusCode != 404 {
		t.Fatal(res.Status)
	}
}

// TestAccounts checks that an account is saved only with its required
// fields, listed on Manage Bank Accounts where a search finds it, and
// forgotten on reset.
func TestAccounts(t *testing.T) {
	a := &app{}
	srv := httptest.NewServer(a.handler("/bank"))
	defer srv.Close()
	post := func(body string) (int, map[string]any) {
		res, err := http.Post(srv.URL+"/bank/accounts", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var v map[string]any
		_ = json.NewDecoder(res.Body).Decode(&v)
		return res.StatusCode, v
	}
	if code, v := post(`{"country":"United States","bank":"XB National"}`); code != 400 || !strings.Contains(strings.Join(strs(v["missing"]), ","), "Branch Name,Account Name,Account Number,Currency,Start Date,Account Use") {
		t.Fatalf("%d %v", code, v)
	}
	full := `{"country":"United States","bank":"XB National","bank_number":"021000021","branch":"Main Street","uses":["Payables"],` +
		`"account_name":"Operating","account_number":"4410001","currency":"USD","start_date":"11/9/26","cash_gl":"01.1110.100.000.000.000"}`
	if code, v := post(full); code != 201 || v["created"] != float64(1) {
		t.Fatalf("%d %v", code, v)
	}
	page := func(q string) string {
		res, err := http.Get(srv.URL + "/bank/" + q)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	if p := page(""); !strings.Contains(p, "No search conducted.") || strings.Contains(p, "4410001") {
		t.Fatal("listed before a search")
	}
	if p := page("?created=Operating"); !strings.Contains(p, "Bank account Operating was created.") || !strings.Contains(p, "<td>4410001</td><td>XB National</td><td>021000021</td>") {
		t.Fatal(p)
	}
	if p := page("?" + url.Values{"bank": {"XB N"}}.Encode()); !strings.Contains(p, "<td>01.1110.100.000.000.000</td>") {
		t.Fatal("a search by bank found nothing")
	}
	if p := page("?bank=xb"); !strings.Contains(p, "No results found.") {
		t.Fatal("a lower-case search found the account")
	}
	if p := page("create"); !strings.Contains(p, "<title>Create Bank Account</title>") || !strings.Contains(p, "Search and Select: ") || !strings.Contains(p, "Step 1 of 5") {
		t.Fatal("the create page")
	}
	res, _ := http.Post(srv.URL+"/bank/reset", "", nil)
	if res.StatusCode != 204 || len(a.saved()) != 0 {
		t.Fatal("not reset")
	}
}

// strs is a JSON list of texts as strings.
func strs(v any) []string {
	var out []string
	l, _ := v.([]any)
	for _, x := range l {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}
