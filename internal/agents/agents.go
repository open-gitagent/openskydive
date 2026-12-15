// Agent definitions: the files a definition holds, and the rules a
// definition must keep before gitagent runs on it.

// Package agents says what an agent's definition holds, loads one from a
// folder, and checks one, as a session sends it, so gitagent never runs on
// a definition that breaks a rule. It knows nothing of HTTP or SQL.
package agents

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

// maxFile is the largest file a definition may hold.
const maxFile = 256 << 10

// allowed are the only files a definition holds. Nothing that runs code on
// the computer (hooks), nor gitagent's settings, which Comm Head writes.
var allowed = []string{"agent.yaml", "SOUL.md", "RULES.md"}

var (
	// nameRule is an agent's name: lower-case letters, digits and -,
	// starting with a letter, as gitagent wants it.
	nameRule = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	// semverRule is a semver label, such as 0.1.0 or 1.2.0-beta.1.
	semverRule = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)
)

// Definition is what agent.yaml says of an agent.
type Definition struct {
	Name        string `yaml:"name"`
	Version     string `yaml:"version"`
	Description string `yaml:"description"`
}

// Load reads the files of the folder fsys, by their paths in it, as a
// session sends them. It loads whatever the folder holds: Check says
// whether that is a definition.
func Load(fsys fs.FS) (map[string]string, error) {
	files := map[string]string{}
	err := fs.WalkDir(fsys, ".", func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		files[path] = string(b)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load the agent's folder: %w", err)
	}
	return files, nil
}

// Check checks the files of a definition, by path: agent.yaml with its
// three fields and no other, a SOUL.md with something in it, an optional
// RULES.md, and no other file; none over 256 KiB. Its error names each
// rule broken.
func Check(files map[string]string) (Definition, error) {
	var problems []error
	for _, path := range slices.Sorted(maps.Keys(files)) {
		switch {
		case !slices.Contains(allowed, path):
			problems = append(problems, fmt.Errorf("%s: an agent's folder holds agent.yaml, SOUL.md and RULES.md only", path))
		case len(files[path]) > maxFile:
			problems = append(problems, fmt.Errorf("%s is %d bytes, over %d KiB", path, len(files[path]), maxFile>>10))
		}
	}
	var d Definition
	text, ok := files["agent.yaml"]
	text = strings.TrimPrefix(text, "\uFEFF") // as some Windows editors save it
	switch {
	case !ok:
		problems = append(problems, errors.New("agent.yaml is missing"))
	case len(text) > maxFile:
		// Said above; not read.
	default:
		if err := plain("agent.yaml", text); err != nil {
			problems = append(problems, err)
			break
		}
		if err := yaml.UnmarshalWithOptions([]byte(text), &d, yaml.DisallowUnknownField()); err != nil {
			problems = append(problems, fmt.Errorf("agent.yaml: %s", strings.TrimSpace(yaml.FormatError(err, false, false))))
			break
		}
		problems = append(problems, d.problems()...)
	}
	switch soul, ok := files["SOUL.md"]; {
	case !ok:
		problems = append(problems, errors.New("SOUL.md is missing"))
	case strings.TrimSpace(soul) == "":
		problems = append(problems, errors.New("SOUL.md is blank"))
	}
	return d, errors.Join(problems...)
}

// problems are the rules agent.yaml's fields break.
func (d Definition) problems() []error {
	var out []error
	switch {
	case d.Name == "":
		out = append(out, errors.New("agent.yaml: name is missing"))
	case !nameRule.MatchString(d.Name):
		out = append(out, fmt.Errorf("agent.yaml: name %q: use lower-case letters, digits and -, starting with a letter", d.Name))
	}
	switch {
	case d.Version == "":
		out = append(out, errors.New("agent.yaml: version is missing"))
	case !semverRule.MatchString(d.Version):
		out = append(out, fmt.Errorf("agent.yaml: version %q is not a semver label such as 0.1.0", d.Version))
	}
	if strings.TrimSpace(d.Description) == "" {
		out = append(out, errors.New("agent.yaml: description is missing or blank"))
	}
	return out
}

// plain refuses, in the file named name holding text, what a file of plain
// fields never needs and a reader pays for dearly: a second document, which
// decoding would leave unread, and an anchor or alias (& and *), whose
// copies multiply, so a file of a few hundred bytes can take hours to read.
// It reads text's outline, which copies nothing; a text that does not
// parse is left to decoding, which says why.
func plain(name, text string) error {
	f, err := parser.ParseBytes([]byte(text), 0)
	switch {
	case err != nil:
		return nil
	case len(f.Docs) > 1:
		return fmt.Errorf("%s holds more than one document", name)
	}
	var a aliases
	for _, doc := range f.Docs {
		ast.Walk(&a, doc)
	}
	if a.found {
		return fmt.Errorf("%s: anchors and aliases (& and *) are not taken", name)
	}
	return nil
}

// aliases walks a YAML outline and notes whether it holds an anchor or an
// alias.
type aliases struct{ found bool }

// Visit notes an anchor or alias, and walks on until it finds one.
func (a *aliases) Visit(n ast.Node) ast.Visitor {
	switch n.(type) {
	case *ast.AnchorNode, *ast.AliasNode:
		a.found = true
	}
	if a.found {
		return nil
	}
	return a
}
