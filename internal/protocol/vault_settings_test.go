// Tests for a computer's vault settings as the Console sends them.

package protocol

import (
	"strings"
	"testing"
)

// TestVaultSettingsAreReadStrictly checks that whole settings of each kind
// are taken, and that settings lacking what their kind needs, a way to sign
// in that is not one, a field for a key, or an address Comm Head would not
// reach are refused.
func TestVaultSettingsAreReadStrictly(t *testing.T) {
	for _, c := range []struct {
		body string
		ok   bool
	}{
		{`{"kind": "aws", "region": "eu-west-1", "sign_in": "identity"}`, true},
		{`{"kind": "azure", "address": "https://finance.vault.azure.net", "sign_in": "identity"}`, true},
		{`{"kind": "azure", "address": "https://finance.vault.azure.net", "tenant_id": "t", "client_id": "c", "sign_in": "key"}`, true},
		{`{"kind": "azure", "address": "https://finance.vault.azure.net", "sign_in": "key"}`, false},
		{`{"kind": "azure", "address": "https://example.com", "sign_in": "identity"}`, false},
		{`{"kind": "aws", "region": "cn-north-1", "sign_in": "identity"}`, false},
		{`{"kind": "aws", "region": "eu-west-1", "sign_in": "password"}`, false},
		{`{"kind": "aws", "region": "eu-west-1", "sign_in": "key", "secret_access_key": "s3cret"}`, false},
		{`{"kind": "gcp", "sign_in": "identity"}`, false},
		{`{"kind": ""}`, true},
		{`{"kind": "", "region": "eu-west-1"}`, false},
	} {
		if _, err := DecodeVaultSettings(strings.NewReader(c.body)); (err == nil) != c.ok {
			t.Errorf("%.70s: %v", c.body, err)
		}
	}
}
