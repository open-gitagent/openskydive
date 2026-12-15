// The installed apps, read from their desktop entries (the freedesktop.org
// Desktop Entry Specification), and the command that starts one. None of
// it calls the desktop, so it is tested on any computer.

package linux

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// entry is an installed app's desktop entry.
type entry struct {
	id   string // the file's name without .desktop, such as "org.gnome.TextEditor"
	name string
	exec string
}

// appDirs are the folders desktop entries are read from, the user's first,
// so the user's entries hide the system's of the same id.
func appDirs() []string {
	var dirs []string
	home := os.Getenv("XDG_DATA_HOME")
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(h, ".local", "share")
		}
	}
	if home != "" {
		dirs = append(dirs, home)
	}
	data := os.Getenv("XDG_DATA_DIRS")
	if data == "" {
		data = "/usr/local/share:/usr/share"
	}
	dirs = append(dirs, filepath.SplitList(data)...)
	for i, d := range dirs {
		dirs[i] = filepath.Join(d, "applications")
	}
	return dirs
}

// entries reads the apps a person can start, sorted by name.
func entries() []entry {
	seen := map[string]bool{}
	var out []entry
	for _, dir := range appDirs() {
		files, _ := filepath.Glob(filepath.Join(dir, "*.desktop"))
		for _, f := range files {
			id := strings.TrimSuffix(filepath.Base(f), ".desktop")
			if seen[id] {
				continue
			}
			seen[id] = true
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			if e, ok := parseEntry(id, b); ok {
				out = append(out, e)
			}
		}
	}
	slices.SortFunc(out, func(a, b entry) int { return strings.Compare(strings.ToLower(a.name), strings.ToLower(b.name)) })
	return out
}

// parseEntry reads an entry's [Desktop Entry] group. An entry that is
// hidden, is not an application, runs in a terminal, or whose TryExec
// program is missing is left out, as a desktop's menu leaves it out.
func parseEntry(id string, b []byte) (entry, bool) {
	e := entry{id: id}
	in := false
	var typ, tryExec string
	var hidden, terminal bool
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			in = line == "[Desktop Entry]"
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !in || !ok {
			continue
		}
		switch v = strings.TrimSpace(v); strings.TrimSpace(k) {
		case "Type":
			typ = v
		case "Name":
			e.name = v
		case "Exec":
			e.exec = v
		case "TryExec":
			tryExec = v
		case "NoDisplay", "Hidden":
			hidden = hidden || v == "true"
		case "Terminal":
			terminal = v == "true"
		}
	}
	if typ != "Application" || e.name == "" || e.exec == "" || hidden || terminal {
		return entry{}, false
	}
	if tryExec != "" {
		if _, err := exec.LookPath(tryExec); err != nil {
			return entry{}, false
		}
	}
	return e, true
}

// splitExec splits an Exec line into arguments: spaces separate them,
// double quotes group them, and inside quotes a backslash escapes ", `, $
// and \.
func splitExec(s string) ([]string, error) {
	var args []string
	var cur strings.Builder
	have, quoted := false, false
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case quoted && r == '\\' && i+1 < len(rs) && strings.ContainsRune("\"`$\\", rs[i+1]):
			i++
			cur.WriteRune(rs[i])
		case r == '"':
			quoted, have = !quoted, true
		case !quoted && (r == ' ' || r == '\t'):
			if have {
				args = append(args, cur.String())
				cur.Reset()
				have = false
			}
		default:
			cur.WriteRune(r)
			have = true
		}
	}
	if quoted {
		return nil, fmt.Errorf("unclosed quote in %q", s)
	}
	if have {
		args = append(args, cur.String())
	}
	if len(args) == 0 {
		return nil, errors.New("empty command")
	}
	return args, nil
}

// expandExec fills an Exec line's field codes with urls: %u and %f take
// the first, %U and %F all of them; %i, %c and %k are dropped, and %% is a
// percent sign. Urls no code took go at the end.
func expandExec(args, urls []string) []string {
	var out []string
	used := false
	for _, a := range args {
		switch a {
		case "%u", "%f":
			if len(urls) > 0 {
				out = append(out, urls[0])
			}
			used = true
			continue
		case "%U", "%F":
			out = append(out, urls...)
			used = true
			continue
		case "%i", "%c", "%k":
			continue
		}
		var b strings.Builder
		for i := 0; i < len(a); i++ {
			if a[i] == '%' && i+1 < len(a) {
				i++
				if a[i] == '%' {
					b.WriteByte('%')
				}
				continue // any other code inside an argument is dropped
			}
			b.WriteByte(a[i])
		}
		out = append(out, b.String())
	}
	if !used {
		out = append(out, urls...)
	}
	return out
}

// launchLine is an entry's command as find_apps shows it, to be given back
// as a launch path: its field codes dropped, and each argument that needs
// it quoted so it splits back the same.
func launchLine(e entry) string {
	args, err := splitExec(e.exec)
	if err != nil {
		return e.exec
	}
	args = expandExec(args, nil)
	quote := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\"`$\\") {
			args[i] = `"` + quote.Replace(a) + `"`
		}
	}
	return strings.Join(args, " ")
}

// command is what to run for open_app: a launch path as written, else the
// app whose entry has that name or id, else a program by that name on the
// PATH, which is never a script: a name such as "npx" would run one with
// whatever urls follow it.
func command(name, launchPath string, urls []string) ([]string, error) {
	if strings.TrimSpace(launchPath) != "" {
		args, err := splitExec(launchPath)
		if err != nil {
			return nil, fmt.Errorf("launch_path: %w", err)
		}
		return expandExec(args, urls), nil
	}
	name = strings.TrimSpace(name)
	for _, e := range entries() {
		if desktop.SameName(e.name, name) || strings.EqualFold(e.id, name) {
			args, err := splitExec(e.exec)
			if err != nil {
				return nil, fmt.Errorf("desktop entry %s: %w", e.id, err)
			}
			return expandExec(args, urls), nil
		}
	}
	if path, err := exec.LookPath(name); err == nil {
		if desktop.Script(path) {
			return nil, fmt.Errorf("%q is a script on the PATH, which open_app never runs by name: give its launch_path", name)
		}
		return append([]string{path}, urls...), nil
	}
	return nil, fmt.Errorf("no app or program %q: find_apps lists the installed ones", name)
}
