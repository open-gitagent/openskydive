// What the tests of both adapters share: sending every call to a pretend
// cloud, and checking that an error shows nothing secret.

package vault_test

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// metadataHost is the machine's metadata address, which both adapters
// call on their cloud's machines.
const metadataHost = "169.254.169.254"

// toPretend sends every call to a pretend cloud's server, keeping the host
// it was for, as though that server were all of the cloud. A call to a
// host in down fails as one to a name nobody answers does.
type toPretend struct {
	srv  *httptest.Server
	down map[string]bool
}

// RoundTrip sends r to the server.
func (t toPretend) RoundTrip(r *http.Request) (*http.Response, error) {
	if t.down[r.URL.Hostname()] {
		return nil, &net.DNSError{Err: "no such host", Name: r.URL.Hostname(), IsNotFound: true}
	}
	r = r.Clone(r.Context())
	r.Host = r.URL.Host
	r.URL.Scheme, r.URL.Host = "http", t.srv.Listener.Addr().String()
	return http.DefaultTransport.RoundTrip(r)
}

// hidesSecrets fails the test when err shows a token, a client secret, an
// AWS secret key or session token, or a secret's value.
func hidesSecrets(t *testing.T, why string, err error) {
	t.Helper()
	for _, hidden := range []string{token, appCredentials.ClientSecret, secretKey, roleSecret, roleToken, imdsToken, "Tr0ub4dor&3", "4412"} {
		if err != nil && strings.Contains(err.Error(), hidden) {
			t.Errorf("%s: the error shows %q: %v", why, hidden, err)
		}
	}
}
