// COM without cgo: calling an interface's methods by their vtable slot,
// BSTRs, VARIANTs, and UI Automation's failures as the driver's errors.

package windows

import (
	"errors"
	"fmt"
	"math"
	"syscall"
	"unicode/utf16"
	"unsafe"

	sys "golang.org/x/sys/windows"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// A pointer handed to a system call is turned into a uintptr inside that
// call's own argument list, never earlier, or a goroutine's stack could
// move in between (rule 4 of package unsafe). So each method shape below is
// a small typed function with its own syscall.SyscallN, and pointers travel
// as unsafe.Pointer until then.

var (
	ole32    = sys.NewLazySystemDLL("ole32.dll")
	oleaut32 = sys.NewLazySystemDLL("oleaut32.dll")

	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procSysAllocString   = oleaut32.NewProc("SysAllocString")
	procSysFreeString    = oleaut32.NewProc("SysFreeString")
	procSysStringLen     = oleaut32.NewProc("SysStringLen")
	procVariantClear     = oleaut32.NewProc("VariantClear")
)

// clsctxInprocServer asks for a COM object loaded into this process.
const clsctxInprocServer = 0x1

// com is a COM interface pointer, owned by whoever holds it.
type com struct{ p unsafe.Pointer }

// isNil reports whether the pointer is empty.
func (o com) isNil() bool { return o.p == nil }

// fn is the address of the method in vtable slot n.
func (o com) fn(slot int) uintptr {
	vtbl := *(*unsafe.Pointer)(o.p)
	return *(*uintptr)(unsafe.Add(vtbl, slot*int(unsafe.Sizeof(uintptr(0)))))
}

// release drops the reference (IUnknown::Release).
func (o com) release() {
	if o.p != nil {
		syscall.SyscallN(o.fn(slotRelease), uintptr(o.p))
	}
}

// call0 calls a method that takes nothing but the object.
func (o com) call0(slot int) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p))
	return uint32(r)
}

// callOut calls a method whose one argument is an out-pointer.
func (o com) callOut(slot int, out unsafe.Pointer) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), uintptr(out))
	return uint32(r)
}

// callVal calls a method whose one argument is a value of at most 64 bits.
func (o com) callVal(slot int, v uintptr) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), v)
	return uint32(r)
}

// callValOut calls a method that takes a value and an out-pointer.
func (o com) callValOut(slot int, v uintptr, out unsafe.Pointer) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), v, uintptr(out))
	return uint32(r)
}

// callPtr calls a method whose one argument is an input pointer.
func (o com) callPtr(slot int, in unsafe.Pointer) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), uintptr(in))
	return uint32(r)
}

// callValPtrOut calls a method that takes a value, an input pointer and an
// out-pointer, like GetCurrentPatternAs: the pattern's id, the interface's
// id, the pattern.
func (o com) callValPtrOut(slot int, v uintptr, in, out unsafe.Pointer) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), v, uintptr(in), uintptr(out))
	return uint32(r)
}

// callValPtrPtrOut calls a method that takes a value, two input pointers
// and an out-pointer, like IShellItem::BindToHandler: no bind context, the
// handler's id, the interface's id, the handler.
func (o com) callValPtrPtrOut(slot int, v uintptr, in, in2, out unsafe.Pointer) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), v, uintptr(in), uintptr(in2), uintptr(out))
	return uint32(r)
}

// callObjOut calls a method that takes another interface and an
// out-pointer, like BuildUpdatedCache: the cache request, the element
// read.
func (o com) callObjOut(slot int, obj com, out unsafe.Pointer) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), uintptr(obj.p), uintptr(out))
	return uint32(r)
}

// callPtrOut calls a method that takes an input pointer and an
// out-pointer, like QueryInterface: the interface's id, the interface.
func (o com) callPtrOut(slot int, in, out unsafe.Pointer) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), uintptr(in), uintptr(out))
	return uint32(r)
}

// callPtrVal calls a method that takes an input pointer and a value, like
// IPersistFile::Load (the path, the mode) or IShellLinkW::GetArguments
// (the buffer, its length).
func (o com) callPtrVal(slot int, in unsafe.Pointer, v uintptr) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), uintptr(in), v)
	return uint32(r)
}

// callPtrValPtrVal calls a method that takes a pointer, a value, a pointer
// and a value, like IShellLinkW::GetPath: the buffer, its length, find
// data, flags.
func (o com) callPtrValPtrVal(slot int, in unsafe.Pointer, v uintptr, in2 unsafe.Pointer, v2 uintptr) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), uintptr(in), v, uintptr(in2), v2)
	return uint32(r)
}

// callValValValOut calls a method that takes three values and an
// out-pointer, like a text range's MoveEndpointByUnit: the endpoint, the
// unit, the count, how far it moved.
func (o com) callValValValOut(slot int, v, v2, v3 uintptr, out unsafe.Pointer) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), v, v2, v3, uintptr(out))
	return uint32(r)
}

// callValObjVal calls a method that takes a value, another interface and a
// value, like a text range's MoveEndpointByRange: this range's endpoint,
// the other range, its endpoint.
func (o com) callValObjVal(slot int, v uintptr, obj com, v2 uintptr) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), v, uintptr(obj.p), v2)
	return uint32(r)
}

// callValObjOut calls a method that takes a value, another interface and
// an out-pointer, like ElementFromPointBuildCache: the point, the cache
// request, the element read.
func (o com) callValObjOut(slot int, v uintptr, obj com, out unsafe.Pointer) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), v, uintptr(obj.p), uintptr(out))
	return uint32(r)
}

// callObjObjOut calls a method that takes two other interfaces and an
// out-pointer, like a tree walker's GetParentElementBuildCache: the
// element, the cache request, its parent.
func (o com) callObjObjOut(slot int, obj, obj2 com, out unsafe.Pointer) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), uintptr(obj.p), uintptr(obj2.p), uintptr(out))
	return uint32(r)
}

// callObj calls a method whose one argument is another interface.
func (o com) callObj(slot int, obj com) uint32 {
	r, _, _ := syscall.SyscallN(o.fn(slot), uintptr(o.p), uintptr(obj.p))
	return uint32(r)
}

// coCreate creates a COM object and asks it for an interface.
func coCreate(clsid, iid *guid) (com, uint32) {
	var out unsafe.Pointer
	r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(clsid)), 0, clsctxInprocServer, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return com{out}, uint32(r)
}

// failed reports whether an HRESULT is a failure.
func failed(hr uint32) bool { return hr&0x80000000 != 0 }

// The HRESULTs of an app whose process went away.
const (
	hrRPCDisconnected      = 0x80010108
	hrRPCServerUnavailable = 0x800706ba
	hrObjectNotConnected   = 0x800401fd
)

// uiaErr turns a failed UI Automation call into the driver's errors. what
// says what was being done.
func uiaErr(hr uint32, what string) error {
	switch hr {
	case hrElementNotAvailable, hrRPCDisconnected, hrRPCServerUnavailable, hrObjectNotConnected:
		return desktop.ErrGone
	case hrNotSupported, hrNoInterface:
		return desktop.ErrNoAction
	case hrElementNotEnabled:
		return errors.New("the element is disabled")
	case hrTimeout:
		return fmt.Errorf("%s: the app did not answer in time; if it was an action it may still happen, so look before repeating it", what)
	case hrInvalidOperation:
		return fmt.Errorf("%s: the app refused it now (UIA_E_INVALIDOPERATION)", what)
	}
	return fmt.Errorf("%s: HRESULT %#x", what, hr)
}

// bstr is a BSTR this process allocated, freed with free.
type bstr struct{ p unsafe.Pointer }

// newBSTR allocates s as a BSTR.
func newBSTR(s string) (bstr, error) {
	u, err := sys.UTF16PtrFromString(s)
	if err != nil {
		return bstr{}, errors.New("text with a NUL character cannot be set")
	}
	r, _, _ := procSysAllocString.Call(uintptr(unsafe.Pointer(u)))
	if r == 0 {
		return bstr{}, errors.New("out of memory for a BSTR")
	}
	return bstr{foreign(r)}, nil
}

// foreign turns memory Windows returned as an integer into a pointer. The
// memory is the system's, never Go's heap, so the garbage collector need
// not know of it.
func foreign(r uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&r)) }

// free frees the BSTR.
func (b bstr) free() {
	if b.p != nil {
		procSysFreeString.Call(uintptr(b.p))
	}
}

// bstrString reads a BSTR without freeing it. A nil BSTR is "".
func bstrString(p unsafe.Pointer) string {
	if p == nil {
		return ""
	}
	n, _, _ := procSysStringLen.Call(uintptr(p))
	return string(utf16.Decode(unsafe.Slice((*uint16)(p), int(uint32(n)))))
}

// takeBSTR reads a BSTR an out-parameter gave, and frees it.
func takeBSTR(p unsafe.Pointer) string {
	s := bstrString(p)
	if p != nil {
		procSysFreeString.Call(uintptr(p))
	}
	return s
}

// clear frees what the VARIANT holds.
func (v *variant) clear() { procVariantClear.Call(uintptr(unsafe.Pointer(v))) }

// The readers of a VARIANT give the zero value for any other type: the
// property is not supported, or was not cached.

// boolean is a VT_BOOL's value.
func (v *variant) boolean() bool { return v.VT == vtBool && int16(v.Val[0]) != 0 }

// int32 is a VT_I4's value.
func (v *variant) int32() (int32, bool) {
	if v.VT != vtI4 {
		return 0, false
	}
	return int32(uint32(v.Val[0])), true
}

// float64 is a VT_R8's value.
func (v *variant) float64() (float64, bool) {
	if v.VT != vtR8 {
		return 0, false
	}
	return math.Float64frombits(v.Val[0]), true
}

// string is a VT_BSTR's value, which the VARIANT still owns.
func (v *variant) string() string {
	if v.VT != vtBSTR {
		return ""
	}
	return bstrString(*(*unsafe.Pointer)(unsafe.Pointer(&v.Val[0])))
}
