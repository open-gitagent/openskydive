// Tests for the bank workflow beside the app: that the workflow format
// takes it, and that its picks in popups are keyed so none needs the agent.

package main

import (
	"os"
	"slices"
	"testing"

	"github.com/open-gitagent/openskydive/internal/workflows"
)

// TestTheBankWorkflowParses checks that bank-account.yaml keeps every rule
// of the workflow format, with the rows input's columns as the row files
// have them and the account number sealed.
func TestTheBankWorkflowParses(t *testing.T) {
	text, err := os.ReadFile("bank-account.yaml")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse(text)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var rows *workflows.Input
	for i := range w.Inputs {
		if w.Inputs[i].Type == workflows.TypeRows {
			rows = &w.Inputs[i]
		}
	}
	want := []string{"country", "bank", "bank_number", "branch", "account_name", "account_number", "currency", "start_date"}
	if rows == nil || !slices.Equal(rows.Columns, want) || !slices.Equal(rows.SealedColumns, []string{"account_number"}) {
		t.Errorf("the rows input is %+v", rows)
	}
	if secrets := w.Secrets(); len(secrets) != 0 {
		t.Errorf("the workflow names secrets %v; it needs none", secrets)
	}
}

// TestEachPickInAPopupIsKeyed checks that every radio the workflow clicks
// is found within its popup's results table and keyed on its row's values,
// as a pick by its name alone matches every row's radio.
func TestEachPickInAPopupIsKeyed(t *testing.T) {
	text, err := os.ReadFile("bank-account.yaml")
	if err != nil {
		t.Fatal(err)
	}
	w, err := workflows.Parse(text)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	picks := 0
	var visit func(steps []workflows.Step)
	visit = func(steps []workflows.Step) {
		for _, s := range steps {
			switch {
			case s.ForEach != nil:
				visit(s.ForEach.Steps)
			case s.If != nil:
				visit(s.If.Then)
				visit(s.If.Else)
			case s.Click != nil && s.Click.Role == "radio":
				picks++
				if len(s.Click.In) != 2 || len(s.Click.Row) == 0 {
					t.Errorf("step %s picks a radio with in %v and row %v", s.ID, s.Click.In, s.Click.Row)
				}
			}
		}
	}
	visit(w.Steps)
	if picks != 10 {
		t.Errorf("%d picks in popups, want 10: country, bank, branch, currency and six GL segments", picks)
	}
}
