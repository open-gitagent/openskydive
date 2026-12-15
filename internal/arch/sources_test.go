// The rules checked against the Go files themselves, for every system at
// once: where code for one system lives, and who names a model service's
// address.

package arch

import (
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// systemImports are the packages only code for one system imports: cgo,
// and the system calls of Windows and of macOS and Linux.
var systemImports = []string{"C", "golang.org/x/sys/windows", "golang.org/x/sys/unix"}

// systems are the systems a file can be named for, as in "peer_linux.go".
var systems = []string{"windows", "darwin", "linux"}

// forSystem reports whether name, a Go file's name, says the one system it
// builds for: "backend_windows.go", "peer_darwin_test.go".
func forSystem(name string) bool {
	base := strings.TrimSuffix(strings.TrimSuffix(name, ".go"), "_test")
	return slices.ContainsFunc(systems, func(s string) bool { return strings.HasSuffix(base, "_"+s) })
}

// misplaced says why a Go file breaks the rule that code for one system
// lives in a file named for it, or "" when it does not. name is the file's
// name, imports what it imports and build its //go:build line, "" for
// none. A file not named for a system may import no system's own calls,
// and its build line may only leave a system out ("!windows"), as the
// file that covers the rest beside a "_windows.go" one does.
func misplaced(name string, imports []string, build string) string {
	if forSystem(name) {
		return ""
	}
	for _, imp := range imports {
		if slices.Contains(systemImports, imp) || strings.HasPrefix(imp, "golang.org/x/sys/windows/") {
			return "imports " + imp + ": name it for its system, such as _windows.go"
		}
	}
	if build == "" {
		return ""
	}
	expr, err := constraint.Parse(build)
	if err != nil {
		return "its build line cannot be read: " + err.Error()
	}
	// A line that holds on one system and on none of the others names one
	// system: that is the file's name's job.
	for _, s := range systems {
		elsewhere := slices.ContainsFunc(systems, func(o string) bool { return o != s && holds(expr, o) })
		if holds(expr, s) && !elsewhere {
			return "builds for " + s + " alone by its build line: name it for its system, such as _" + s + ".go"
		}
	}
	return ""
}

// holds reports whether a build line holds when building for system: its
// own name and "unix" (on macOS and Linux) hold, another system's does
// not, and every other tag, a processor's or cgo, is taken as holding, so
// "linux && amd64" holds on Linux alone.
func holds(expr constraint.Expr, system string) bool {
	return expr.Eval(func(tag string) bool {
		switch {
		case tag == system:
			return true
		case tag == "unix":
			return system != "windows"
		case slices.Contains(systems, tag):
			return false
		}
		return true
	})
}

// namesModelService reports whether src, a Go file's text, names a model
// service's own address. Only internal/model calls one; the programs take
// an address's default from it.
func namesModelService(src string) bool {
	return strings.Contains(src, "lyzr.ai") || strings.Contains(src, "api.openai.com")
}

// goFile is one Go file of the module: its path from the repository's
// root, its text, its imports and its //go:build line.
type goFile struct {
	path    string
	src     string
	imports []string
	build   string
}

// goFiles reads every Go file of the module, for every system, test files
// among them; web/ and the build folders hold none of the module's.
func goFiles(t *testing.T) []goFile {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	var files []goFile
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			switch rel {
			case ".git", "bin", "dist", "web", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.ImportsOnly|parser.ParseComments)
		if err != nil {
			return err
		}
		g := goFile{path: filepath.ToSlash(rel), src: string(src)}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			g.imports = append(g.imports, p)
		}
		for _, c := range f.Comments {
			if c.Pos() > f.Package {
				break
			}
			for _, line := range c.List {
				if constraint.IsGoBuild(line.Text) {
					g.build = line.Text
				}
			}
		}
		files = append(files, g)
		return nil
	})
	if err != nil {
		t.Fatalf("read the module's Go files: %v", err)
	}
	return files
}

// TestSystemFileRuleCatchesEachBreak feeds the rule made-up files: system
// calls or a one-system build line outside a file named for its system are
// caught; the same in a named file, and a build line that leaves a system
// out, are not.
func TestSystemFileRuleCatchesEachBreak(t *testing.T) {
	for _, c := range []struct {
		name    string
		imports []string
		build   string
		broken  bool
	}{
		{"peer.go", []string{"golang.org/x/sys/unix"}, "", true},
		{"peer_linux.go", []string{"golang.org/x/sys/unix"}, "", false},
		{"jab.go", []string{"golang.org/x/sys/windows/registry"}, "", true},
		{"ax.go", []string{"C"}, "", true},
		{"ax_darwin_test.go", []string{"C"}, "", false},
		{"exit.go", nil, "//go:build windows", true},
		{"exit.go", nil, "//go:build linux && amd64", true},
		{"exit_other.go", nil, "//go:build !windows", false},
		{"both.go", nil, "//go:build darwin || linux", false},
		{"plain.go", []string{"os", "syscall"}, "", false},
	} {
		if got := misplaced(c.name, c.imports, c.build) != ""; got != c.broken {
			t.Errorf("%s %v %q: broken %v, want %v", c.name, c.imports, c.build, got, c.broken)
		}
	}
}

// TestCodeForOneSystemIsInFilesNamedForIt checks every Go file of the
// module, for every system, against the rule.
func TestCodeForOneSystemIsInFilesNamedForIt(t *testing.T) {
	files := goFiles(t)
	if !slices.ContainsFunc(files, func(g goFile) bool { return g.path == "internal/arch/sources_test.go" }) {
		t.Fatalf("the walk did not find this file; it found %d", len(files))
	}
	for _, g := range files {
		if why := misplaced(filepath.Base(g.path), g.imports, g.build); why != "" {
			t.Errorf("%s %s", g.path, why)
		}
	}
}

// TestOnlyTheModelClientNamesAModelServicesAddress checks that no Go file
// but internal/model's names a model service's address: another package
// calling one would go around its one client. Tests may name it, as a
// pretend service stands for it.
func TestOnlyTheModelClientNamesAModelServicesAddress(t *testing.T) {
	if !namesModelService(`"https://agent-prod.studio.lyzr.ai/v4"`) || !namesModelService(`"https://api.openai.com"`) || namesModelService(`model.Lyzr(url, key)`) {
		t.Fatal("namesModelService does not tell a model service's address apart")
	}
	for _, g := range goFiles(t) {
		allowed := strings.HasPrefix(g.path, "internal/model/") || strings.HasSuffix(g.path, "_test.go")
		if !allowed && namesModelService(g.src) {
			t.Errorf("%s names a model service's address: only internal/model calls one", g.path)
		}
	}
}
