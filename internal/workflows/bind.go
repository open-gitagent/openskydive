// Binding a session's input values and rows to a workflow, sealed values
// turned into references.

package workflows

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
)

// Bound is a workflow's inputs and rows for one session, as the runner
// plays them.
type Bound struct {
	// Inputs are the inputs' values by name: the value given, or a text
	// input's default. A sealed input is its reference, "⟪approver_pin⟫".
	Inputs map[string]string
	// Rows are the rows in order, each a map of column to value. A sealed
	// cell is the reference ⟪column_n⟫, n the row's number from 1, so each
	// row's value has a reference of its own: "⟪account_number_2⟫".
	Rows []map[string]string
	// Sealed are the values the references stand for, by name. They are
	// for the guard alone, which puts them in only as the driver acts.
	Sealed map[string]string
}

// Bind binds a session's values and rows to the workflow. Each value must
// be for a text or sealed input, and each input without a default needs
// one. Rows are given exactly when the workflow has a rows input, each with
// its columns and no others. A blank sealed value stays blank: there is
// nothing to hide. The error names every misfit, never a value; values and
// rows are left as they were.
//
// No value or cell may hold a reference. The guard puts a sealed value in
// place of every reference it holds, so a plain cell "⟪account_number_2⟫"
// would type row 2's account number, and "⟪ebs-password⟫" a secret, into
// whatever field the cell goes in.
func (w *Workflow) Bind(values map[string]string, rows []map[string]string) (*Bound, error) {
	b := &Bound{Inputs: map[string]string{}, Sealed: map[string]string{}}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(values)) {
		switch in := w.input(name); {
		case in == nil:
			errs = append(errs, fmt.Errorf("unknown input %q", name))
		case in.Type == TypeRows:
			errs = append(errs, fmt.Errorf("input %q takes rows, not a value", name))
		case referenceRule.MatchString(values[name]):
			errs = append(errs, fmt.Errorf("input %q holds a reference", name))
		}
	}
	for _, in := range w.Inputs {
		value, given := values[in.Name]
		switch {
		case in.Type == TypeRows:
			continue
		case !given && in.Default != nil:
			value = *in.Default
		case !given:
			errs = append(errs, fmt.Errorf("no value for input %q", in.Name))
			continue
		}
		if in.Type == TypeSealed && value != "" {
			b.Sealed[in.Name] = value
			value = Reference(in.Name)
		}
		b.Inputs[in.Name] = value
	}
	switch in := w.RowsInput(); {
	case in == nil && len(rows) > 0:
		errs = append(errs, errors.New("rows given, but the workflow has no rows input"))
	case in != nil && len(rows) == 0:
		errs = append(errs, fmt.Errorf("no rows for the rows input %q", in.Name))
	case in != nil:
		for i, row := range rows {
			bound, err := bindRow(*in, i+1, row, b.Sealed)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			b.Rows = append(b.Rows, bound)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return b, nil
}

// bindRow binds row n of the rows input in: a copy of row, with each sealed
// cell that is not blank replaced by its reference and its value put in
// sealed.
func bindRow(in Input, n int, row map[string]string, sealed map[string]string) (map[string]string, error) {
	var errs []error
	for _, c := range in.Columns {
		if _, ok := row[c]; !ok {
			errs = append(errs, fmt.Errorf("row %d: no column %q", n, c))
		}
	}
	for _, c := range slices.Sorted(maps.Keys(row)) {
		switch {
		case !slices.Contains(in.Columns, c):
			errs = append(errs, fmt.Errorf("row %d: unknown column %q", n, c))
		case referenceRule.MatchString(row[c]):
			errs = append(errs, fmt.Errorf("row %d: column %q holds a reference", n, c))
		}
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	bound := maps.Clone(row)
	for _, c := range in.SealedColumns {
		if value := row[c]; value != "" {
			name := c + "_" + strconv.Itoa(n)
			sealed[name] = value
			bound[c] = Reference(name)
		}
	}
	return bound, nil
}
