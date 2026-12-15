// Tests for filling a step's values and judging an if's condition.

package workflows

import (
	"testing"
)

// values are what the tests' expressions read: the bank-account workflow's
// inputs bound, one row, and one captured value.
var values = Values{
	Inputs: map[string]string{"company": "Acme Ltd", "approver_pin": "⟪approver_pin⟫"},
	Row: map[string]string{
		"supplier": "Acme", "amount": "25000", "branch": "  ", "price": "1,250.00", "note": "a == b",
		"discount": "0", "active": " FALSE ", "paid": "False", "status": "falsely",
	},
	Captured: map[string]string{"sort_code": "20-00-00", "blank": ""},
}

// TestFillPutsValuesIn fills texts holding expressions and expects each
// expression replaced by the value it names, a comparison by true or
// false, and text around them kept.
func TestFillPutsValuesIn(t *testing.T) {
	cases := []struct{ text, want string }{
		{"Saved", "Saved"},
		{"${{ row.supplier }}", "Acme"},
		{"Saved ${{row.supplier}} for ${{ inputs.company }}.", "Saved Acme for Acme Ltd."},
		{"${{ captured.sort_code }}", "20-00-00"},
		{"${{ inputs.approver_pin }}", "⟪approver_pin⟫"},
		{"${{ row.amount > 10000 }}", "true"},
		{"${{ 'fixed' }}", "fixed"},
	}
	for _, c := range cases {
		got, err := values.Fill(c.text)
		if err != nil || got != c.want {
			t.Errorf("Fill(%q) = %q, %v; want %q", c.text, got, err, c.want)
		}
	}
}

// TestFillRefusesAValueItDoesNotHave expects an expression naming a value
// the runner does not hold, such as one a skipped step would have
// captured, refused rather than filled as blank: a blank window or name
// would match more than the step meant.
func TestFillRefusesAValueItDoesNotHave(t *testing.T) {
	if got, err := values.Fill("${{ captured.account_id }}"); err == nil || err.Error() != "captured.account_id has no value" {
		t.Errorf("Fill = %q, %v", got, err)
	}
	if _, err := (Values{Inputs: values.Inputs}).Fill("${{ row.supplier }}"); err == nil {
		t.Error("filled a row's value with no row")
	}
}

// TestHoldsJudgesConditions judges conditions, with and without ${{ }},
// and expects text compared as text, numbers as numbers where a side is a
// number, an order only between numbers, and a value alone true when it
// is not blank, and not the text "0" or "false" in any case; a text and
// true or false are equal when the text says that word, in any case.
func TestHoldsJudgesConditions(t *testing.T) {
	cases := []struct {
		when string
		want bool
	}{
		{"${{ inputs.company == 'Acme Ltd' }}", true},
		{`inputs.company != "Acme Ltd"`, false},
		{"${{ row.amount > 10000 }}", true},
		{"row.amount >= 25000", true},
		{"row.amount < 25000", false},
		{"row.amount <= 25000", true},
		{"row.amount == 25000.0", true},
		{"row.amount == '25000.0'", false},
		{"row.price > 1000", false},
		{"row.note == 'a == b'", true},
		{"row.supplier", true},
		{"row.branch", false},
		{"row.discount", false},
		{"row.active", false},
		{"${{ row.paid }}", false},
		{"row.status", true},
		{"row.amount", true},
		{"captured.blank", false},
		{"captured.blank == ''", true},
		{"true", true},
		{"false", false},
		{"null", false},
		{"row.active == false", true},
		{"row.paid == false", true},
		{"row.active == true", false},
		{"true != row.paid", true},
		{"row.status == false", false},
		{"captured.blank == false", false},
	}
	for _, c := range cases {
		got, err := values.Holds(c.when)
		if err != nil || got != c.want {
			t.Errorf("Holds(%q) = %v, %v; want %v", c.when, got, err, c.want)
		}
	}
	if _, err := values.Holds("${{ captured.account_id == '' }}"); err == nil {
		t.Error("judged a condition on a value the runner does not hold")
	}
}
