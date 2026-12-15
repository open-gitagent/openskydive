// Tests for Excel's automation that run anywhere: the structs IDispatch
// takes, and a range's cells put in rows.

package windows

import (
	"slices"
	"testing"
	"unsafe"
)

// TestExcelsStructsMatchTheWindowsHeaders checks DISPPARAMS and EXCEPINFO
// against 64-bit Windows.
func TestExcelsStructsMatchTheWindowsHeaders(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("the layouts are those of 64-bit Windows")
	}
	var dp dispParams
	var ei excepInfo
	for _, f := range []struct {
		name      string
		got, want uintptr
	}{
		{"DISPPARAMS size", unsafe.Sizeof(dp), 24},
		{"DISPPARAMS cArgs", unsafe.Offsetof(dp.CArgs), 16},
		{"DISPPARAMS cNamedArgs", unsafe.Offsetof(dp.CNamed), 20},
		{"EXCEPINFO size", unsafe.Sizeof(ei), 64},
		{"EXCEPINFO bstrDescription", unsafe.Offsetof(ei.Description), 16},
		{"EXCEPINFO dwHelpContext", unsafe.Offsetof(ei.HelpContext), 32},
		{"EXCEPINFO scode", unsafe.Offsetof(ei.SCode), 56},
	} {
		if f.got != f.want {
			t.Errorf("%s = %d, want %d", f.name, f.got, f.want)
		}
	}
}

// TestARangesCellsArePutInRows takes cells column after column, as a
// SAFEARRAY gives a range's, and puts them in rows.
func TestARangesCellsArePutInRows(t *testing.T) {
	got := gridRows([]string{"Invoice", "INV-1", "INV-2", "Amount", "10", "20"}, 3, 2)
	want := [][]string{{"Invoice", "Amount"}, {"INV-1", "10"}, {"INV-2", "20"}}
	if !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("rows %q, want %q", got, want)
	}
}
