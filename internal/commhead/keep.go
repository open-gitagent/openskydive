// Writing the files Comm Head keeps on the computer, readable by its own
// user alone: the Console's settings and the vault's, and its certificate,
// kept for the next start; and the agent's folder.

package commhead

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// writeFile writes content to file, making its folders first; only the
// user Comm Head runs as reads them.
func writeFile(file, content string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(content), 0o600)
}

// keepJSON writes v to file as JSON, for the next start, unless file is
// "", as keepFile does.
func keepJSON(file string, v any) error {
	if file == "" {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return keepFile(file, b)
}

// keepFile writes b to file, for the next start: first to a file beside
// it, then renamed over it, so a crash never leaves half a file. Only the
// user Comm Head runs as reads it.
func keepFile(file string, b []byte) error {
	next := file + ".next"
	if err := writeFile(next, string(b)); err != nil {
		return err
	}
	return os.Rename(next, file)
}
