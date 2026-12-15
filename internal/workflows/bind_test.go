// Tests for binding a session's input values and rows to a workflow.

package workflows

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// accountRows are two rows of the bank-account workflow; the second has
// no account number yet.
func accountRows() []map[string]string {
	return []map[string]string{
		{"supplier": "Acme", "bank": "First Bank", "branch": "Main Street", "account_number": "12345678", "amount": "25000"},
		{"supplier": "Globex", "bank": "First Bank", "branch": "Harbour", "account_number": "", "amount": "300"},
	}
}

// TestBindSealsSealedInputsAndCells binds values and rows to the
// bank-account workflow and expects a text input's default where no value
// is given, each sealed value turned into its reference, a reference of
// its own for each row's sealed cell, a blank sealed cell left blank, and
// the caller's rows unchanged.
func TestBindSealsSealedInputsAndCells(t *testing.T) {
	w, err := parseFile(t, "bank-account.yaml")
	if err != nil {
		t.Fatal(err)
	}
	rows := accountRows()
	b, err := w.Bind(map[string]string{"approver_pin": "4471"}, rows)
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	if want := map[string]string{"company": "Acme Ltd", "approver_pin": "⟪approver_pin⟫"}; !maps.Equal(b.Inputs, want) {
		t.Errorf("inputs %v, want %v", b.Inputs, want)
	}
	if len(b.Rows) != 2 || b.Rows[0]["account_number"] != "⟪account_number_1⟫" || b.Rows[0]["supplier"] != "Acme" ||
		b.Rows[1]["account_number"] != "" || b.Rows[1]["amount"] != "300" {
		t.Errorf("rows %v", b.Rows)
	}
	if want := map[string]string{"approver_pin": "4471", "account_number_1": "12345678"}; !maps.Equal(b.Sealed, want) {
		t.Errorf("sealed %v, want %v", b.Sealed, want)
	}
	if rows[0]["account_number"] != "12345678" {
		t.Errorf("the caller's row was changed: %v", rows[0])
	}
}

// TestBindTakesAGivenTextValue expects a value given for a text input to
// be bound in place of its default.
func TestBindTakesAGivenTextValue(t *testing.T) {
	w, err := parseFile(t, "bank-account.yaml")
	if err != nil {
		t.Fatal(err)
	}
	b, err := w.Bind(map[string]string{"company": "Globex Inc", "approver_pin": "4471"}, accountRows())
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	if b.Inputs["company"] != "Globex Inc" {
		t.Errorf("company %q", b.Inputs["company"])
	}
}

// TestBindRefusesWhatDoesNotFit gives values and rows that do not fit the
// workflow and expects one error that names every misfit.
func TestBindRefusesWhatDoesNotFit(t *testing.T) {
	w, err := parseFile(t, "bank-account.yaml")
	if err != nil {
		t.Fatal(err)
	}
	rows := accountRows()
	delete(rows[0], "bank")
	rows[1]["iban"] = "GB29NWBK60161331926819"
	_, err = w.Bind(map[string]string{"region": "EU", "accounts": "accounts.csv"}, rows)
	if err == nil {
		t.Fatal("bound values and rows that do not fit")
	}
	for _, want := range []string{
		`input "accounts" takes rows, not a value`,
		`unknown input "region"`,
		`no value for input "approver_pin"`,
		`row 1: no column "bank"`,
		`row 2: unknown column "iban"`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not say %q:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "GB29") {
		t.Errorf("the error holds a cell's value:\n%v", err)
	}
}

// TestBindRefusesReferences gives an input value, a sealed input's value,
// a plain cell and a sealed cell that each hold a reference, and expects
// each refused by its input, or its row and column, never by its value:
// the guard would put a sealed value or a secret in its place.
func TestBindRefusesReferences(t *testing.T) {
	w, err := parseFile(t, "bank-account.yaml")
	if err != nil {
		t.Fatal(err)
	}
	rows := accountRows()
	rows[0]["supplier"] = "⟪account_number_2⟫"
	rows[1]["account_number"] = "pay ⟪ebs-password⟫ now"
	_, err = w.Bind(map[string]string{"company": "Acme ⟪found_1⟫", "approver_pin": "⟪ebs-password⟫"}, rows)
	if err == nil {
		t.Fatal("bound values and rows holding references")
	}
	for _, want := range []string{
		`input "approver_pin" holds a reference`,
		`input "company" holds a reference`,
		`row 1: column "supplier" holds a reference`,
		`row 2: column "account_number" holds a reference`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not say %q:\n%v", want, err)
		}
	}
	if strings.ContainsAny(err.Error(), "⟪⟫") {
		t.Errorf("the error holds a value:\n%v", err)
	}
}

// formOnly is a workflow with no rows input.
const formOnly = `name: Fill one form
system: linux
steps:
  - id: supplier
    action: Type the supplier.
    set: {window: Finance, role: textbox, name: Supplier, value: Acme}
`

// TestBindMatchesRowsToTheRowsInput expects rows refused for a workflow
// with no rows input, and a workflow with one refused without rows.
func TestBindMatchesRowsToTheRowsInput(t *testing.T) {
	form, err := Parse([]byte(formOnly))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := form.Bind(nil, accountRows()); err == nil || !strings.Contains(err.Error(), "rows given, but the workflow has no rows input") {
		t.Errorf("rows for a workflow without a rows input: %v", err)
	}
	if _, err := form.Bind(nil, nil); err != nil {
		t.Errorf("no rows for a workflow without a rows input: %v", err)
	}
	accounts, err := parseFile(t, "bank-account.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.Bind(map[string]string{"approver_pin": "4471"}, nil); err == nil || !strings.Contains(err.Error(), `no rows for the rows input "accounts"`) {
		t.Errorf("no rows for a workflow with a rows input: %v", err)
	}
}

// TestAHeaderCellBecomesAColumnName checks that a rows file's header cell
// is named as the format takes a column (lower case, accents dropped,
// each run of other characters one _, none at either end), that a name
// it takes already is itself, and that header cells naming no column the
// format takes, two giving one name, one starting with a digit and one
// too long, are refused, naming them.
func TestAHeaderCellBecomesAColumnName(t *testing.T) {
	for cell, want := range map[string]string{"Name": "name", "E-mail Address": "e_mail_address", "  Account--No. ": "account_no",
		"account_number": "account_number", "***": "", "Café": "cafe", "Ünïcödé Straße": "unicode_stra_e", "Número de Teléfono": "numero_de_telefono"} {
		if got := ColumnName(cell); got != want {
			t.Errorf("ColumnName(%q) = %q, want %q", cell, got, want)
		}
		if got := ColumnName(want); want != "" && got != want {
			t.Errorf("ColumnName(%q) = %q, want it unchanged", want, got)
		}
	}
	if got, err := ColumnNames([]string{"Name", "E-mail", "Mobile"}); err != nil || !slices.Equal(got, []string{"name", "e_mail", "mobile"}) {
		t.Errorf("names %q, %v", got, err)
	}
	for name, c := range map[string]struct {
		header []string
		says   string
	}{
		"two alike":     {[]string{"Name", "name "}, `"Name" and "name "`},
		"none":          {[]string{"Name", "***"}, `"***"`},
		"a digit first": {[]string{"1st Line"}, `"1st Line"`},
		"too long":      {[]string{strings.Repeat("long ", 7)}, "at most 30"},
	} {
		if _, err := ColumnNames(c.header); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
