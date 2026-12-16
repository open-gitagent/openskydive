// OpenSkydive for one Windows computer, in one file a person downloads
// and opens.

// Command openskydive holds the Console, Comm Head, the driver and the
// Console's page for one Windows computer. Opened, it unpacks them under
// the person's own application folder, once for each version, and starts
// them there through the quick start's script; the window it opens asks
// for the model's key the first time, and closing it stops them.
//
// The release script puts the programs in payload/ before it builds this
// one (deploy/release/windows-exe.sh); built without them, it holds
// nothing to start.
package main

import (
	"bufio"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
)

// payload holds what is unpacked, laid out as the repo has it.
//
//go:embed all:payload
var payload embed.FS

// version names the folder this build unpacks into; set by the build.
var version = "dev"

// unpacked is the file that marks a folder as holding the whole payload.
const unpacked = "unpacked"

// main unpacks and starts OpenSkydive, and on a failure keeps the window
// open until the person has read why.
func main() {
	if err := start(); err != nil {
		fmt.Fprintln(os.Stderr, "openskydive:", err)
		fmt.Fprintln(os.Stderr, "Press Enter to close.")
		bufio.NewReader(os.Stdin).ReadString('\n')
		os.Exit(1)
	}
}

// start unpacks the payload into this version's folder and runs its
// launch script until the person closes the window it opens. The script
// runs with this program's console window hidden, and says what goes
// wrong itself.
func start() error {
	base, err := os.UserCacheDir()
	if err != nil {
		return fmt.Errorf("find the application folder: %w", err)
	}
	dir := filepath.Join(base, "OpenSkydive", "app-"+version)
	files, err := fs.Sub(payload, "payload")
	if err != nil {
		return err
	}
	if err := unpack(files, dir); err != nil {
		return err
	}
	launch := filepath.Join(dir, "launch.ps1")
	if _, err := os.Stat(launch); err != nil {
		return fmt.Errorf("this build holds no programs to start: %w", err)
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-WindowStyle", "Hidden", "-File", launch)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("run %s: %w", launch, err)
	}
	return nil
}

// unpack writes files under dir. A folder that holds the mark of a whole
// unpacking is left as it is, so programs that are running are not
// written over; the mark is written last, so an unpacking cut short is
// done again.
func unpack(files fs.FS, dir string) error {
	mark := filepath.Join(dir, unpacked)
	if _, err := os.Stat(mark); err == nil {
		return nil
	}
	err := fs.WalkDir(files, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		to := filepath.Join(dir, filepath.FromSlash(path))
		if d.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		b, err := fs.ReadFile(files, path)
		if err != nil {
			return err
		}
		return os.WriteFile(to, b, 0o755)
	})
	if err != nil {
		return fmt.Errorf("unpack into %s: %w", dir, err)
	}
	return os.WriteFile(mark, nil, 0o644)
}
