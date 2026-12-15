// What both adapters share: the HTTP client they call their cloud with,
// the computer's network, the machine's metadata address, the test's
// made-up secret, and a failed call's reason in words.

package vault

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// metadataAddress is the machine's metadata address: on an Azure machine
// it gives a token for the machine's managed identity, on an EC2 machine
// its instance role's keys, and it never leaves the machine.
const metadataAddress = "169.254.169.254"

// maxAnswer is the most of a cloud's answer read: a secret is at most 64
// KB, which JSON may write several times longer.
const maxAnswer = 1 << 20

// newClient is the HTTP client a vault calls its cloud with, through send.
// It follows no redirect: a token or a signed request goes to the vault's
// own address and no other, and the clouds' vaults send none. A call that
// hangs gives up after 30 seconds, so a session never waits on the vault
// for ever.
func newClient(send http.RoundTripper) *http.Client {
	return &http.Client{Transport: send, Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// network sends calls over the computer's network, through its proxy when
// its environment names one (HTTPS_PROXY), except to the metadata address:
// that one only the machine itself answers, and a proxy cannot reach it.
func network() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = func(r *http.Request) (*url.URL, error) {
		if r.URL.Hostname() == metadataAddress {
			return nil, nil
		}
		return http.ProxyFromEnvironment(r)
	}
	return t
}

// testName is the secret Test asks for, which no vault should hold.
const testName = "commhead-connection-test"

// reason is a cloud's reason for an error, on one line: its code, the
// inner code when there is one, and the first line of its description,
// such as "Forbidden (ForbiddenByRbac): Caller is not authorized to perform
// action on resource." What follows is trace ids and times, on lines of
// their own or, from Azure's sign-in, on the same line after " Trace ID:".
func reason(code, inner, description string) string {
	if inner != "" {
		code += " (" + inner + ")"
	}
	line, _, _ := strings.Cut(description, "\n")
	line, _, _ = strings.Cut(line, " Trace ID:")
	if line = strings.TrimSpace(line); line != "" {
		return code + ": " + line
	}
	return code
}

// cause is the error of a call that got no answer, without the address the
// call was for, which the error's caller names better.
func cause(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}
