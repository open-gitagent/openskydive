// The structs passed to Windows, laid out as 64-bit Windows lays them out.
// Their sizes and offsets come from the SDK headers, and layout_test.go
// checks them; x64 and ARM64 lay them out alike.

// Package windows is the desktop driver's Windows backend. It reads apps'
// elements and acts on them through UI Automation, and through the Java
// Access Bridge for Java apps. It moves windows, sends the pointer and the
// keyboard, and takes pictures of the screen through Win32. Every call is a
// system call, with no cgo, so the package builds from any computer.
//
// The files without _windows in their names call nothing in Windows, so
// they build and are tested on any computer.
package windows

// rect is RECT: left, top, right, bottom.
type rect struct{ Left, Top, Right, Bottom int32 }

// point is POINT.
type point struct{ X, Y int32 }

// keyboardInput is INPUT holding a KEYBDINPUT. The union starts at offset
// 8 and is as large as a MOUSEINPUT, so it is padded to the 40 bytes
// SendInput is told.
type keyboardInput struct {
	Type      uint32
	_         uint32
	Vk        uint16
	Scan      uint16
	Flags     uint32
	Time      uint32
	_         uint32
	ExtraInfo uintptr
	_         [8]byte
}

// mouseInput is INPUT holding a MOUSEINPUT.
type mouseInput struct {
	Type      uint32
	_         uint32
	Dx        int32
	Dy        int32
	MouseData uint32
	Flags     uint32
	Time      uint32
	_         uint32
	ExtraInfo uintptr
}

// msg is MSG, for the Java Access Bridge's message pump.
type msg struct {
	Hwnd     uintptr
	Message  uint32
	_        uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       point
	LPrivate uint32
}

// bitmapInfo is BITMAPINFO with one unused colour: a 32-bit BI_RGB bitmap,
// for copying the screen.
type bitmapInfo struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
	Colors        [1]uint32
}

// shellExecuteInfo is SHELLEXECUTEINFOW, for starting an app.
type shellExecuteInfo struct {
	Size          uint32
	Mask          uint32
	Hwnd          uintptr
	Verb          *uint16
	File          *uint16
	Parameters    *uint16
	Directory     *uint16
	Show          int32
	InstApp       uintptr
	IDList        uintptr
	Class         *uint16
	KeyClass      uintptr
	HotKey        uint32
	IconOrMonitor uintptr
	Process       uintptr
}

// variant is VARIANT: its type, three reserved words, and a 16-byte union
// at offset 8, where a pointer, an int32, an int16 or a float64 starts.
type variant struct {
	VT  uint16
	_   [3]uint16
	Val [2]uint64
}

// guid is GUID. It is declared here, not in a _windows file, so the
// layout test can check it anywhere.
type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// The Java Access Bridge's buffers, in UTF-16 units. Its structs
// (AccessBridgePackages.h) hold fixed buffers and 32-bit fields with no
// packing directive, so they take Go's natural alignment.
const (
	jabMaxString   = 1024
	jabShortString = 256
)

// accessibleContextInfo is the bridge's AccessibleContextInfo: what one
// Java element is.
type accessibleContextInfo struct {
	Name                 [jabMaxString]uint16
	Description          [jabMaxString]uint16
	Role                 [jabShortString]uint16
	RoleEnUS             [jabShortString]uint16
	States               [jabShortString]uint16
	StatesEnUS           [jabShortString]uint16
	IndexInParent        int32
	ChildrenCount        int32
	X                    int32
	Y                    int32
	Width                int32
	Height               int32
	AccessibleComponent  int32
	AccessibleAction     int32
	AccessibleSelection  int32
	AccessibleText       int32
	AccessibleInterfaces int32
}

// accessibleTextInfo is the bridge's AccessibleTextInfo: how long an
// element's text is.
type accessibleTextInfo struct {
	CharCount    int32
	CaretIndex   int32
	IndexAtPoint int32
}

// accessibleTableInfo is the bridge's AccessibleTableInfo: a table's size,
// and references to it that the caller hands back.
type accessibleTableInfo struct {
	Caption           int64
	Summary           int64
	RowCount          int32
	ColumnCount       int32
	AccessibleContext int64
	AccessibleTable   int64
}

// accessibleTableCellInfo is the bridge's AccessibleTableCellInfo: one
// cell of a table, at its row and column.
type accessibleTableCellInfo struct {
	AccessibleContext int64
	Index             int32
	Row               int32
	Column            int32
	RowExtent         int32
	ColumnExtent      int32
	IsSelected        uint8 // a jboolean
}
