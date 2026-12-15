// Tests for the registry's rules that the Console's routes cannot reach
// on their own: what a change does to a computer's token and last health
// check, and a health check of a computer changed while it waited.

package computers_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/store"
)

// ready answers as a Comm Head that can take a session.
func ready(context.Context, computers.Computer) (protocol.Health, error) {
	return protocol.Health{Protocols: []int{protocol.Version}, Driver: protocol.StateRunning}, nil
}

// TestANewAddressNeedsItsOwnToken checks that a change of address without
// a token drops the old one, which was another Comm Head's; that a change
// of address with a token takes it; and that either drops the last health
// check.
func TestANewAddressNeedsItsOwnToken(t *testing.T) {
	r := computers.NewRegistry(store.NewMemory())
	ctx := context.Background()
	c, err := r.Add(ctx, computers.Computer{Name: "A", Address: "https://127.0.0.59:8443", CertSHA256: pin, AccessToken: "s3cret"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.CheckHealth(ctx, c.ID, ready); err != nil {
		t.Fatal(err)
	}
	moved, err := r.Update(ctx, c.ID, "A", "https://127.0.0.60:8443", nil, &pinned)
	if err != nil || moved.AccessToken != "" || moved.LastHealthCheck != nil {
		t.Errorf("moved without a token: %+v, %v; want no token and no health check", moved, err)
	}
	token := " n3w\n"
	again, err := r.Update(ctx, c.ID, "A", "https://127.0.0.61:8443", &token, &pinned)
	if err != nil || again.AccessToken != "n3w" {
		t.Errorf("moved with a token: %+v, %v; want the token, trimmed", again, err)
	}
	same, err := r.Update(ctx, c.ID, "B", "https://127.0.0.61:8443", nil, &pinned)
	if err != nil || same.AccessToken != "n3w" {
		t.Errorf("renamed: %+v, %v; want the token kept", same, err)
	}
}

// TestAHealthCheckOfAComputerChangedMeanwhileIsNotKept checks that a
// health check whose computer was removed while it waited is not found,
// and that one whose computer got another address meanwhile is answered
// but not kept.
func TestAHealthCheckOfAComputerChangedMeanwhileIsNotKept(t *testing.T) {
	r := computers.NewRegistry(store.NewMemory())
	ctx := context.Background()
	c, _ := r.Add(ctx, computers.Computer{Name: "A", Address: "https://127.0.0.59:8443", CertSHA256: pin})
	removing := func(ctx context.Context, c computers.Computer) (protocol.Health, error) {
		r.Remove(ctx, c.ID)
		return ready(ctx, c)
	}
	if _, err := r.CheckHealth(ctx, c.ID, removing); !errors.Is(err, computers.ErrNotFound) {
		t.Errorf("a computer removed while it was checked: %v", err)
	}
	c, _ = r.Add(ctx, computers.Computer{Name: "B", Address: "https://127.0.0.59:8443", CertSHA256: pin})
	moving := func(ctx context.Context, c computers.Computer) (protocol.Health, error) {
		r.Update(ctx, c.ID, "B", "https://127.0.0.62:8443", nil, &pinned)
		return ready(ctx, c)
	}
	hc, err := r.CheckHealth(ctx, c.ID, moving)
	if err != nil || hc.Health == nil {
		t.Fatalf("a computer moved while it was checked: %+v, %v", hc, err)
	}
	if now, _ := r.Get(ctx, c.ID); now.LastHealthCheck != nil {
		t.Errorf("the old address's health check was kept: %+v", now.LastHealthCheck)
	}
}

// TestAVaultIsSetWithNothingSecret checks that a computer's vault is kept
// as given when it is whole, taken away with no kind, and refused when it
// lacks what its kind needs: an Azure vault's https address, an AWS
// vault's region, a tenant for an Azure key, a known way to sign in; and
// an address or region Comm Head itself would refuse.
func TestAVaultIsSetWithNothingSecret(t *testing.T) {
	ctx := context.Background()
	r := computers.NewRegistry(store.NewMemory())
	c, err := r.Add(ctx, computers.Computer{Name: "Finance AVD", Address: "https://127.0.0.5:8443", CertSHA256: pin})
	if err != nil {
		t.Fatal(err)
	}
	aws := protocol.VaultSettings{Kind: "aws", Region: "eu-west-1", SignIn: "identity"}
	got, err := r.SetVault(ctx, c.ID, &aws)
	if err != nil || got.Vault == nil || *got.Vault != aws {
		t.Fatalf("set %+v: %+v, %v", aws, got.Vault, err)
	}
	if kept, _ := r.Get(ctx, c.ID); kept.Vault == nil || *kept.Vault != aws {
		t.Errorf("kept %+v", kept.Vault)
	}
	for _, v := range []protocol.VaultSettings{
		{Kind: "azure", Address: "http://finance.vault.azure.net", SignIn: "identity"},
		{Kind: "azure", Address: "https://example.com", SignIn: "identity"},
		{Kind: "azure", Address: "https://finance.vault.azure.net/secrets", SignIn: "identity"},
		{Kind: "azure", Address: "https://finance.vault.azure.net:8443", SignIn: "identity"},
		{Kind: "aws", Region: "cn-north-1", SignIn: "identity"},
		{Kind: "azure", Address: "https://finance.vault.azure.net", SignIn: "key", ClientID: "app-1"},
		{Kind: "aws", Region: "Ireland", SignIn: "identity"},
		{Kind: "aws", Region: "eu-west-1", SignIn: "password"},
		{Kind: "gcp", SignIn: "identity"},
	} {
		if _, err := r.SetVault(ctx, c.ID, &v); err == nil {
			t.Errorf("%+v was taken", v)
		}
	}
	if got, err := r.SetVault(ctx, c.ID, &protocol.VaultSettings{}); err != nil || got.Vault != nil {
		t.Errorf("a vault taken away: %+v, %v", got.Vault, err)
	}
}

// pin is a certificate's fingerprint, as Comm Head prints it.
const pin = "3f7a0c1e9b2d4f6a8c0e2b4d6f8a1c3e5b7d9f0a2c4e6b8d0f1a3c5e7b9d2f4a"

// pinned is pin, for a change that gives it.
var pinned = pin

// TestAComputerIsReachedOverTLSWithItsCertificatePinned checks the
// address rules: https with the fingerprint of the certificate its Comm
// Head presents, written in capitals or with colons as some tools print
// it, kept as lowercase hex; never http, as Comm Head serves only https, even to this
// computer itself; and never a link-local or cloud metadata address, which
// would reach the machine's own credentials rather than a Comm Head.
func TestAComputerIsReachedOverTLSWithItsCertificatePinned(t *testing.T) {
	r := computers.NewRegistry(store.NewMemory())
	ctx := context.Background()
	colons := ""
	for i := 0; i < len(pin); i += 2 {
		if i > 0 {
			colons += ":"
		}
		colons += pin[i : i+2]
	}
	for i, fp := range []string{pin, colons, strings.ToUpper(pin)} {
		c, err := r.Add(ctx, computers.Computer{Name: fmt.Sprint("TLS ", i), Address: "https://10.0.0.59:8443", CertSHA256: fp})
		if err != nil || c.CertSHA256 != pin {
			t.Errorf("https with %q: %+v, %v", fp, c, err)
		}
	}
	for _, c := range []computers.Computer{
		{Name: "no pin", Address: "https://10.0.0.59:8443"},
		{Name: "short pin", Address: "https://10.0.0.59:8443", CertSHA256: "3f7a"},
		{Name: "http on the network", Address: "http://10.0.0.59:8080"},
		{Name: "http with a pin", Address: "http://127.0.0.1:8080", CertSHA256: pin},
		{Name: "link-local", Address: "https://169.254.10.1:8443", CertSHA256: pin},
		{Name: "metadata", Address: "https://169.254.169.254", CertSHA256: pin},
		{Name: "metadata name", Address: "https://metadata.google.internal", CertSHA256: pin},
		{Name: "alibaba metadata", Address: "https://100.100.100.200", CertSHA256: pin},
		{Name: "ipv6 link-local", Address: "https://[fe80::1]:8443", CertSHA256: pin},
		{Name: "every address", Address: "https://0.0.0.0:8443", CertSHA256: pin},
	} {
		if _, err := r.Add(ctx, c); !errors.Is(err, computers.ErrRule) {
			t.Errorf("%s (%s): %v; want it refused", c.Name, c.Address, err)
		}
	}
	if _, err := r.Add(ctx, computers.Computer{Name: "here", Address: "http://localhost:8080"}); !errors.Is(err, computers.ErrRule) {
		t.Errorf("http to this computer: %v; want it refused, as Comm Head serves only https", err)
	}
}

// TestANewAddressOrCertificatePausesTheTriggers checks that a computer
// whose address or certificate changes has its triggers paused until a
// person confirms it, as records sent to a computer someone repointed
// would carry their fields there; that a rename pauses nothing; and that
// a new certificate at the same address is pinned.
func TestANewAddressOrCertificatePausesTheTriggers(t *testing.T) {
	r := computers.NewRegistry(store.NewMemory())
	ctx := context.Background()
	c, err := r.Add(ctx, computers.Computer{Name: "A", Address: "https://10.0.0.59:8443", CertSHA256: pin})
	if err != nil || c.Paused {
		t.Fatalf("added: %+v, %v", c, err)
	}
	if renamed, err := r.Update(ctx, c.ID, "B", "https://10.0.0.59:8443", nil, nil); err != nil || renamed.Paused || renamed.CertSHA256 != pin {
		t.Errorf("renamed: %+v, %v", renamed, err)
	}
	other := strings.Repeat("ab", 32)
	repinned, err := r.Update(ctx, c.ID, "B", "https://10.0.0.59:8443", nil, &other)
	if err != nil || !repinned.Paused || repinned.CertSHA256 != other {
		t.Errorf("a new certificate: %+v, %v", repinned, err)
	}
	confirmed, err := r.Confirm(ctx, c.ID)
	if err != nil || confirmed.Paused {
		t.Errorf("confirmed: %+v, %v", confirmed, err)
	}
	if _, err := r.Update(ctx, c.ID, "B", "https://10.0.0.60:8443", nil, nil); !errors.Is(err, computers.ErrRule) {
		t.Errorf("a new https address with no certificate: %v", err)
	}
	moved, err := r.Update(ctx, c.ID, "B", "https://10.0.0.60:8443", nil, &other)
	if err != nil || !moved.Paused {
		t.Errorf("moved: %+v, %v", moved, err)
	}
	if _, err := r.Confirm(ctx, "c_nothere"); !errors.Is(err, computers.ErrNotFound) {
		t.Errorf("confirm a computer not there: %v", err)
	}
}
