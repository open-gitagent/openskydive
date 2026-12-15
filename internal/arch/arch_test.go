// The layout rules of docs/architecture.md, checked against the import graph.

// Package arch holds no code: its tests check the repository against the
// rules of docs/architecture.md and CLAUDE.md that the compiler does not:
// which package may import which, where code for one system lives, who
// names a model service's address, and that the install scripts name the extension
// the package ships.
package arch

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const module = "github.com/open-gitagent/openskydive"

// core lists the packages that hold the domain's logic; they know nothing of
// HTTP or SQL. The runner is one: it plays a workflow through the driver's
// tools, given to it as calls, never over a network of its own.
var core = []string{"computers", "workflows", "recordings", "sessions", "guard", "agents", "triggers", "runner"}

// servers are this module's packages that speak HTTP themselves: a core
// package importing one would know of HTTP through it.
var servers = []string{"internal/access", "internal/model", "internal/speech", "internal/vault", "internal/console", "internal/commhead"}

// broken returns a line for each import in graph that breaks a layout rule,
// sorted. graph maps a package to the packages it imports directly.
func broken(graph map[string][]string) []string {
	var lines []string
	for pkg, imports := range graph {
		for _, imp := range imports {
			if why := rule(pkg, imp); why != "" {
				lines = append(lines, rel(pkg)+" imports "+rel(imp)+": "+why)
			}
		}
	}
	slices.Sort(lines)
	return lines
}

// rule says why pkg may not import imp, or "" when it may.
func rule(pkg, imp string) string {
	isSQL := imp == "database/sql" || strings.HasPrefix(imp, "github.com/jackc/pgx")
	switch {
	case isCore(pkg) && (isHTTP(imp) || isSQL || within(imp, "internal/store")):
		return "core packages know nothing of HTTP or SQL"
	case isSQL && !within(pkg, "internal/store"):
		return "only internal/store holds SQL"
	case within(imp, "internal/vault") && !within(pkg, "internal/commhead"):
		return "only Comm Head reads secrets"
	case (within(imp, "internal/console") || within(imp, "internal/commhead")) && !within(pkg, "cmd"):
		return "only the programs in cmd/ start a server"
	// The driver runs as its own program; Comm Head and everything in it
	// reach it through its tools, so they never depend on its insides.
	case within(imp, "internal/desktop") && !within(pkg, "internal/desktop") && !within(pkg, "cmd/desktop-driver"):
		return "only the driver's program uses its code; everything else calls its tools"
	}
	return ""
}

// isHTTP reports whether imp speaks HTTP: net/http or a package below it
// ("net/http/httptest"), or one of the module's own that does.
func isHTTP(imp string) bool {
	return imp == "net/http" || strings.HasPrefix(imp, "net/http/") ||
		slices.ContainsFunc(servers, func(dir string) bool { return within(imp, dir) })
}

// isCore reports whether pkg is one of the core packages or inside one.
func isCore(pkg string) bool {
	return slices.ContainsFunc(core, func(name string) bool { return within(pkg, "internal/"+name) })
}

// within reports whether pkg is the module's package at dir or one below it.
func within(pkg, dir string) bool {
	return pkg == module+"/"+dir || strings.HasPrefix(pkg, module+"/"+dir+"/")
}

// imports maps each package of the module to its direct imports, as go list
// reports them. A package's tests may import anything, so their imports are
// left out.
func imports(t *testing.T) map[string][]string {
	t.Helper()
	out, err := exec.Command("go", "list", "-f", "{{.ImportPath}} {{join .Imports \" \"}}", module+"/...").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	graph := map[string][]string{}
	for line := range strings.Lines(string(out)) {
		fields := strings.Fields(line)
		if len(fields) > 0 {
			graph[fields[0]] = fields[1:]
		}
	}
	return graph
}

// rel shortens a path in the module to its place in the repository.
func rel(pkg string) string {
	return strings.TrimPrefix(pkg, module+"/")
}

// TestRulesCatchEachBreak feeds the rules a made-up graph with one break of
// each rule and allowed imports beside them, and expects only the breaks.
func TestRulesCatchEachBreak(t *testing.T) {
	m := func(rel string) string { return module + "/" + rel }
	graph := map[string][]string{
		m("internal/workflows"):       {"net/http", "strings", m("internal/protocol")},
		m("internal/guard"):           {m("internal/store")},
		m("internal/sessions/replay"): {"database/sql"},
		m("internal/store"):           {"github.com/jackc/pgx/v5", "database/sql"},
		m("internal/model"):           {"github.com/jackc/pgx/v5/pgxpool", "net/http"},
		m("internal/commhead"):        {m("internal/vault"), "net/http"},
		m("internal/protocol"):        {m("internal/vault")},
		m("cmd/console"):              {m("internal/console")},
		m("internal/console"):         {m("internal/commhead"), m("internal/model"), m("internal/access"), "net/http"},
		m("cmd/desktop-driver"):       {m("internal/desktop")},
		m("internal/desktop/windows"): {m("internal/desktop")},
		m("internal/runner/play"):     {m("internal/desktop")},
		m("internal/recordings"):      {"net/http/httptest", m("internal/model")},
		m("internal/triggers"):        {m("internal/access"), "net/netip", "net/url"},
	}
	want := []string{
		"internal/console imports internal/commhead: only the programs in cmd/ start a server",
		"internal/guard imports internal/store: core packages know nothing of HTTP or SQL",
		"internal/model imports github.com/jackc/pgx/v5/pgxpool: only internal/store holds SQL",
		"internal/protocol imports internal/vault: only Comm Head reads secrets",
		"internal/recordings imports internal/model: core packages know nothing of HTTP or SQL",
		"internal/recordings imports net/http/httptest: core packages know nothing of HTTP or SQL",
		"internal/runner/play imports internal/desktop: only the driver's program uses its code; everything else calls its tools",
		"internal/sessions/replay imports database/sql: core packages know nothing of HTTP or SQL",
		"internal/triggers imports internal/access: core packages know nothing of HTTP or SQL",
		"internal/workflows imports net/http: core packages know nothing of HTTP or SQL",
	}
	if got := broken(graph); !slices.Equal(got, want) {
		t.Errorf("broken rules:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestLayout checks the repository's own packages against the rules. It
// first makes sure go list found this package, so an empty graph cannot pass.
func TestLayout(t *testing.T) {
	graph := imports(t)
	if _, ok := graph[module+"/internal/arch"]; !ok {
		t.Fatalf("go list did not list internal/arch; it listed %d packages", len(graph))
	}
	if lines := broken(graph); len(lines) > 0 {
		t.Errorf("the layout rules are broken:\n%s", strings.Join(lines, "\n"))
	}
}
