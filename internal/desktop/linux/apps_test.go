// Tests for the installed apps' desktop entries and the command that starts
// one.

package linux

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// TestParseEntryReadsTheDesktopEntryGroup checks an entry's name and Exec
// line, from its [Desktop Entry] group alone, and that hidden entries,
// terminal apps, entries whose TryExec is missing and links are left out.
func TestParseEntryReadsTheDesktopEntryGroup(t *testing.T) {
	e, ok := parseEntry("org.gnome.TextEditor", []byte(`[Desktop Entry]
Name=Text Editor
Name[fr]=Éditeur de texte
Exec=gnome-text-editor --new-window "%F" %u
Type=Application

[Desktop Action new]
Name=New Window
Exec=ignored
`))
	if !ok || e.name != "Text Editor" || e.exec != `gnome-text-editor --new-window "%F" %u` {
		t.Fatalf("entry %+v %v", e, ok)
	}
	for _, hidden := range []string{"NoDisplay=true", "Hidden=true", "Terminal=true", "TryExec=/nope/missing"} {
		if _, ok := parseEntry("x", []byte("[Desktop Entry]\nType=Application\nName=X\nExec=x\n"+hidden+"\n")); ok {
			t.Errorf("an entry with %s was listed", hidden)
		}
	}
	if _, ok := parseEntry("x", []byte("[Desktop Entry]\nType=Link\nName=X\nURL=https://x\n")); ok {
		t.Error("a link was listed")
	}
}

// TestExecLinesSplitExpandAndQuoteBack checks an Exec line split into
// arguments by spaces, quotes and escapes; its field codes filled with
// urls; and a launch line quoted so it splits back the same.
func TestExecLinesSplitExpandAndQuoteBack(t *testing.T) {
	for in, want := range map[string][]string{
		`chromium --no-sandbox %U`:                     {"chromium", "--no-sandbox", "%U"},
		`"/opt/My App/app" --flag="a b"`:               {"/opt/My App/app", "--flag=a b"},
		"sh -c \"echo \\\"hi\\\" \\$HOME \\\\ \\` x\"": {"sh", "-c", "echo \"hi\" $HOME \\ ` x"},
		`a  ""  b`: {"a", "", "b"},
	} {
		if got, err := splitExec(in); err != nil || !slices.Equal(got, want) {
			t.Errorf("splitExec(%s) = %q %v, want %q", in, got, err, want)
		}
	}
	if _, err := splitExec(`app "open`); err == nil {
		t.Error("an unclosed quote was taken")
	}
	if got := expandExec([]string{"app", "%U", "--icon", "%i", "100%%", "x%fy"}, []string{"a", "b"}); !slices.Equal(got, []string{"app", "a", "b", "--icon", "100%", "xy"}) {
		t.Errorf("expandExec with %%U: %q", got)
	}
	if got := expandExec([]string{"app", "%u"}, []string{"a", "b"}); !slices.Equal(got, []string{"app", "a"}) {
		t.Errorf("%%u takes one url: %q", got)
	}
	if got := expandExec([]string{"app"}, []string{"a"}); !slices.Equal(got, []string{"app", "a"}) {
		t.Errorf("urls no code takes go at the end: %q", got)
	}
	line := launchLine(entry{exec: `"/opt/My App/app" --name="x$y" %U`})
	if line != `"/opt/My App/app" "--name=x\$y"` {
		t.Fatalf("launch line %s", line)
	}
	if args, err := splitExec(line); err != nil || !slices.Equal(args, []string{"/opt/My App/app", "--name=x$y"}) {
		t.Fatalf("a launch line does not split back: %q %v", args, err)
	}
}

// TestCommandFindsAnAppByLaunchPathNameOrID checks what open_app runs: a
// launch path as written, an installed app by its name in any spacing or
// by its entry's id, the user's entry hiding the system's of the same id,
// and an app nowhere refused.
func TestCommandFindsAnAppByLaunchPathNameOrID(t *testing.T) {
	user, system := t.TempDir(), t.TempDir()
	t.Setenv("XDG_DATA_HOME", user)
	t.Setenv("XDG_DATA_DIRS", system)
	write := func(dir, id, body string) {
		t.Helper()
		p := filepath.Join(dir, "applications", id+".desktop")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(system, "org.example.Ledger", "[Desktop Entry]\nType=Application\nName=Ledger Book\nExec=ledger-system %U\n")
	write(user, "org.example.Ledger", "[Desktop Entry]\nType=Application\nName=Ledger Book\nExec=ledger --user %U\n")
	for _, c := range []struct {
		name, launchPath string
		want             []string
	}{
		{"", `"/opt/My App/app" %u`, []string{"/opt/My App/app", "https://a"}},
		{"ledgerbook", "", []string{"ledger", "--user", "https://a"}},
		{"org.example.ledger", "", []string{"ledger", "--user", "https://a"}},
	} {
		if got, err := command(c.name, c.launchPath, []string{"https://a"}); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("command(%q, %q) = %q %v, want %q", c.name, c.launchPath, got, err, c.want)
		}
	}
	if apps := entries(); len(apps) != 1 || apps[0].exec != "ledger --user %U" {
		t.Errorf("entries %+v, want the user's alone", apps)
	}
	if _, err := command("no such app at all", "", nil); err == nil {
		t.Error("an app nowhere was found")
	}
}
