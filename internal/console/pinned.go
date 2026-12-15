// Reaching a computer's Comm Head: over https, the certificate it
// presents checked against the one pinned for it, never at a link-local
// or cloud metadata address, and never following a redirect.

package console

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"sync"
	"syscall"

	"github.com/open-gitagent/openskydive/internal/computers"
)

// clients are the clients that reach Comm Heads, one for each pinned
// certificate, kept so their connections are used again.
var clients sync.Map // pin to *http.Client

// clientFor is the client that reaches computer c's Comm Head, over https
// only, taking only the certificate pinned for c (computers.Computer's
// CertSHA256): Comm Head's own, which no authority signs, so the pin is
// what proves it is that Comm Head. It follows no redirect, which would
// take the computer's access token to another address.
func clientFor(c computers.Computer) (*http.Client, error) {
	u, err := url.Parse(c.Address)
	switch {
	case err != nil || u.Scheme != "https":
		// Kept before Comm Head served only https.
		return nil, errors.New("the computer's address is not https: change it to its Comm Head's https address and fingerprint")
	case c.CertSHA256 == "":
		return nil, errors.New("the computer has no certificate pinned: change it, giving its Comm Head's fingerprint")
	}
	pin := c.CertSHA256
	if client, ok := clients.Load(pin); ok {
		return client.(*http.Client), nil
	}
	transport := &http.Transport{DialContext: dialer().DialContext, TLSHandshakeTimeout: healthLimit, ForceAttemptHTTP2: true,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			// The certificate is checked against the pin below, not
			// against an authority, which never signed it.
			InsecureSkipVerify: true,
			VerifyConnection: func(cs tls.ConnectionState) error {
				if len(cs.PeerCertificates) == 0 || fingerprint(cs.PeerCertificates[0].Raw) != pin {
					return errPinMismatch
				}
				return nil
			},
		},
	}
	client := &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	kept, _ := clients.LoadOrStore(pin, client)
	return kept.(*http.Client), nil
}

// errPinMismatch is the error of a Comm Head presenting another
// certificate than the one pinned for its computer.
var errPinMismatch = errors.New("the computer's Comm Head presented another certificate than the one pinned for it: " +
	"if it was set up again, check its fingerprint (commhead fingerprint) and give it to the Console")

// errNotSent is the error of a call that never reached Comm Head, so
// nothing was sent: the computer's client refused it, the connection was
// refused, or the certificate was not the pinned one. A session sent so
// was surely not taken, unlike one whose answer was lost.
var errNotSent = errors.New("nothing was sent to the computer's Comm Head")

// doCommHead sends req to computer c's Comm Head through its client. An
// error before anything was sent is errNotSent.
func doCommHead(c computers.Computer, req *http.Request) (*http.Response, error) {
	client, err := clientFor(c)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errNotSent, err)
	}
	res, err := client.Do(req)
	var op *net.OpError
	switch {
	case errors.Is(err, errPinMismatch):
		return nil, fmt.Errorf("%w: %w", errNotSent, err)
	case errors.As(err, &op) && op.Op == "dial":
		return nil, fmt.Errorf("%w: %w: %w", errNotSent, errNotReached, err)
	}
	return res, err
}

// dialer connects to Comm Heads, but to no link-local or cloud metadata
// address, whatever a computer's name resolves to (computers.Forbidden).
func dialer() *net.Dialer {
	return &net.Dialer{Timeout: healthLimit, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if computers.Forbidden(host) {
			return fmt.Errorf("the computer's address resolves to %s, a link-local or cloud metadata address", host)
		}
		return nil
	}}
}

// fingerprint is a certificate's fingerprint, as Comm Head prints it:
// lowercase hex of the SHA-256 of its DER.
func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// presented is the fingerprint of the certificate the Comm Head at
// address, an https address CheckAddress took, presents now, for a person
// who gave none to pin and to compare with what commhead fingerprint
// prints on the computer. A certificate that cannot be read is answered
// with no detail of the connection, which would tell a caller what
// listens where; lg logs it.
func presented(ctx context.Context, address string, lg *log.Logger) (string, error) {
	cannot := &commHeadFailed{fmt.Errorf("%w to read its certificate: give its fingerprint (commhead fingerprint prints it)", errNotReached)}
	u, err := url.Parse(address)
	if err != nil {
		return "", cannot
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "443")
	}
	ctx, cancel := context.WithTimeout(ctx, healthLimit)
	defer cancel()
	d := &tls.Dialer{NetDialer: dialer(), Config: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}} // pinned, not checked
	conn, err := d.DialContext(ctx, "tcp", host)
	if err != nil {
		lg.Printf("read the certificate at %s: %v", address, err)
		return "", cannot
	}
	defer conn.Close()
	certs := conn.(*tls.Conn).ConnectionState().PeerCertificates
	if len(certs) == 0 {
		lg.Printf("read the certificate at %s: none presented", address)
		return "", cannot
	}
	return fingerprint(certs[0].Raw), nil
}
