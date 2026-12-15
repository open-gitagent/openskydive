// What the install scripts must agree with: the browser extension the
// package ships, by the ids its manifest gives it.

package arch

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// chromeID is the id Chrome and Edge give an extension whose manifest
// holds key, its public key in base64: the first 16 bytes of the key's
// SHA-256, each hex digit written as a letter from a to p.
func chromeID(key string) (string, error) {
	der, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(der)
	var id strings.Builder
	for _, c := range hex.EncodeToString(sum[:16]) {
		v := c - '0'
		if c >= 'a' {
			v = c - 'a' + 10
		}
		id.WriteRune('a' + v)
	}
	return id.String(), nil
}

// TestChromeIDIsTheKeysAsChromeWorksItOut checks chromeID against a
// made-up key's id, worked out apart from it: the first 32 hex digits of
// the key's SHA-256, 0 to 9 becoming a to j and a to f becoming k to p.
func TestChromeIDIsTheKeysAsChromeWorksItOut(t *testing.T) {
	key := base64.StdEncoding.EncodeToString([]byte("a public key"))
	sum := sha256.Sum256([]byte("a public key"))
	want := strings.Map(func(r rune) rune {
		if r >= 'a' {
			return r - 'a' + 'k'
		}
		return r - '0' + 'a'
	}, hex.EncodeToString(sum[:16]))
	if got, err := chromeID(key); err != nil || got != want {
		t.Errorf("chromeID = %q, %v; want %q", got, err, want)
	}
}

// TestTheInstallsNameTheExtensionTheyShip checks that each install script
// lets the browsers start the driver for the extension the package ships
// and no other: Chrome's and Edge's by the id its key gives it, Firefox's
// by the id its manifest names. A key changed without the scripts would
// leave every installed host refusing the extension.
func TestTheInstallsNameTheExtensionTheyShip(t *testing.T) {
	root := filepath.Join("..", "..")
	b, err := os.ReadFile(filepath.Join(root, "extension", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Key      string `json:"key"`
		Settings struct {
			Gecko struct {
				ID string `json:"id"`
			} `json:"gecko"`
		} `json:"browser_specific_settings"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("the manifest: %v", err)
	}
	id, err := chromeID(m.Key)
	if err != nil || m.Settings.Gecko.ID == "" {
		t.Fatalf("the manifest's key %v, its Firefox id %q", err, m.Settings.Gecko.ID)
	}
	for _, script := range []string{"install.sh", "install.ps1"} {
		b, err := os.ReadFile(filepath.Join(root, "deploy", "release", script))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"chrome-extension://" + id + "/", `"` + m.Settings.Gecko.ID + `"`} {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s does not name %s", script, want)
			}
		}
	}
}
