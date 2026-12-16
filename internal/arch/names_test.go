// The rule that the product is named one way: no file holds a name it had
// before, and Lyzr is named only where its connector is.

package arch

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// oldNames are the names the product and its module had before, in lower
// case, which no file may hold in any capitals: a folder, a scheduled
// task, a native messaging host or an import path named so would not be
// this product's.
var oldNames = []string{"lyzr-desktop-agent", "lyzrdesktopagent", "lyzr desktop agent", "ai.lyzr", "@lyzr.ai", "neuralgolyzr"}

// connectorPlaces are the files, and the folders by their ending "/",
// that may name Lyzr: its connector, the settings that give the connector
// its key and address, the notes that say so, and the README and its logo,
// which carries Lyzr's signature. Anywhere else the product names no one model
// service.
var connectorPlaces = []string{
	"internal/model/", "internal/arch/", "cmd/console/", "cmd/commhead/", "deploy/console/", "README.md", "docs/media/openskydive-logo.svg",
	"internal/console/models.go", "internal/console/models_test.go", "internal/console/server.go",
	"GLOSSARY.md", "docs/architecture.md", "docs/modules/model.md", "docs/modules/console.md", "docs/modules/commhead.md",
	"docs/modules/gitagent.md", "docs/adr/0008-instructions-come-from-the-definition.md",
	"docs/adr/0009-memory-changes-only-through-review.md", "docs/adr/0015-an-agent-runs-in-gitagent-or-in-comm-heads-own-loop.md",
}

// misnamed says why the file at path, holding text, breaks the naming
// rule, or "" when it does not.
func misnamed(path, text string) string {
	lower := strings.ToLower(text)
	for _, old := range oldNames {
		if strings.Contains(lower, old) {
			return "holds " + old + ", a name the product had before"
		}
	}
	allowed := slices.ContainsFunc(connectorPlaces, func(place string) bool {
		return path == place || strings.HasSuffix(place, "/") && strings.HasPrefix(path, place)
	})
	if !allowed && strings.Contains(lower, "lyzr") {
		return "names Lyzr: only its connector, the connector's settings and their notes do"
	}
	return ""
}

// TestTheNamingRuleCatchesEachBreak feeds the rule made-up files: an old
// name anywhere, in any capitals, and Lyzr outside its connector's places
// are caught; the connector named in its own places is not.
func TestTheNamingRuleCatchesEachBreak(t *testing.T) {
	for _, c := range []struct {
		path, text string
		caught     bool
	}{
		{"deploy/release/install.sh", "dir=$HOME/.local/share/" + "lyzr-" + "desktop-agent", true},
		{"internal/model/lyzr.go", `task := "Lyzr` + `DesktopAgent"`, true},
		{"extension/background.js", `const HOST = "ai.` + `lyzr.desktop_agent";`, true},
		{"internal/commhead/agent.go", "// the Lyzr key", true},
		{"web/src/Agents.tsx", "This Lyzr account has no Studio agents", true},
		{"internal/model/lyzr.go", `const LyzrConnector = "lyzr"`, false},
		{"cmd/console/main.go", `getenv("CONSOLE_LYZR_KEY")`, false},
		{"docs/modules/model.md", "| `lyzr` | Lyzr, whose Studio agents stand in for models |", false},
		{"internal/commhead/agent.go", "// the model's key", false},
	} {
		if why := misnamed(c.path, c.text); (why != "") != c.caught {
			t.Errorf("%s holding %q: %q, want caught %v", c.path, c.text, why, c.caught)
		}
	}
}

// TestTheProductIsNamedOneWay checks every file of the repository that
// holds text against the naming rule, but this one; the build folders
// hold none of the repository's.
func TestTheProductIsNamedOneWay(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if slices.Contains([]string{".git", "bin", "dist", "node_modules"}, d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if filepath.ToSlash(rel) == "internal/arch/names_test.go" {
			return nil // this file holds the names it looks for
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !utf8.Valid(b) {
			return nil // a font or a picture
		}
		if why := misnamed(filepath.ToSlash(rel), string(b)); why != "" {
			t.Errorf("%s %s", filepath.ToSlash(rel), why)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("read the repository's files: %v", err)
	}
}
