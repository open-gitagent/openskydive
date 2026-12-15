// Tests that the structs passed to Windows are laid out as Windows lays
// them out.

package windows

import (
	"testing"
	"unsafe"
)

// TestLayoutsMatchTheWindowsHeaders checks every struct passed to Windows
// against the sizes and offsets of 64-bit Windows. x64 and ARM64 agree, and
// so does any 64-bit Go target these tests run on, as the fields have fixed
// sizes.
func TestLayoutsMatchTheWindowsHeaders(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		t.Skip("the layouts are those of 64-bit Windows")
	}
	type field struct {
		name      string
		got, want uintptr
	}
	var wc wndClassEx
	var ps paintStruct
	var ki keyboardInput
	var mi mouseInput
	var bi bitmapInfo
	var se shellExecuteInfo
	var v variant
	var ci accessibleContextInfo
	var ti accessibleTableInfo
	var tc accessibleTableCellInfo
	for _, f := range []field{
		{"WNDCLASSEXW size", unsafe.Sizeof(wc), 80},
		{"WNDCLASSEXW lpfnWndProc", unsafe.Offsetof(wc.WndProc), 8},
		{"WNDCLASSEXW hInstance", unsafe.Offsetof(wc.Instance), 24},
		{"WNDCLASSEXW lpszClassName", unsafe.Offsetof(wc.ClassName), 64},
		{"PAINTSTRUCT size", unsafe.Sizeof(ps), 72},
		{"PAINTSTRUCT rcPaint", unsafe.Offsetof(ps.Paint), 12},
		{"INPUT size", unsafe.Sizeof(ki), 40},
		{"KEYBDINPUT wVk", unsafe.Offsetof(ki.Vk), 8},
		{"KEYBDINPUT wScan", unsafe.Offsetof(ki.Scan), 10},
		{"KEYBDINPUT dwFlags", unsafe.Offsetof(ki.Flags), 12},
		{"KEYBDINPUT time", unsafe.Offsetof(ki.Time), 16},
		{"KEYBDINPUT dwExtraInfo", unsafe.Offsetof(ki.ExtraInfo), 24},
		{"INPUT(mouse) size", unsafe.Sizeof(mi), 40},
		{"MOUSEINPUT dx", unsafe.Offsetof(mi.Dx), 8},
		{"MOUSEINPUT dy", unsafe.Offsetof(mi.Dy), 12},
		{"MOUSEINPUT mouseData", unsafe.Offsetof(mi.MouseData), 16},
		{"MOUSEINPUT dwFlags", unsafe.Offsetof(mi.Flags), 20},
		{"MOUSEINPUT time", unsafe.Offsetof(mi.Time), 24},
		{"MOUSEINPUT dwExtraInfo", unsafe.Offsetof(mi.ExtraInfo), 32},
		{"MSG size", unsafe.Sizeof(msg{}), 48},
		{"MSG message", unsafe.Offsetof(msg{}.Message), 8},
		{"MSG wParam", unsafe.Offsetof(msg{}.WParam), 16},
		{"MSG lParam", unsafe.Offsetof(msg{}.LParam), 24},
		{"MSG time", unsafe.Offsetof(msg{}.Time), 32},
		{"MSG pt", unsafe.Offsetof(msg{}.Pt), 36},
		{"MSG lPrivate", unsafe.Offsetof(msg{}.LPrivate), 44},
		{"RECT size", unsafe.Sizeof(rect{}), 16},
		{"POINT size", unsafe.Sizeof(point{}), 8},
		{"BITMAPINFO size", unsafe.Sizeof(bi), 44},
		{"BITMAPINFOHEADER biCompression", unsafe.Offsetof(bi.Compression), 16},
		{"BITMAPINFOHEADER biClrImportant", unsafe.Offsetof(bi.ClrImportant), 36},
		{"SHELLEXECUTEINFOW size", unsafe.Sizeof(se), 112},
		{"SHELLEXECUTEINFOW hwnd", unsafe.Offsetof(se.Hwnd), 8},
		{"SHELLEXECUTEINFOW lpFile", unsafe.Offsetof(se.File), 24},
		{"SHELLEXECUTEINFOW nShow", unsafe.Offsetof(se.Show), 48},
		{"SHELLEXECUTEINFOW hInstApp", unsafe.Offsetof(se.InstApp), 56},
		{"SHELLEXECUTEINFOW dwHotKey", unsafe.Offsetof(se.HotKey), 88},
		{"SHELLEXECUTEINFOW hIcon", unsafe.Offsetof(se.IconOrMonitor), 96},
		{"SHELLEXECUTEINFOW hProcess", unsafe.Offsetof(se.Process), 104},
		{"VARIANT size", unsafe.Sizeof(v), 24},
		{"VARIANT value", unsafe.Offsetof(v.Val), 8},
		{"GUID size", unsafe.Sizeof(guid{}), 16},
		{"AccessibleContextInfo size", unsafe.Sizeof(ci), 6188},
		{"AccessibleContextInfo description", unsafe.Offsetof(ci.Description), 2048},
		{"AccessibleContextInfo role", unsafe.Offsetof(ci.Role), 4096},
		{"AccessibleContextInfo role_en_US", unsafe.Offsetof(ci.RoleEnUS), 4608},
		{"AccessibleContextInfo states", unsafe.Offsetof(ci.States), 5120},
		{"AccessibleContextInfo states_en_US", unsafe.Offsetof(ci.StatesEnUS), 5632},
		{"AccessibleContextInfo indexInParent", unsafe.Offsetof(ci.IndexInParent), 6144},
		{"AccessibleContextInfo childrenCount", unsafe.Offsetof(ci.ChildrenCount), 6148},
		{"AccessibleContextInfo x", unsafe.Offsetof(ci.X), 6152},
		{"AccessibleContextInfo height", unsafe.Offsetof(ci.Height), 6164},
		{"AccessibleContextInfo accessibleComponent", unsafe.Offsetof(ci.AccessibleComponent), 6168},
		{"AccessibleContextInfo accessibleText", unsafe.Offsetof(ci.AccessibleText), 6180},
		{"AccessibleContextInfo accessibleInterfaces", unsafe.Offsetof(ci.AccessibleInterfaces), 6184},
		{"AccessibleTextInfo size", unsafe.Sizeof(accessibleTextInfo{}), 12},
		{"AccessibleTableInfo size", unsafe.Sizeof(ti), 40},
		{"AccessibleTableInfo rowCount", unsafe.Offsetof(ti.RowCount), 16},
		{"AccessibleTableInfo accessibleContext", unsafe.Offsetof(ti.AccessibleContext), 24},
		{"AccessibleTableInfo accessibleTable", unsafe.Offsetof(ti.AccessibleTable), 32},
		{"AccessibleTableCellInfo size", unsafe.Sizeof(tc), 32},
		{"AccessibleTableCellInfo index", unsafe.Offsetof(tc.Index), 8},
		{"AccessibleTableCellInfo columnExtent", unsafe.Offsetof(tc.ColumnExtent), 24},
		{"AccessibleTableCellInfo isSelected", unsafe.Offsetof(tc.IsSelected), 28},
	} {
		if f.got != f.want {
			t.Errorf("%s = %d, want %d", f.name, f.got, f.want)
		}
	}
}
