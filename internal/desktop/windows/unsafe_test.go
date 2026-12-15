// Tests that the package keeps rule 4 of package unsafe: a pointer
// becomes a number only in the arguments of the system call it is for.

package windows

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"
)

// TestPointersBecomeNumbersOnlyInASystemCallsArguments checks every file
// of the package: uintptr(unsafe.Pointer(…)) appears only as an argument
// of a system call itself (a procedure's Call, or syscall.SyscallN). Made
// a number earlier, as an argument of a helper that then calls Windows, a
// buffer on a goroutine's stack can move before Windows writes to it.
func TestPointersBecomeNumbersOnlyInASystemCallsArguments(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, name := range files {
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		var outer []ast.Node // the nodes around the one visited, innermost last
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				outer = outer[:len(outer)-1]
				return true
			}
			if pointerToNumber(n) && !systemCallArgument(n, outer) {
				t.Errorf("%s: a pointer becomes a number outside a system call's arguments", fset.Position(n.Pos()))
			}
			outer = append(outer, n)
			return true
		})
	}
}

// pointerToNumber reports whether n is uintptr(unsafe.Pointer(…)).
func pointerToNumber(n ast.Node) bool {
	conv, ok := n.(*ast.CallExpr)
	if !ok || len(conv.Args) != 1 {
		return false
	}
	if id, ok := conv.Fun.(*ast.Ident); !ok || id.Name != "uintptr" {
		return false
	}
	inner, ok := conv.Args[0].(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := inner.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Pointer" && isIdent(sel.X, "unsafe")
}

// systemCallArgument reports whether n is an argument of the call around
// it, and that call is a procedure's Call or syscall.SyscallN.
func systemCallArgument(n ast.Node, outer []ast.Node) bool {
	if len(outer) == 0 {
		return false
	}
	call, ok := outer[len(outer)-1].(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || (sel.Sel.Name != "Call" && sel.Sel.Name != "SyscallN") {
		return false
	}
	for _, a := range call.Args {
		if a == n {
			return true
		}
	}
	return false
}

// isIdent reports whether e is the identifier name.
func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}
