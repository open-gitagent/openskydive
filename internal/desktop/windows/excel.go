// Excel's automation, the parts that are not calls: the structs IDispatch
// takes, and a range's cells put in rows. Declared here, not in a _windows
// file, so their tests run anywhere.

package windows

// dispParams is DISPPARAMS: a call's arguments, last first, and the ids of
// those that are named, as a property put's value is.
type dispParams struct {
	Args      *variant
	NamedArgs *int32
	CArgs     uint32
	CNamed    uint32
}

// excepInfo is EXCEPINFO: what an app says of a call that failed with
// DISP_E_EXCEPTION, as Excel's "SaveAs method of Workbook class failed".
type excepInfo struct {
	Code        uint16
	_           uint16
	Source      *uint16
	Description *uint16
	HelpFile    *uint16
	HelpContext uint32
	_           uintptr
	DeferFill   uintptr
	SCode       int32
}

// gridRows puts a range's cells, given column after column as a
// SAFEARRAY holds a two-dimensional array (the first index changing
// fastest), in rows of cols cells each.
func gridRows(cells []string, rows, cols int) [][]string {
	out := make([][]string, rows)
	for r := range out {
		out[r] = make([]string, cols)
		for c := range cols {
			out[r][c] = cells[c*rows+r]
		}
	}
	return out
}
