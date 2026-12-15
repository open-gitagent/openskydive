// Tests for the reply of the vault's connection test.

package protocol

import (
	"encoding/json"
	"testing"
)

// TestVaultTestExampleRoundTrips decodes the example reply of a vault's
// connection test and expects it to encode back to the same bytes.
func TestVaultTestExampleRoundTrips(t *testing.T) {
	assertRoundTrip(t, "testdata/vault-test.json", func(b []byte) (VaultTest, error) {
		var v VaultTest
		return v, json.Unmarshal(b, &v)
	})
}
