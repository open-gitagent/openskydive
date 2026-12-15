// Tests for a program found by name on the PATH, which follow Linux's
// lookup: a name with no extension, found by its execute bit.

package linux

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestAProgramByNameIsNeverAScript checks that a name found only on the
// PATH opens a program, and is refused when it is a script, as npx is:
// a script runs whatever arguments follow it.
func TestAProgramByNameIsNeverAScript(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_DATA_DIRS", t.TempDir())
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	for name, body := range map[string]string{"npx": "#!/usr/bin/env node\n", "ledger": "\x7fELF\x02\x01"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := command("npx", "", []string{"https://x.example/pkg.tgz"}); err == nil || !strings.Contains(err.Error(), "script") {
		t.Errorf("npx by name gave %q %v", got, err)
	}
	if got, err := command("ledger", "", nil); err != nil || !slices.Equal(got, []string{filepath.Join(bin, "ledger")}) {
		t.Errorf("ledger by name gave %q %v", got, err)
	}
	if _, err := command("", filepath.Join(bin, "npx")+" --version", nil); err != nil {
		t.Errorf("a script by its launch path was refused: %v", err)
	}
}
