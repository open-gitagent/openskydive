// Excel through its own automation (ADR 0018): a workbook found by the
// window that shows it, and its sheet read and changed through IDispatch,
// called by hand as UI Automation is, on a thread of its own.

package windows

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	sys "golang.org/x/sys/windows"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

var _ desktop.Workbooks = (*Backend)(nil)

var (
	oleacc = sys.NewLazySystemDLL("oleacc.dll")

	procAccessibleObjectFromWindow = oleacc.NewProc("AccessibleObjectFromWindow")
	procSafeArrayGetLBound         = oleaut32.NewProc("SafeArrayGetLBound")
	procSafeArrayGetUBound         = oleaut32.NewProc("SafeArrayGetUBound")
	procSafeArrayAccessData        = oleaut32.NewProc("SafeArrayAccessData")
	procSafeArrayUnaccessData      = oleaut32.NewProc("SafeArrayUnaccessData")

	// iidIDispatch is IDispatch's id, and iidNull the empty id
	// GetIDsOfNames and Invoke take.
	iidIDispatch = guid{0x00020400, 0, 0, [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	iidNull      guid
)

const (
	// objidNativeOM asks AccessibleObjectFromWindow for the app's own
	// object model behind a window: Excel's Window object.
	objidNativeOM = 0xfffffff0
	// The IDispatch methods' vtable slots.
	slotGetIDsOfNames = 5
	slotDispInvoke    = 6
	// What Invoke does: a method, a property read (with or without
	// arguments, as Cells(2, 3)), or a property set, whose value is named
	// DISPID_PROPERTYPUT.
	dispatchMethod    = 1
	dispatchGet       = 3
	dispatchPut       = 4
	dispidPropertyPut = -3
	// en-US, the locale Excel's Formula is always written in.
	lcidEnUS = 0x0409
	// VARIANT types beyond those UI Automation gives.
	vtDispatch = 9
	vtVariant  = 12
	vtArray    = 0x2000
	// The HRESULTs of a call Excel threw out, and of one it rejected
	// while busy, as while a person edits a cell or a dialog is open.
	hrException    = 0x80020009
	hrCallRejected = 0x80010001
	hrRetryLater   = 0x8001010a
	// Excel's words: a list object's source that is a query, and a
	// calculation running.
	xlSrcQuery     = 3
	xlCalculating  = 1
	excelMainClass = "XLMAIN"
	// rejectedFor is how long a call Excel rejects while busy is tried
	// again before it fails.
	rejectedFor = time.Second
)

// excelThread is the thread every Excel call runs on, started the first
// time a workbook is asked for, so a computer that never uses Excel never
// starts it.
var excelThread = sync.OnceValues(func() (*worker, error) {
	queued := make(chan struct{}, 1)
	w := &worker{api: "Excel", wake: func() {
		select {
		case queued <- struct{}{}:
		default: // already told
		}
	}}
	ready := make(chan error, 1)
	go func() {
		runtime.LockOSThread() // never unlocked: the apartment lives on this thread
		if err := sys.CoInitializeEx(0, sys.COINIT_MULTITHREADED); err != nil && !errors.Is(err, syscall.Errno(hrFalse)) {
			ready <- fmt.Errorf("start COM for Excel: %w", err)
			return
		}
		ready <- nil
		for range queued {
			w.drain()
		}
	}()
	if err := <-ready; err != nil {
		return nil, err
	}
	return w, nil
})

// onExcel runs f on Excel's thread, unless ctx ends or the action limit
// passes first.
func onExcel[T any](ctx context.Context, what string, f func() (T, error)) (T, error) {
	w, err := excelThread()
	if err != nil {
		var zero T
		return zero, err
	}
	return call(ctx, w, what, actionLimit, f, nil)
}

// Spreadsheet reports whether a window is Excel's: a workbook's, or
// another of its own, as its Save As dialog.
func (b *Backend) Spreadsheet(w desktop.Window) bool {
	return strings.EqualFold(w.App, "excel") || className(sys.HWND(w.ID)) == excelMainClass
}

// BookIn reads the workbook an Excel window shows, and its sheet in
// front.
func (b *Backend) BookIn(ctx context.Context, w desktop.Window) (desktop.Book, error) {
	h := sys.HWND(w.ID)
	if className(h) != excelMainClass {
		return desktop.Book{}, errors.New("the window shows no workbook")
	}
	return onExcel(ctx, "reading a workbook", func() (desktop.Book, error) {
		wb, err := bookOf(h)
		if err != nil {
			return desktop.Book{}, err
		}
		defer wb.release()
		return readBook(wb, "")
	})
}

// ReadBook reads a workbook open in Excel and one of its sheets.
func (b *Backend) ReadBook(ctx context.Context, name, sheet string) (desktop.Book, error) {
	return onExcel(ctx, "reading a workbook", func() (desktop.Book, error) {
		wb, err := findBook(name)
		if err != nil {
			return desktop.Book{}, err
		}
		defer wb.release()
		return readBook(wb, sheet)
	})
}

// InsertRow inserts a blank sheet row at index at and sets its cells. In
// a table, Excel's own ListRows.Add puts the row in the table, as
// Ctrl+Shift+= does; in a plain range the sheet's whole row is inserted,
// and a row after the last needs none.
func (b *Backend) InsertRow(ctx context.Context, name, sheet string, at int, cells map[int]string) error {
	_, err := onExcel(ctx, "inserting a sheet row", func() (struct{}, error) {
		return struct{}{}, inSheet(name, sheet, func(ws com, t table) error {
			switch {
			case !t.list.isNil() && at < t.rows:
				if err := dispObjDo(t.list, "ListRows", "Add", variantInt(at+1)); err != nil {
					return err
				}
			case !t.list.isNil():
				if err := dispObjDo(t.list, "ListRows", "Add"); err != nil {
					return err
				}
			case at < t.rows:
				rows, err := dispObj(ws, "Rows")
				if err != nil {
					return err
				}
				defer rows.release()
				row, err := dispObj(rows, "Item", variantInt(t.row+1+at))
				if err != nil {
					return err
				}
				defer row.release()
				if err := dispDo(row, "Insert"); err != nil {
					return err
				}
			}
			return setCells(ws, t, at, cells)
		})
	})
	return err
}

// SetCells sets cells of the sheet row at index row.
func (b *Backend) SetCells(ctx context.Context, name, sheet string, row int, cells map[int]string) error {
	_, err := onExcel(ctx, "setting cells", func() (struct{}, error) {
		return struct{}{}, inSheet(name, sheet, func(ws com, t table) error { return setCells(ws, t, row, cells) })
	})
	return err
}

// SaveBook saves a workbook where it is, or as path. A save as keeps the
// workbook's kind of file and never replaces a file, so Excel asks no
// question no one would answer, and no file is lost to a path mistyped.
func (b *Backend) SaveBook(ctx context.Context, name, path string) error {
	_, err := onExcel(ctx, "saving a workbook", func() (struct{}, error) {
		wb, err := findBook(name)
		if err != nil {
			return struct{}{}, err
		}
		defer wb.release()
		if path == "" {
			if ro, err := dispBool(wb, "ReadOnly"); err != nil || ro {
				return struct{}{}, errors.Join(err, errors.New("the workbook is open read-only: save it as another path"))
			}
			return struct{}{}, dispDo(wb, "Save")
		}
		own, err := dispString(wb, "Name")
		if err != nil {
			return struct{}{}, err
		}
		switch _, statErr := os.Stat(path); {
		case !filepath.IsAbs(path):
			return struct{}{}, fmt.Errorf("save as %q: give the whole path, as C:\\work\\copy%s", path, filepath.Ext(own))
		case !strings.EqualFold(filepath.Ext(path), filepath.Ext(own)):
			return struct{}{}, fmt.Errorf("save as %q: a copy keeps the workbook's kind, a %s file", path, filepath.Ext(own))
		case statErr == nil:
			return struct{}{}, fmt.Errorf("save as %q: a file is there already, and a save never replaces one", path)
		}
		p, err := variantString(path)
		if err != nil {
			return struct{}{}, err
		}
		return struct{}{}, dispDo(wb, "SaveAs", p)
	})
	return err
}

// table is where a sheet's table is: its first list object's, else the
// range the sheet uses, the header row first. row and col are its top
// left cell's, from 1; rows counts the sheet rows below the header. list
// is the list object, nil for a plain range; the caller releases it.
type table struct {
	row, col, rows, cols int
	list                 com
	cells                [][]string
}

// inSheet finds the workbook and sheet, reads where its table is, and
// gives both to f.
func inSheet(name, sheet string, f func(ws com, t table) error) error {
	wb, err := findBook(name)
	if err != nil {
		return err
	}
	defer wb.release()
	ws, err := sheetOf(wb, sheet)
	if err != nil {
		return err
	}
	defer ws.release()
	t, err := tableOf(ws)
	if err != nil {
		return err
	}
	defer t.list.release()
	return f(ws, t)
}

// setCells sets cells of the sheet row at index row of t, each through
// its Formula, which Excel reads as a person's typing, in en-US. A value
// Excel would read as a formula is refused before any cell is set.
func setCells(ws com, t table, row int, cells map[int]string) error {
	for c, v := range cells {
		if desktop.Formula(v) {
			return fmt.Errorf("a cell takes a value, never a formula: %q", v)
		}
		if c >= t.cols {
			return fmt.Errorf("the table has %d columns, not %d", t.cols, c+1)
		}
	}
	for c, v := range cells {
		cell, err := dispObj(ws, "Cells", variantInt(t.row+1+row), variantInt(t.col+c))
		if err != nil {
			return err
		}
		value, err := variantString(v)
		if err == nil {
			err = dispPut(cell, "Formula", value)
		}
		cell.release()
		if err != nil {
			return fmt.Errorf("set the cell of row %d, column %d: %w", row+1, c+1, err)
		}
	}
	return nil
}

// readBook reads a workbook's state and a sheet's table.
func readBook(wb com, sheet string) (desktop.Book, error) {
	var b desktop.Book
	var err error
	if b.Name, err = dispString(wb, "Name"); err != nil {
		return b, err
	}
	if b.Path, err = dispString(wb, "FullName"); err != nil {
		return b, err
	}
	if !strings.ContainsAny(b.Path, `\/`) {
		b.Path = "" // a workbook never saved has its name as its full name
	}
	if b.Saved, err = dispBool(wb, "Saved"); err != nil {
		return b, err
	}
	ws, err := sheetOf(wb, sheet)
	if err != nil {
		return b, err
	}
	defer ws.release()
	if b.Sheet.Name, err = dispString(ws, "Name"); err != nil {
		return b, err
	}
	t, err := tableOf(ws)
	if err != nil {
		return b, err
	}
	defer t.list.release()
	if len(t.cells) > 0 {
		b.Sheet.Headers, b.Sheet.Rows = t.cells[0], t.cells[1:]
	}
	if b.Busy, err = busy(wb, ws); err != nil {
		return b, err
	}
	return b, nil
}

// busy reports whether a workbook is still loading: a query of the
// sheet's refreshing, in a list object or on its own, or Excel
// calculating.
func busy(wb, ws com) (bool, error) {
	app, err := dispObj(wb, "Application")
	if err != nil {
		return false, err
	}
	state, err := dispInt(app, "CalculationState")
	app.release()
	if err != nil || state == xlCalculating {
		return true, err
	}
	refreshing := func(holder com, list, kind string) (bool, error) {
		all, err := dispObj(holder, list)
		if err != nil {
			return false, err
		}
		defer all.release()
		n, err := dispInt(all, "Count")
		if err != nil {
			return false, err
		}
		for i := 1; i <= n; i++ {
			it, err := dispObj(all, "Item", variantInt(i))
			if err != nil {
				return false, err
			}
			q := it
			if kind == "list" {
				src, err := dispInt(it, "SourceType")
				if err != nil || src != xlSrcQuery {
					it.release()
					if err != nil {
						return false, err
					}
					continue
				}
				q, err = dispObj(it, "QueryTable")
				it.release()
				if err != nil {
					return false, err
				}
			}
			on, err := dispBool(q, "Refreshing")
			q.release()
			if err != nil || on {
				return true, err
			}
		}
		return false, nil
	}
	if on, err := refreshing(ws, "ListObjects", "list"); err != nil || on {
		return true, err
	}
	return refreshing(ws, "QueryTables", "query")
}

// tableOf finds where a sheet's table is and reads its cells as typed.
func tableOf(ws com) (table, error) {
	var t table
	lists, err := dispObj(ws, "ListObjects")
	if err != nil {
		return t, err
	}
	n, err := dispInt(lists, "Count")
	if err == nil && n > 0 {
		t.list, err = dispObj(lists, "Item", variantInt(1))
	}
	lists.release()
	if err != nil {
		return t, err
	}
	var rng com
	if t.list.isNil() {
		rng, err = dispObj(ws, "UsedRange")
	} else {
		rng, err = dispObj(t.list, "Range")
	}
	if err != nil {
		t.list.release()
		return table{}, err
	}
	defer rng.release()
	if t.row, err = dispInt(rng, "Row"); err == nil {
		t.col, err = dispInt(rng, "Column")
	}
	if err != nil {
		t.list.release()
		return table{}, err
	}
	v, err := dispInvoke(rng, dispatchGet, "Formula")
	if err != nil {
		t.list.release()
		return table{}, err
	}
	defer v.clear()
	rows, cols, cells, err := arrayCells(&v)
	if err != nil {
		t.list.release()
		return table{}, err
	}
	t.cells, t.rows, t.cols = gridRows(cells, rows, cols), rows-1, cols
	if !t.list.isNil() {
		// A table with no rows still spans one blank row, where a person
		// types its first.
		listRows, err := dispObj(t.list, "ListRows")
		if err == nil {
			t.rows, err = dispInt(listRows, "Count")
			listRows.release()
		}
		if err != nil {
			t.list.release()
			return table{}, err
		}
		t.cells = t.cells[:min(len(t.cells), 1+t.rows)]
	}
	return t, nil
}

// findBook finds the workbook open in Excel whose name is name, as
// SameBook matches it, among Excel's windows: Excel gives each workbook a
// window of its own, and more than one Excel may run.
func findBook(name string) (com, error) {
	hs, err := enumWindows()
	if err != nil {
		return com{}, err
	}
	var found com
	var others []string
	for _, h := range hs {
		if className(h) != excelMainClass {
			continue
		}
		wb, err := bookOf(h)
		if err != nil {
			continue // Excel's start screen, or a window showing no workbook
		}
		n, err := dispString(wb, "Name")
		switch {
		case err != nil:
			wb.release()
		case desktop.SameBook(n, name) && found.isNil():
			found = wb
		case desktop.SameBook(n, name):
			wb.release()
			found.release()
			return com{}, fmt.Errorf("two workbooks named %s are open in Excel", n)
		default:
			others = append(others, n)
			wb.release()
		}
	}
	if found.isNil() {
		if len(others) == 0 {
			return com{}, fmt.Errorf("no workbook %q is open in Excel, and Excel shows none", name)
		}
		return com{}, fmt.Errorf("no workbook %q is open in Excel; open are %s", name, strings.Join(others, ", "))
	}
	return found, nil
}

// bookOf is the workbook an Excel window shows: the object model behind
// its workbook pane (XLDESK, then EXCEL7) is Excel's Window, whose Parent
// is the workbook.
func bookOf(h sys.HWND) (com, error) {
	pane := sys.HWND(0)
	if desk := childOfClass(h, "XLDESK"); desk != 0 {
		pane = childOfClass(desk, "EXCEL7")
	}
	if pane == 0 {
		return com{}, errors.New("the Excel window shows no workbook")
	}
	var win com
	r, _, _ := procAccessibleObjectFromWindow.Call(uintptr(pane), objidNativeOM, uintptr(unsafe.Pointer(&iidIDispatch)), uintptr(unsafe.Pointer(&win.p)))
	if failed(uint32(r)) || win.isNil() {
		return com{}, fmt.Errorf("reach the workbook behind window %d: HRESULT %#x", h, uint32(r))
	}
	defer win.release()
	return dispObj(win, "Parent")
}

// childOfClass is a window's first child window of a class, or 0.
func childOfClass(h sys.HWND, class string) sys.HWND {
	c, err := sys.UTF16PtrFromString(class)
	if err != nil {
		return 0
	}
	r, _, _ := procFindWindowExW.Call(uintptr(h), 0, uintptr(unsafe.Pointer(c)), 0)
	return sys.HWND(r)
}

// sheetOf is a workbook's sheet named name, or the one in front when "".
func sheetOf(wb com, name string) (com, error) {
	if name == "" {
		return dispObj(wb, "ActiveSheet")
	}
	sheets, err := dispObj(wb, "Worksheets")
	if err != nil {
		return com{}, err
	}
	defer sheets.release()
	n, err := variantString(name)
	if err != nil {
		return com{}, err
	}
	ws, err := dispObj(sheets, "Item", n)
	if err != nil {
		return com{}, fmt.Errorf("no sheet %q: %w", name, err)
	}
	return ws, nil
}

// arrayCells reads a range's value: a two-dimensional SAFEARRAY of
// VARIANTs, its cells column after column, or one VARIANT for a range of
// one cell.
func arrayCells(v *variant) (rows, cols int, cells []string, err error) {
	if v.VT != vtArray|vtVariant {
		return 1, 1, []string{variantText(v)}, nil
	}
	psa := *(*unsafe.Pointer)(unsafe.Pointer(&v.Val[0]))
	var size [2]int
	for dim := range 2 {
		var lo, hi int32
		r1, _, _ := procSafeArrayGetLBound.Call(uintptr(psa), uintptr(dim+1), uintptr(unsafe.Pointer(&lo)))
		r2, _, _ := procSafeArrayGetUBound.Call(uintptr(psa), uintptr(dim+1), uintptr(unsafe.Pointer(&hi)))
		if failed(uint32(r1)) || failed(uint32(r2)) {
			return 0, 0, nil, fmt.Errorf("read a range's bounds: HRESULT %#x", uint32(max(r1, r2)))
		}
		size[dim] = int(hi - lo + 1)
	}
	var data unsafe.Pointer
	if r, _, _ := procSafeArrayAccessData.Call(uintptr(psa), uintptr(unsafe.Pointer(&data))); failed(uint32(r)) {
		return 0, 0, nil, fmt.Errorf("read a range's cells: HRESULT %#x", uint32(r))
	}
	defer procSafeArrayUnaccessData.Call(uintptr(psa))
	elems := unsafe.Slice((*variant)(data), size[0]*size[1])
	cells = make([]string, len(elems))
	for i := range elems {
		cells[i] = variantText(&elems[i])
	}
	return size[0], size[1], cells, nil
}

// variantText is a cell's VARIANT as text: a number as Go writes it
// shortest, a yes or no as Excel's TRUE and FALSE.
func variantText(v *variant) string {
	switch v.VT {
	case vtBSTR:
		return v.string()
	case vtR8:
		f, _ := v.float64()
		return strconv.FormatFloat(f, 'f', -1, 64)
	case vtI4:
		n, _ := v.int32()
		return strconv.Itoa(int(n))
	case vtBool:
		return strings.ToUpper(strconv.FormatBool(v.boolean()))
	}
	return ""
}

// variantInt is a VT_I4 holding n.
func variantInt(n int) variant {
	v := variant{VT: vtI4}
	v.Val[0] = uint64(uint32(int32(n)))
	return v
}

// variantString is a VT_BSTR holding s; Invoke's caller clears it.
func variantString(s string) (variant, error) {
	b, err := newBSTR(s)
	if err != nil {
		return variant{}, err
	}
	v := variant{VT: vtBSTR}
	*(*unsafe.Pointer)(unsafe.Pointer(&v.Val[0])) = b.p
	return v, nil
}

// dispInvoke calls the member name of an IDispatch with args, in order,
// and gives its result, which the caller clears. The args are cleared
// here. A call Excel rejects while busy is tried again for rejectedFor.
func dispInvoke(o com, flags uint16, name string, args ...variant) (variant, error) {
	defer func() {
		for i := range args {
			args[i].clear()
		}
	}()
	n, err := sys.UTF16PtrFromString(name)
	if err != nil {
		return variant{}, err
	}
	var id int32
	r, _, _ := syscall.SyscallN(o.fn(slotGetIDsOfNames), uintptr(o.p), uintptr(unsafe.Pointer(&iidNull)),
		uintptr(unsafe.Pointer(&n)), 1, lcidEnUS, uintptr(unsafe.Pointer(&id)))
	if failed(uint32(r)) {
		return variant{}, fmt.Errorf("excel has no %s here: HRESULT %#x", name, uint32(r))
	}
	last := make([]variant, len(args)) // Invoke takes its arguments last first
	for i, a := range args {
		last[len(args)-1-i] = a
	}
	dp := &dispParams{CArgs: uint32(len(last))}
	if len(last) > 0 {
		dp.Args = &last[0]
	}
	if flags == dispatchPut {
		named := int32(dispidPropertyPut)
		dp.NamedArgs, dp.CNamed = &named, 1
	}
	until := time.Now().Add(rejectedFor)
	for {
		var res variant
		var ei excepInfo
		var argErr uint32
		r, _, _ := syscall.SyscallN(o.fn(slotDispInvoke), uintptr(o.p), uintptr(uint32(id)), uintptr(unsafe.Pointer(&iidNull)), lcidEnUS,
			uintptr(flags), uintptr(unsafe.Pointer(dp)), uintptr(unsafe.Pointer(&res)), uintptr(unsafe.Pointer(&ei)), uintptr(unsafe.Pointer(&argErr)))
		hr := uint32(r)
		switch {
		case !failed(hr):
			return res, nil
		case (hr == hrCallRejected || hr == hrRetryLater) && time.Now().Before(until):
			time.Sleep(100 * time.Millisecond)
			continue
		case hr == hrCallRejected || hr == hrRetryLater:
			return variant{}, fmt.Errorf("%s: Excel is busy, as while a cell is edited or a dialog is open", name)
		case hr == hrException:
			return variant{}, fmt.Errorf("%s: %s", name, exception(&ei))
		}
		return variant{}, fmt.Errorf("%s: HRESULT %#x", name, hr)
	}
}

// exception is what Excel said of a call it threw out, the strings it
// gave freed.
func exception(ei *excepInfo) string {
	takeBSTR(unsafe.Pointer(ei.Source))
	takeBSTR(unsafe.Pointer(ei.HelpFile))
	if text := strings.TrimSpace(takeBSTR(unsafe.Pointer(ei.Description))); text != "" {
		return text
	}
	return fmt.Sprintf("Excel failed it (%#x)", uint32(ei.SCode))
}

// dispObj reads a property, or calls a method, that gives an object; the
// caller releases it.
func dispObj(o com, name string, args ...variant) (com, error) {
	v, err := dispInvoke(o, dispatchGet, name, args...)
	if err != nil {
		return com{}, err
	}
	if v.VT != vtDispatch {
		v.clear()
		return com{}, fmt.Errorf("%s gave no object", name)
	}
	return com{*(*unsafe.Pointer)(unsafe.Pointer(&v.Val[0]))}, nil
}

// dispObjDo calls method of an object's property, as ListRows.Add.
func dispObjDo(o com, property, method string, args ...variant) error {
	p, err := dispObj(o, property)
	if err != nil {
		for i := range args {
			args[i].clear()
		}
		return err
	}
	defer p.release()
	return dispDo(p, method, args...)
}

// dispDo calls a method, and lets go of what it gives.
func dispDo(o com, name string, args ...variant) error {
	v, err := dispInvoke(o, dispatchMethod, name, args...)
	v.clear()
	return err
}

// dispPut sets a property.
func dispPut(o com, name string, value variant) error {
	v, err := dispInvoke(o, dispatchPut, name, value)
	v.clear()
	return err
}

// dispString reads a property that is text.
func dispString(o com, name string) (string, error) {
	v, err := dispInvoke(o, dispatchGet, name)
	defer v.clear()
	return v.string(), err
}

// dispInt reads a property that is a whole number.
func dispInt(o com, name string) (int, error) {
	v, err := dispInvoke(o, dispatchGet, name)
	defer v.clear()
	if err != nil {
		return 0, err
	}
	if n, ok := v.int32(); ok {
		return int(n), nil
	}
	if f, ok := v.float64(); ok {
		return int(f), nil
	}
	return 0, fmt.Errorf("%s is no number (VARIANT type %d)", name, v.VT)
}

// dispBool reads a property that is yes or no.
func dispBool(o com, name string) (bool, error) {
	v, err := dispInvoke(o, dispatchGet, name)
	defer v.clear()
	return v.boolean(), err
}
