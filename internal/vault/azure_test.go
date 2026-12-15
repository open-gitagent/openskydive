// Tests for the Azure adapter, against a pretend Azure: its sign-in, a
// machine's metadata address and a Key Vault, answering as Azure does.

package vault_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/vault"
)

const (
	// signInHost and vaultHost are the hosts the adapter calls, besides
	// the machine's metadata address: Azure's sign-in and the vault.
	signInHost = "login.microsoftonline.com"
	vaultHost  = "acme.vault.azure.net"

	// token is the one token the pretend Azure gives.
	token = "eyJ0eXAi.pretend-token"
)

// appCredentials are an app registration's, as the pretend Azure knows
// them.
var appCredentials = vault.AzureSettings{Address: "https://" + vaultHost,
	TenantID: "tenant-1", ClientID: "client-1", ClientSecret: "s3cret~value"}

// pretendAzure answers as Azure's sign-in, a machine's metadata address and
// one Key Vault do, telling them apart by the host a call is for.
type pretendAzure struct {
	// identity is the client id of the machine's managed identity; "" for
	// a machine with none.
	identity string
	// allowed is whether the token may read the vault's secrets.
	allowed bool
	// garbled is whether Azure's sign-in answers 200 with a page that is
	// not JSON, as a broken proxy might.
	garbled bool
	// moved, when not "", is where the vault sends every call instead.
	moved   string
	secrets map[string]string

	mu    sync.Mutex
	calls []string // each call's host and path, in order
}

// newPretend is a pretend Azure that knows appCredentials, whose machine
// has the managed identity "identity-1", whose token may read, and whose
// vault holds two secrets.
func newPretend() *pretendAzure {
	return &pretendAzure{identity: "identity-1", allowed: true,
		secrets: map[string]string{"ebs-password": "Tr0ub4dor&3", "erp-pin": "4412"}}
}

// callsTo returns the paths of the calls made to host, in order.
func (p *pretendAzure) callsTo(host string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var paths []string
	for _, c := range p.calls {
		if h, path, _ := strings.Cut(c, " "); h == host {
			paths = append(paths, path)
		}
	}
	return paths
}

// ServeHTTP answers a call as its host would.
func (p *pretendAzure) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	p.calls = append(p.calls, r.Host+" "+r.URL.Path)
	p.mu.Unlock()
	switch r.Host {
	case signInHost:
		p.signIn(w, r)
	case metadataHost:
		p.metadata(w, r)
	case vaultHost:
		p.vault(w, r)
	default:
		http.Error(w, "no such host", http.StatusBadGateway)
	}
}

// signIn answers Azure's client-credentials grant: a token for an app it
// knows, asking for the vault's scope. Azure ends a description with its
// trace ids on lines of their own, or, as a real run showed, on the same
// line.
func (p *pretendAzure) signIn(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	switch {
	case p.garbled:
		w.Write([]byte("<html>Sign in</html>"))
	case r.Method != http.MethodPost || r.URL.Path != "/"+appCredentials.TenantID+"/oauth2/v2.0/token":
		answer(w, http.StatusBadRequest, map[string]string{"error": "invalid_request",
			"error_description": "AADSTS90002: Tenant '" + strings.Split(r.URL.Path, "/")[1] + "' not found. Trace ID: 1 Correlation ID: 2 Timestamp: 2026-11-15 21:57:44Z"})
	case r.Form.Get("client_id") != appCredentials.ClientID:
		answer(w, http.StatusBadRequest, map[string]string{"error": "unauthorized_client",
			"error_description": "AADSTS700016: Application with identifier '" + r.Form.Get("client_id") + "' was not found in the directory.\r\nTrace ID: 2"})
	case r.Form.Get("client_secret") != appCredentials.ClientSecret:
		answer(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client",
			"error_description": "AADSTS7000215: Invalid client secret provided.\r\nTrace ID: 3"})
	case r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("scope") != "https://vault.azure.net/.default":
		answer(w, http.StatusBadRequest, map[string]string{"error": "invalid_scope", "error_description": "AADSTS70011: The provided value for scope is not valid."})
	default:
		answer(w, http.StatusOK, map[string]any{"token_type": "Bearer", "expires_in": 3599, "access_token": token})
	}
}

// metadata answers as a machine's metadata address does: a token for its
// managed identity, asked for the vault with the Metadata header.
func (p *pretendAzure) metadata(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	switch {
	case r.Header.Get("Metadata") != "true":
		answer(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "error_description": "Required metadata header not specified"})
	case r.URL.Path != "/metadata/identity/oauth2/token" || q.Get("api-version") == "" || q.Get("resource") != "https://vault.azure.net":
		answer(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "error_description": "Invalid request"})
	case p.identity == "" || q.Has("client_id") && q.Get("client_id") != p.identity:
		answer(w, http.StatusBadRequest, map[string]string{"error": "invalid_request", "error_description": "Identity not found"})
	default:
		answer(w, http.StatusOK, map[string]string{"access_token": token, "expires_on": "1763251200", "resource": "https://vault.azure.net", "token_type": "Bearer"})
	}
}

// vault answers as a Key Vault does: a secret by its name, for the token,
// when the token may read.
func (p *pretendAzure) vault(w http.ResponseWriter, r *http.Request) {
	name, ok := strings.CutPrefix(r.URL.Path, "/secrets/")
	switch {
	case p.moved != "":
		http.Redirect(w, r, p.moved+r.URL.RequestURI(), http.StatusTemporaryRedirect)
	case r.Header.Get("Authorization") != "Bearer "+token:
		answer(w, http.StatusUnauthorized, keyVaultError("Unauthorized", "AKV10000: Request is missing a Bearer or PoP token.", ""))
	case !ok || r.URL.Query().Get("api-version") == "":
		answer(w, http.StatusBadRequest, keyVaultError("BadParameter", "The request URI contains an invalid name or version.", ""))
	case !p.allowed:
		answer(w, http.StatusForbidden, keyVaultError("Forbidden", "Caller is not authorized to perform action on resource.\r\nIf role assignments were changed recently, please observe propagation time.", "ForbiddenByRbac"))
	case p.secrets[name] == "":
		answer(w, http.StatusNotFound, keyVaultError("SecretNotFound", fmt.Sprintf("A secret with (name/id) %s was not found in this key vault.", name), ""))
	default:
		answer(w, http.StatusOK, map[string]any{"value": p.secrets[name], "id": "https://" + vaultHost + "/secrets/" + name + "/4f1c",
			"attributes": map[string]any{"enabled": true}})
	}
}

// keyVaultError is the body of a Key Vault's error answer.
func keyVaultError(code, message, inner string) map[string]any {
	e := map[string]any{"code": code, "message": message}
	if inner != "" {
		e["innererror"] = map[string]string{"code": inner}
	}
	return map[string]any{"error": e}
}

// answer writes status and body as JSON.
func answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

// azure starts p and returns the Azure adapter made from settings, sending
// its calls to p, with the hosts in down not answering.
func azure(t *testing.T, p *pretendAzure, settings vault.AzureSettings, down ...string) *vault.Azure {
	t.Helper()
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	send := toPretend{srv: srv, down: map[string]bool{}}
	for _, h := range down {
		send.down[h] = true
	}
	v, err := vault.NewAzure(settings, send)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// TestAReadWithAppCredentialsGivesEachSecret checks that the vault signs in
// once with the app's credentials and reads each named secret with the
// token it was given.
func TestAReadWithAppCredentialsGivesEachSecret(t *testing.T) {
	p := newPretend()
	got, err := azure(t, p, appCredentials).Read(context.Background(), []string{"ebs-password", "erp-pin"})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"ebs-password": "Tr0ub4dor&3", "erp-pin": "4412"}; !maps.Equal(got, want) {
		t.Errorf("read %v, want %v", got, want)
	}
	if n := len(p.callsTo(signInHost)); n != 1 {
		t.Errorf("signed in %d times, want once", n)
	}
}

// TestAReadWithTheManagedIdentityGivesEachSecret checks that, given no app
// credentials, the vault signs in as the machine's managed identity, the
// one the client id names when it names one, and reads with its token.
func TestAReadWithTheManagedIdentityGivesEachSecret(t *testing.T) {
	for _, id := range []string{"", "identity-1"} {
		p := newPretend()
		got, err := azure(t, p, vault.AzureSettings{Address: "https://" + vaultHost, ClientID: id}).Read(context.Background(), []string{"erp-pin"})
		if err != nil || got["erp-pin"] != "4412" {
			t.Errorf("client id %q: read %v, %v", id, got, err)
		}
		if n := len(p.callsTo(metadataHost)); n != 1 {
			t.Errorf("client id %q: asked the metadata address %d times, want once", id, n)
		}
	}
}

// TestSettingsThatCannotWorkAreRefused checks that the vault refuses, at
// start, an address the token should not go to and app credentials set
// only in part, saying which.
func TestSettingsThatCannotWorkAreRefused(t *testing.T) {
	address := "https://" + vaultHost
	for _, c := range []struct {
		settings vault.AzureSettings
		want     string
	}{
		{vault.AzureSettings{}, "the vault's address"},
		{vault.AzureSettings{Address: "https://acme vault\x7f"}, "the vault's address"},
		{vault.AzureSettings{Address: "http://" + vaultHost}, "the vault's address"},
		{vault.AzureSettings{Address: "https://acme.example.com"}, "the vault's address"},
		{vault.AzureSettings{Address: "https://acme.vault.azure.net.example.com"}, "the vault's address"},
		{vault.AzureSettings{Address: address + "/secrets"}, "the vault's address"},
		{vault.AzureSettings{Address: "https://user@" + vaultHost}, "the vault's address"},
		{vault.AzureSettings{Address: address, TenantID: "tenant-1", ClientID: "client-1"}, "client secret"},
		{vault.AzureSettings{Address: address, ClientID: "client-1", ClientSecret: "s3cret"}, "tenant id"},
		{vault.AzureSettings{Address: address, TenantID: "tenant-1", ClientSecret: "s3cret"}, "client id"},
	} {
		_, err := vault.NewAzure(c.settings, nil)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want an error naming %s", c.settings, err, c.want)
		}
		if err != nil && strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%+v: the error shows the client secret: %v", c.settings, err)
		}
	}
	if _, err := vault.NewAzure(vault.AzureSettings{Address: address + "/"}, nil); err != nil {
		t.Errorf("an address ending in / refused: %v", err)
	}
}

// TestEachFailureSaysWhatWentWrong checks that a read that fails says what
// it was doing and Azure's reason, on one line, naming the secret when the
// vault refused it, and never showing the token, the client secret or a
// value.
func TestEachFailureSaysWhatWentWrong(t *testing.T) {
	managed := vault.AzureSettings{Address: appCredentials.Address}
	with := func(change func(*vault.AzureSettings)) vault.AzureSettings {
		s := appCredentials
		change(&s)
		return s
	}
	for _, c := range []struct {
		why      string
		settings vault.AzureSettings
		pretend  func(*pretendAzure)
		down     string
		secret   string
		want     string
		is       error
	}{
		{why: "a wrong tenant", settings: with(func(s *vault.AzureSettings) { s.TenantID = "tenant-2" }),
			want: "sign in to Azure with the app's credentials: invalid_request: AADSTS90002: Tenant 'tenant-2' not found."},
		{why: "a wrong client id", settings: with(func(s *vault.AzureSettings) { s.ClientID = "client-2" }),
			want: "sign in to Azure with the app's credentials: unauthorized_client: AADSTS700016: Application with identifier 'client-2' was not found in the directory."},
		{why: "a wrong client secret", settings: with(func(s *vault.AzureSettings) { s.ClientSecret = "s3cret~old" }),
			want: "sign in to Azure with the app's credentials: invalid_client: AADSTS7000215: Invalid client secret provided."},
		{why: "a machine with no managed identity", settings: managed, pretend: func(p *pretendAzure) { p.identity = "" },
			want: "sign in with the machine's managed identity: invalid_request: Identity not found"},
		{why: "a machine that is not in Azure", settings: managed, down: metadataHost,
			want: "sign in with the machine's managed identity: no answer from the metadata address " +
				"(outside Azure, give the app's credentials): lookup 169.254.169.254: no such host"},
		{why: "a sign-in answer that is not Azure's", settings: appCredentials, pretend: func(p *pretendAzure) { p.garbled = true },
			want: "sign in to Azure with the app's credentials: read Azure's answer: invalid character '<' looking for beginning of value"},
		{why: "a vault not reached", settings: appCredentials, down: vaultHost,
			want: "reach the vault https://acme.vault.azure.net: lookup acme.vault.azure.net: no such host"},
		{why: "a token without the role", settings: appCredentials, pretend: func(p *pretendAzure) { p.allowed = false }, is: vault.ErrNoAccess,
			want: `secret "ebs-password": not allowed to read it: Forbidden (ForbiddenByRbac): Caller is not authorized to perform action on resource.`},
		{why: "no such secret", settings: appCredentials, secret: "erp-password", is: vault.ErrNotFound,
			want: `secret "erp-password": no such secret in the vault`},
	} {
		p := newPretend()
		if c.pretend != nil {
			c.pretend(p)
		}
		var down []string
		if c.down != "" {
			down = append(down, c.down)
		}
		secret := "erp-pin"
		if c.secret != "" {
			secret = c.secret
		}
		got, err := azure(t, p, c.settings, down...).Read(context.Background(), []string{"ebs-password", secret})
		if err == nil || err.Error() != c.want {
			t.Errorf("%s: read %v, %v\nwant the error %s", c.why, got, err, c.want)
			continue
		}
		if c.is != nil && !errors.Is(err, c.is) {
			t.Errorf("%s: %v is not %v", c.why, err, c.is)
		}
		hidesSecrets(t, c.why, err)
	}
}

// TestTheConnectionTestReadsNoSecret checks that the test signs in and asks
// the vault for a secret it does not hold: "not found" is a connection that
// works, while a refusal or a failed sign-in is an error that says why.
func TestTheConnectionTestReadsNoSecret(t *testing.T) {
	p := newPretend()
	if err := azure(t, p, appCredentials).Test(context.Background()); err != nil {
		t.Errorf("a vault that allows reads: %v", err)
	}
	for _, path := range p.callsTo(vaultHost) {
		if name, _ := strings.CutPrefix(path, "/secrets/"); p.secrets[name] != "" {
			t.Errorf("the test read the secret %q", name)
		}
	}
	if n := len(p.callsTo(vaultHost)); n != 1 {
		t.Errorf("the test asked the vault %d times, want once", n)
	}

	p = newPretend()
	p.allowed = false
	err := azure(t, p, appCredentials).Test(context.Background())
	if !errors.Is(err, vault.ErrNoAccess) {
		t.Errorf("a token without the role: %v, want %v", err, vault.ErrNoAccess)
	}
	hidesSecrets(t, "a token without the role", err)
	wrong := appCredentials
	wrong.ClientSecret = "s3cret~old"
	err = azure(t, newPretend(), wrong).Test(context.Background())
	if err == nil || !strings.Contains(err.Error(), "invalid_client") {
		t.Errorf("a wrong client secret: %v", err)
	}
	hidesSecrets(t, "a wrong client secret", err)
}

// TestTheTokenFollowsNoRedirect checks that a vault answering with a
// redirect is an error, and that the token is not sent on to where it
// points.
func TestTheTokenFollowsNoRedirect(t *testing.T) {
	p := newPretend()
	p.moved = "https://elsewhere.example.com"
	_, err := azure(t, p, appCredentials).Read(context.Background(), []string{"erp-pin"})
	if want := `secret "erp-pin": the vault answered 307 Temporary Redirect`; err == nil || err.Error() != want {
		t.Errorf("read: %v, want %s", err, want)
	}
	if calls := p.callsTo("elsewhere.example.com"); len(calls) > 0 {
		t.Errorf("the redirect was followed: %v", calls)
	}
	hidesSecrets(t, "a redirect", err)
}

// TestAboutSaysWhichVaultAndHowItSignsIn checks what the health check shows
// of a vault: its kind, its address and how it signs in, and no credential.
func TestAboutSaysWhichVaultAndHowItSignsIn(t *testing.T) {
	for _, c := range []struct {
		settings vault.AzureSettings
		want     protocol.Vault
	}{
		{appCredentials, protocol.Vault{Kind: "azure", Address: "https://acme.vault.azure.net", SignIn: protocol.SignInAppCredentials}},
		{vault.AzureSettings{Address: "https://acme.vault.azure.net/", ClientID: "identity-1"},
			protocol.Vault{Kind: "azure", Address: "https://acme.vault.azure.net", SignIn: protocol.SignInManagedIdentity}},
	} {
		v, err := vault.NewAzure(c.settings, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := v.About(); got != c.want {
			t.Errorf("%+v: about %+v, want %+v", c.settings, got, c.want)
		}
	}
}

// TestOnlyTheMetadataAddressSkipsTheProxy checks that, sent over the
// computer's network, Azure's sign-in goes through the computer's proxy,
// while the machine's metadata address, which no proxy can reach, does not.
//
// The reads run in a copy of the test program of its own, given the proxy
// in its environment: Go reads the proxy settings once in a program, so
// this program has read them already.
func TestOnlyTheMetadataAddressSkipsTheProxy(t *testing.T) {
	if os.Getenv("VAULT_TEST_PROXY") != "" {
		for _, settings := range []vault.AzureSettings{appCredentials, {Address: appCredentials.Address}} {
			v, err := vault.NewAzure(settings, nil)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			v.Read(ctx, []string{"erp-pin"})
			cancel()
		}
		return
	}
	var mu sync.Mutex
	var asked []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.Host)
		mu.Unlock()
		http.Error(w, "refused", http.StatusForbidden)
	}))
	defer proxy.Close()
	reads := exec.Command(os.Args[0], "-test.run=^TestOnlyTheMetadataAddressSkipsTheProxy$")
	reads.Env = append(os.Environ(), "VAULT_TEST_PROXY=1", "HTTP_PROXY="+proxy.URL, "HTTPS_PROXY="+proxy.URL, "NO_PROXY=")
	if out, err := reads.CombinedOutput(); err != nil {
		t.Fatalf("the reads: %v\n%s", err, out)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(asked, signInHost+":443") {
		t.Errorf("Azure's sign-in did not go through the proxy: it was asked for %v", asked)
	}
	for _, h := range asked {
		if strings.HasPrefix(h, metadataHost) {
			t.Errorf("the metadata address went through the proxy: %v", asked)
		}
	}
}
