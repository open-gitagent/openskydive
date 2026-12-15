// Tests for the files of Comm Head's certificate on macOS and Linux,
// whose file modes say who may read them.

//go:build !windows

package commhead

import (
	"os"
	"testing"
)

// TestCommHeadsKeyIsReadByItsUserAlone checks that the certificate and its
// key are written readable by Comm Head's own user alone.
func TestCommHeadsKeyIsReadByItsUserAlone(t *testing.T) {
	cert, key := certFiles(t)
	if _, err := Fingerprint(cert, key); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{cert, key} {
		fi, err := os.Stat(file)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, want 0600", file, fi.Mode().Perm())
		}
	}
}
