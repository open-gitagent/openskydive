// The bank app's pages and routes, and the accounts it keeps in memory.
//
//	GET  {base}/              Manage Bank Accounts (?name=&number=&bank= searches)
//	GET  {base}/create        Create Bank Account
//	GET  {base}/lov/{list}    a list of values, JSON: by (a column), q, page, and bank (a branch's)
//	POST {base}/accounts      saves an account (JSON), refused without its required fields
//	GET  {base}/accounts      the accounts, JSON
//	POST {base}/reset         forgets the accounts

package main

import (
	_ "embed"
	"encoding/json"
	"html/template"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// pageSize is how many rows a popup's results grid shows a page.
const pageSize = 15

// account is one bank account as Create Bank Account saves it.
type account struct {
	Country      string   `json:"country"`
	Bank         string   `json:"bank"`
	BankNumber   string   `json:"bank_number"`
	Branch       string   `json:"branch"`
	BranchNumber string   `json:"branch_number"`
	LegalEntity  string   `json:"legal_entity"`
	Uses         []string `json:"uses"`
	Name         string   `json:"account_name"`
	Number       string   `json:"account_number"`
	Currency     string   `json:"currency"`
	IBAN         string   `json:"iban"`
	Type         string   `json:"account_type"`
	StartDate    string   `json:"start_date"`
	Description  string   `json:"description"`
	CashGL       string   `json:"cash_gl"`
	ClearingGL   string   `json:"cash_clearing_gl"`
	BusinessUnit string   `json:"business_unit"`
	ContactName  string   `json:"contact_name"`
	ContactPhone string   `json:"contact_phone"`
	ContactEmail string   `json:"contact_email"`
	Created      int      `json:"created"` // its number, from 1
}

// missing names the required fields an account lacks, as the train asks
// for them.
func (a account) missing() []string {
	var out []string
	for _, f := range []struct{ label, v string }{{"Country", a.Country}, {"Bank Name", a.Bank}, {"Branch Name", a.Branch},
		{"Account Name", a.Name}, {"Account Number", a.Number}, {"Currency", a.Currency}, {"Start Date", a.StartDate}} {
		if strings.TrimSpace(f.v) == "" {
			out = append(out, f.label)
		}
	}
	if len(a.Uses) == 0 {
		out = append(out, "Account Use")
	}
	return out
}

// app is the bank app's state: the accounts saved.
type app struct {
	mu       sync.Mutex
	accounts []account
}

// reset forgets the accounts.
func (a *app) reset() {
	a.mu.Lock()
	a.accounts = nil
	a.mu.Unlock()
}

// saved is the accounts saved, oldest first.
func (a *app) saved() []account {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]account{}, a.accounts...)
}

//go:embed create.html
var createPage []byte

//go:embed manage.html
var managePage string

var manageTmpl = template.Must(template.New("manage").Parse(managePage))

// handler serves the app under base, such as "/bank", given without a
// trailing slash.
func (a *app) handler(base string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+base+"/{$}", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var rows []account
		searched := q.Has("name") || q.Has("number") || q.Has("bank")
		for _, acc := range a.saved() {
			if match(q.Get("name"), acc.Name) && match(q.Get("number"), acc.Number) && match(q.Get("bank"), acc.Bank) {
				rows = append(rows, acc)
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = manageTmpl.Execute(w, map[string]any{"Base": base, "Rows": rows, "Searched": searched || q.Has("created"),
			"Name": q.Get("name"), "Number": q.Get("number"), "Bank": q.Get("bank"), "Created": q.Get("created")})
	})
	mux.HandleFunc("GET "+base+"/create", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(createPage)
	})
	mux.HandleFunc("GET "+base+"/lov/{list}", func(w http.ResponseWriter, r *http.Request) {
		l, ok := lists[r.PathValue("list")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query()
		page, _ := strconv.Atoi(q.Get("page"))
		writeJSON(w, http.StatusOK, l.search(q.Get("by"), q.Get("q"), q.Get("bank"), page))
	})
	mux.HandleFunc("GET "+base+"/accounts", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, a.saved())
	})
	mux.HandleFunc("POST "+base+"/accounts", func(w http.ResponseWriter, r *http.Request) {
		var acc account
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&acc); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		if m := acc.missing(); len(m) > 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "A value is required.", "missing": m})
			return
		}
		a.mu.Lock()
		acc.Created = len(a.accounts) + 1
		a.accounts = append(a.accounts, acc)
		a.mu.Unlock()
		writeJSON(w, http.StatusCreated, acc)
	})
	mux.HandleFunc("POST "+base+"/reset", func(w http.ResponseWriter, r *http.Request) {
		a.reset()
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
}

// writeJSON answers with v as JSON and the status given.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// match is the app's search: the value starts with the pattern, case and
// all, and a % in the pattern stands for any run of characters. So
// "United S" finds United States, "united s" finds nothing, and "%States"
// finds it by a part. An empty pattern finds everything.
func match(pattern, value string) bool {
	if pattern == "" {
		return true
	}
	parts := strings.Split(pattern, "%")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile("^" + strings.Join(parts, ".*")).MatchString(value)
}

// list is one list of values: its columns, the first the value a pick
// fills in, its rows, and the column a search narrows by a bank's number
// (a branch's bank; -1 for none).
type list struct {
	Title   string
	Columns []string
	Rows    [][]string
	bank    int
}

// results is one page of a list's search.
type results struct {
	Title   string     `json:"title"`
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
	Page    int        `json:"page"`  // from 0
	Total   int        `json:"total"` // rows found in all
	Size    int        `json:"size"`
}

// search finds the rows whose column named by starts with q (a bank's
// branches alone when the list is narrowed by bank), and gives the page
// asked for, the first when there is no such page.
func (l list) search(by, q, bank string, page int) results {
	col := 0
	for i, c := range l.Columns {
		if c == by {
			col = i
		}
	}
	var found [][]string
	for _, r := range l.Rows {
		if l.bank >= 0 && r[l.bank] != bank {
			continue
		}
		if match(q, r[col]) {
			found = append(found, r)
		}
	}
	out := results{Title: l.Title, Columns: l.Columns, Rows: [][]string{}, Total: len(found), Size: pageSize}
	if page < 0 || page*pageSize >= len(found) {
		page = 0
	}
	out.Page = page
	end := min(len(found), (page+1)*pageSize)
	if len(found) > 0 {
		out.Rows = found[page*pageSize : end]
	}
	return out
}
