// Tests for agent definitions: the operator agent in the repo, and each
// rule a definition can break.

package agents_test

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/agents"
)

// TestTheOperatorAgentLoadsAndPasses checks that the operator agent, as the
// repo keeps it, loads and passes every rule.
func TestTheOperatorAgentLoadsAndPasses(t *testing.T) {
	files, err := agents.Load(os.DirFS("../../agents/operator"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := agents.Check(files)
	if err != nil || d.Name != "operator" || d.Version != "0.1.0" || d.Description == "" {
		t.Errorf("the operator agent: %+v, %v", d, err)
	}
}

// TestADefinitionThatBreaksARuleIsRefused checks each rule: the three
// fields of agent.yaml and no other, a SOUL.md with something in it, no
// file but those three, none over 256 KiB.
func TestADefinitionThatBreaksARuleIsRefused(t *testing.T) {
	good := func() map[string]string {
		return map[string]string{"agent.yaml": "name: operator\nversion: 0.1.0\ndescription: Works apps.\n", "SOUL.md": "Work carefully.\n"}
	}
	for _, c := range []struct {
		why    string
		change func(map[string]string)
		want   string
	}{
		{"no agent.yaml", func(f map[string]string) { delete(f, "agent.yaml") }, "agent.yaml is missing"},
		{"a field gitagent's settings would take", func(f map[string]string) { f["agent.yaml"] += "model: anthropic/claude\n" },
			`agent.yaml: [4:1] unknown field "model"`},
		{"a name in capitals", func(f map[string]string) {
			f["agent.yaml"] = strings.Replace(f["agent.yaml"], "operator", "Operator", 1)
		},
			`agent.yaml: name "Operator": use lower-case letters, digits and -, starting with a letter`},
		{"a version that is not semver", func(f map[string]string) { f["agent.yaml"] = strings.Replace(f["agent.yaml"], "0.1.0", "1", 1) },
			`agent.yaml: version "1" is not a semver label such as 0.1.0`},
		{"no description", func(f map[string]string) { f["agent.yaml"] = "name: operator\nversion: 0.1.0\n" },
			"agent.yaml: description is missing or blank"},
		{"no SOUL.md", func(f map[string]string) { delete(f, "SOUL.md") }, "SOUL.md is missing"},
		{"a blank SOUL.md", func(f map[string]string) { f["SOUL.md"] = " \n\n" }, "SOUL.md is blank"},
		{"a hook", func(f map[string]string) { f["hooks/hooks.yaml"] = "pre_tool_use: []\n" },
			"hooks/hooks.yaml: an agent's folder holds agent.yaml, SOUL.md and RULES.md only"},
		{"gitagent's own settings", func(f map[string]string) { f[".gitagent/gitagent.yaml"] = "sandbox: on\n" },
			".gitagent/gitagent.yaml: an agent's folder holds agent.yaml, SOUL.md and RULES.md only"},
		{"a file too big", func(f map[string]string) { f["RULES.md"] = strings.Repeat("x", 256<<10+1) },
			"RULES.md is 262145 bytes, over 256 KiB"},
		{"aliases, which can make a short file take hours to read", func(f map[string]string) {
			f["agent.yaml"] = "a: &a [x, x]\nb: &b [*a, *a]\nname: operator\nversion: 0.1.0\ndescription: *b\n"
		}, "agent.yaml: anchors and aliases (& and *) are not taken"},
		{"a second document", func(f map[string]string) { f["agent.yaml"] += "---\nmodel: anthropic/claude\n" },
			"agent.yaml holds more than one document"},
		{"a blank description", func(f map[string]string) {
			f["agent.yaml"] = "name: operator\nversion: 0.1.0\ndescription: \"  \"\n"
		}, "agent.yaml: description is missing or blank"},
	} {
		files := good()
		c.change(files)
		_, err := agents.Check(files)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want an error saying %s", c.why, err, c.want)
		}
	}
	if d, err := agents.Check(good()); err != nil || d.Name != "operator" {
		t.Errorf("a good definition: %+v, %v", d, err)
	}
}

// TestABigAliasBombIsRefusedAtOnce checks that an agent.yaml whose aliases
// would multiply into billions of nodes is refused without being read.
func TestABigAliasBombIsRefusedAtOnce(t *testing.T) {
	var b strings.Builder
	b.WriteString("a0: &a0 [x, x, x, x, x, x, x, x, x, x]\n")
	for i := 1; i < 9; i++ {
		fmt.Fprintf(&b, "a%d: &a%d [%s]\n", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d, ", i-1), 10), ", "))
	}
	b.WriteString("name: operator\nversion: 0.1.0\ndescription: [*a8, *a8, *a8, *a8, *a8]\n")
	done := make(chan error, 1)
	go func() {
		_, err := agents.Check(map[string]string{"agent.yaml": b.String(), "SOUL.md": "Work.\n"})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "anchors and aliases") {
			t.Errorf("err %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reading the aliases took past 5 seconds")
	}
}
