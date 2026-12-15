// What the tests of every message share.

package protocol

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
)

// assertRoundTrip decodes the example file with decode and expects the value
// to encode back to the file's exact bytes.
func assertRoundTrip[T any](t *testing.T, file string, decode func([]byte) (T, error)) {
	t.Helper()
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	v, err := decode(want)
	if err != nil {
		t.Fatalf("decode %s: %v", file, err)
	}
	got, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if got = append(got, '\n'); !bytes.Equal(got, want) {
		t.Errorf("%s encoded back as:\n%s\nwant:\n%s", file, got, want)
	}
}
