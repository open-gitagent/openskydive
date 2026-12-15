// The Azure Key Vault adapter: signing in to Azure, then reading secrets
// with Key Vault's REST API.

package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// AzureSettings are how Comm Head reaches its Azure Key Vault, as set on
// the computer.
type AzureSettings struct {
	// Address is the vault's, such as "https://acme.vault.azure.net".
	Address string
	// TenantID, ClientID and ClientSecret are an app registration's
	// credentials. Without a tenant and a client secret, Comm Head signs in
	// as the machine's managed identity, ClientID choosing which one when
	// the machine has several.
	TenantID, ClientID, ClientSecret string
}

// Azure is a vault in Azure Key Vault.
type Azure struct {
	address string
	signIn  string // how it signs in, as About says it
	client  *http.Client
	// token signs in and returns a token the vault takes.
	token func(ctx context.Context) (string, error)
}

// NewAzure returns the Azure Key Vault that settings name. Its calls go
// through send, or over the computer's network when send is nil.
//
// It refuses settings that cannot work: an address the token must not go
// to, and app credentials set only in part, which would otherwise sign in
// as the machine without saying so.
func NewAzure(settings AzureSettings, send http.RoundTripper) (*Azure, error) {
	address, err := protocol.AzureVaultAddress(settings.Address)
	if err != nil {
		return nil, err
	}
	if send == nil {
		send = network()
	}
	a := &Azure{address: address, client: newClient(send)}
	switch s := settings; {
	case s.TenantID == "" && s.ClientSecret == "":
		a.signIn, a.token = protocol.SignInManagedIdentity, a.managedIdentity(s.ClientID)
	case s.TenantID == "":
		return nil, errors.New("app credentials need a tenant id as well as a client secret")
	case s.ClientSecret == "":
		return nil, errors.New("app credentials need a client secret as well as a tenant id")
	case s.ClientID == "":
		return nil, errors.New("app credentials need the app registration's client id")
	default:
		a.signIn, a.token = protocol.SignInAppCredentials, a.appCredentials(s.TenantID, s.ClientID, s.ClientSecret)
	}
	return a, nil
}

// About says which vault it is and how Comm Head signs in to it, for the
// health check.
func (a *Azure) About() protocol.Vault {
	return protocol.Vault{Kind: protocol.VaultAzure, Address: a.address, SignIn: a.signIn}
}

// Read signs in once and reads each named secret.
func (a *Azure) Read(ctx context.Context, names []string) (map[string]string, error) {
	token, err := a.token(ctx)
	if err != nil {
		return nil, err
	}
	values := make(map[string]string, len(names))
	for _, name := range names {
		v, err := a.secret(ctx, token, name)
		if err != nil {
			return nil, err
		}
		values[name] = v
	}
	return values, nil
}

// Test signs in and asks the vault for a secret it does not hold: its "not
// found" shows that the sign-in works, the vault answers, and it lets this
// computer read. Nothing is read back, or kept should a vault hold one by
// that name.
func (a *Azure) Test(ctx context.Context) error {
	token, err := a.token(ctx)
	if err != nil {
		return err
	}
	if _, err := a.secret(ctx, token, testName); err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	return nil
}

// appCredentials signs in as an app registration, with Azure's
// client-credentials grant, for a token to the vault.
func (a *Azure) appCredentials(tenant, id, secret string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		form := url.Values{
			"grant_type":    {"client_credentials"},
			"client_id":     {id},
			"client_secret": {secret},
			"scope":         {"https://vault.azure.net/.default"},
		}
		const what = "sign in to Azure with the app's credentials"
		req, err := http.NewRequestWithContext(ctx, http.MethodPost,
			"https://login.microsoftonline.com/"+url.PathEscape(tenant)+"/oauth2/v2.0/token", strings.NewReader(form.Encode()))
		if err != nil {
			return "", fmt.Errorf("%s: %w", what, err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return a.ask(req, what, "")
	}
}

// managedIdentity signs in as the machine itself, at its metadata address,
// for a token to the vault; id chooses which of its identities when it is
// not "".
func (a *Azure) managedIdentity(id string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		// The address answers at once on an Azure machine, and never on
		// another.
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		q := url.Values{"api-version": {"2018-02-01"}, "resource": {"https://vault.azure.net"}}
		if id != "" {
			q.Set("client_id", id)
		}
		const what = "sign in with the machine's managed identity"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+metadataAddress+"/metadata/identity/oauth2/token?"+q.Encode(), nil)
		if err != nil {
			return "", fmt.Errorf("%s: %w", what, err)
		}
		req.Header.Set("Metadata", "true")
		// No answer usually means a computer outside Azure, set up as if
		// it were in it.
		return a.ask(req, what, "no answer from the metadata address (outside Azure, give the app's credentials)")
	}
}

// ask sends a sign-in request and reads the token from its answer. what
// says what was being done, and unanswered, when not "", what to tell a
// person when no answer comes, for its errors.
func (a *Azure) ask(req *http.Request, what, unanswered string) (string, error) {
	res, err := a.client.Do(req)
	switch {
	case err != nil && unanswered != "":
		return "", fmt.Errorf("%s: %s: %w", what, unanswered, cause(err))
	case err != nil:
		return "", fmt.Errorf("%s: %w", what, cause(err))
	}
	defer res.Body.Close()
	var t struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	// An error answer that is not Azure's JSON, such as a proxy's page, is
	// told by its status alone.
	err = json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&t)
	switch {
	case res.StatusCode == http.StatusOK && err != nil:
		return "", fmt.Errorf("%s: read Azure's answer: %w", what, err)
	case res.StatusCode == http.StatusOK && t.AccessToken != "":
		return t.AccessToken, nil
	case t.Error != "":
		return "", fmt.Errorf("%s: %s", what, reason(t.Error, "", t.Description))
	default:
		return "", fmt.Errorf("%s: Azure answered %s with no token", what, res.Status)
	}
}

// secret reads the secret named name with token. A secret the vault does
// not hold, or would not give, is told apart (ErrNotFound, ErrNoAccess).
func (a *Azure) secret(ctx context.Context, token, name string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.address+"/secrets/"+url.PathEscape(name)+"?api-version=7.4", nil)
	if err != nil {
		return "", fmt.Errorf("secret %q: %w", name, err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := a.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("reach the vault %s: %w", a.address, cause(err))
	}
	defer res.Body.Close()
	var s struct {
		Value string `json:"value"`
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Inner   struct {
				Code string `json:"code"`
			} `json:"innererror"`
		} `json:"error"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&s)
	why := reason(s.Error.Code, s.Error.Inner.Code, s.Error.Message)
	switch {
	case res.StatusCode == http.StatusOK && err != nil:
		return "", fmt.Errorf("secret %q: read the vault's answer: %w", name, err)
	case res.StatusCode == http.StatusOK:
		return s.Value, nil
	case res.StatusCode == http.StatusNotFound:
		return "", fmt.Errorf("secret %q: %w", name, ErrNotFound)
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return "", fmt.Errorf("secret %q: %w: %s", name, ErrNoAccess, why)
	case why != "":
		return "", fmt.Errorf("secret %q: the vault answered %s: %s", name, res.Status, why)
	default:
		return "", fmt.Errorf("secret %q: the vault answered %s", name, res.Status)
	}
}
