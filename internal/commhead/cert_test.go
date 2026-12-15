// Tests for Comm Head's own certificate: made once, kept, and refused
// when half of it is gone.

package commhead

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// certFiles returns where a test keeps Comm Head's certificate and key.
func certFiles(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	return filepath.Join(dir, "commhead.crt"), filepath.Join(dir, "commhead.key")
}

// TestCommHeadsCertificateIsMadeOnceAndKept checks that the first ask
// makes the certificate and its key, and every later ask finds the same
// one: its fingerprint, 64 lower-case hex digits, does not change.
func TestCommHeadsCertificateIsMadeOnceAndKept(t *testing.T) {
	cert, key := certFiles(t)
	first, err := Fingerprint(cert, key)
	if err != nil || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(first) {
		t.Fatalf("fingerprint %q, %v", first, err)
	}
	again, err := Fingerprint(cert, key)
	if err != nil || again != first {
		t.Errorf("asked again: %q, %v; want %q", again, err, first)
	}
	if _, fp, err := certificate(cert, key); err != nil || fp != first {
		t.Errorf("as Serve loads it: %q, %v; want %q", fp, err, first)
	}
}

// TestACertificateHalfGoneIsRefused checks that a certificate whose key
// is gone, or a key whose certificate is, is refused, saying what to do,
// and never quietly replaced: a new one would change the fingerprint the
// Console checks.
func TestACertificateHalfGoneIsRefused(t *testing.T) {
	for _, gone := range []int{0, 1} {
		cert, key := certFiles(t)
		if _, err := Fingerprint(cert, key); err != nil {
			t.Fatal(err)
		}
		os.Remove([]string{cert, key}[gone])
		if _, err := Fingerprint(cert, key); err == nil || !strings.Contains(err.Error(), "remove both") {
			t.Errorf("with %s gone: %v", []string{"the certificate", "the key"}[gone], err)
		}
		if _, err := os.Stat([]string{cert, key}[gone]); err == nil {
			t.Errorf("a new %s was made", []string{"certificate", "key"}[gone])
		}
	}
}
