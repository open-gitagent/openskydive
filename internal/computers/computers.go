// The computers the Console knows, and what each one's last health check
// found.

// Package computers keeps the computers the Console knows: each one's
// name, its Comm Head's address and access token, and its last health
// check. It knows nothing of HTTP or SQL: the call that asks a Comm Head
// for its health is given to it, and so is the Store that keeps them.
package computers

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

var (
	// ErrNotFound is the error for an id no computer has.
	ErrNotFound = errors.New("no such computer")
	// ErrRule is the error of a computer that breaks a rule: a blank name,
	// or an address that is not a Comm Head's.
	ErrRule = errors.New("the computer breaks a rule")
	// ErrNameTaken is the error of a name another computer has.
	ErrNameTaken = errors.New("another computer has this name")
)

// Computer is one computer the Console can send sessions to.
type Computer struct {
	ID   string
	Name string
	// Address is its Comm Head's address, such as "https://10.0.0.59:8443".
	Address string
	// AccessToken is its Comm Head's access token. It never leaves the
	// Console but to that Comm Head.
	AccessToken string
	// LastHealthCheck is its last health check; nil before the first.
	LastHealthCheck *HealthCheck
	// Vault is how its Comm Head reaches the vault its secrets are in; nil
	// for none.
	Vault *protocol.VaultSettings
	// CertSHA256 is the fingerprint of the certificate its Comm Head
	// presents, lowercase hex of the SHA-256 of the certificate's DER: a
	// call that meets another certificate is refused.
	CertSHA256 string
	// Paused says its triggers wait for a person to confirm it, as its
	// address or certificate changed: records sent to a computer someone
	// repointed would take their fields there.
	Paused bool
}

// HealthCheck is what asking a computer's Comm Head for its health found.
type HealthCheck struct {
	At time.Time
	// Health is what Comm Head answered; nil when it gave no health.
	Health *protocol.Health
	// Problem is why the computer cannot take a session; "" when it can.
	Problem string
}

// HealthCall asks computer c's Comm Head for its health, at its address,
// with its access token and pinned certificate. Its error says, in words a
// person reads, why it got no health: "the computer's Comm Head refused the
// access token".
type HealthCall func(ctx context.Context, c Computer) (protocol.Health, error)

// Store keeps the computers: in the Console's database, or in memory
// (internal/store). GetComputer and DeleteComputer answer ErrNotFound for
// an id no computer has; PutComputer adds a computer or replaces the one
// with its id, and answers ErrNameTaken when another has its name, in any
// capitals.
type Store interface {
	ListComputers(ctx context.Context) ([]Computer, error)
	GetComputer(ctx context.Context, id string) (Computer, error)
	PutComputer(ctx context.Context, c Computer) error
	DeleteComputer(ctx context.Context, id string) error
}

// Registry keeps the computers by its rules, in a Store.
type Registry struct {
	// mu makes each change one at a time, so a name is checked and kept
	// together.
	mu    sync.Mutex
	store Store
}

// NewRegistry returns a registry keeping its computers in s.
func NewRegistry(s Store) *Registry {
	return &Registry{store: s}
}

// Add adds a computer with c's name, address, certificate and access
// token under a new id, and returns it.
func (r *Registry) Add(ctx context.Context, c Computer) (Computer, error) {
	name, address, err := valid(c.Name, c.Address)
	if err != nil {
		return Computer{}, err
	}
	cert, err := pinned(c.CertSHA256)
	if err != nil {
		return Computer{}, err
	}
	added := Computer{ID: newID(), Name: name, Address: address, AccessToken: strings.TrimSpace(c.AccessToken), CertSHA256: cert}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.refuseTakenName(ctx, name, ""); err != nil {
		return Computer{}, err
	}
	if err := r.store.PutComputer(ctx, added); err != nil {
		return Computer{}, err
	}
	return added, nil
}

// Update gives the computer with id a new name and address, a new access
// token when accessToken is not nil ("" taking it away), and a new
// certificate's fingerprint when certSHA256 is not nil, and returns it.
//
// A new address without a new token drops the old token, which belongs to
// the old address's Comm Head; without a new certificate it is refused, as
// the old one was that Comm Head's too. A new address, token or
// certificate drops its last health check, which no longer says how it
// stands. A new address or certificate pauses its triggers until a person
// confirms it (Confirm).
func (r *Registry) Update(ctx context.Context, id, name, address string, accessToken, certSHA256 *string) (Computer, error) {
	name, address, err := valid(name, address)
	if err != nil {
		return Computer{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c, err := r.store.GetComputer(ctx, id)
	if err != nil {
		return Computer{}, err
	}
	if err := r.refuseTakenName(ctx, name, id); err != nil {
		return Computer{}, err
	}
	token := c.AccessToken
	switch {
	case accessToken != nil:
		token = strings.TrimSpace(*accessToken)
	case address != c.Address:
		token = ""
	}
	cert := c.CertSHA256
	switch {
	case certSHA256 != nil:
		cert = *certSHA256
	case address != c.Address:
		cert = ""
	}
	if cert, err = pinned(cert); err != nil {
		return Computer{}, err
	}
	if address != c.Address || cert != c.CertSHA256 {
		c.Paused = true
	}
	if address != c.Address || token != c.AccessToken || cert != c.CertSHA256 {
		c.LastHealthCheck = nil
	}
	c.Name, c.Address, c.AccessToken, c.CertSHA256 = name, address, token, cert
	if err := r.store.PutComputer(ctx, c); err != nil {
		return Computer{}, err
	}
	return c, nil
}

// SetVault gives the computer with id the vault v, or none when v's kind is
// "", and returns it. A vault that lacks what its kind needs is refused.
func (r *Registry) SetVault(ctx context.Context, id string, v *protocol.VaultSettings) (Computer, error) {
	if v.Kind == "" {
		v = nil
	} else if err := v.Check(); err != nil {
		return Computer{}, fmt.Errorf("%w: %w", ErrRule, err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c, err := r.store.GetComputer(ctx, id)
	if err != nil {
		return Computer{}, err
	}
	c.Vault = v
	if err := r.store.PutComputer(ctx, c); err != nil {
		return Computer{}, err
	}
	return c, nil
}

// Confirm lets the triggers of the computer with id play on it again, a
// person having checked its new address or certificate, and returns it.
func (r *Registry) Confirm(ctx context.Context, id string) (Computer, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, err := r.store.GetComputer(ctx, id)
	if err != nil {
		return Computer{}, err
	}
	c.Paused = false
	if err := r.store.PutComputer(ctx, c); err != nil {
		return Computer{}, err
	}
	return c, nil
}

// Remove removes the computer with id and returns it as it was, for the
// audit log to name it.
func (r *Registry) Remove(ctx context.Context, id string) (Computer, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, err := r.store.GetComputer(ctx, id)
	if err != nil {
		return Computer{}, err
	}
	if err := r.store.DeleteComputer(ctx, id); err != nil {
		return Computer{}, err
	}
	return c, nil
}

// CheckHealth asks the computer with id for its health through ask, keeps
// what it found as the computer's last health check, and returns it. No
// lock is held while ask waits, so a slow computer holds up no other. A
// computer removed meanwhile is not found; one given another address,
// token or certificate meanwhile keeps no result, which was its old one's.
func (r *Registry) CheckHealth(ctx context.Context, id string, ask HealthCall) (HealthCheck, error) {
	c, err := r.Get(ctx, id)
	if err != nil {
		return HealthCheck{}, err
	}
	h, err := ask(ctx, c)
	hc := HealthCheck{At: time.Now().UTC()}
	if err == nil {
		hc.Health = &h
	}
	switch {
	case err != nil:
		hc.Problem = err.Error()
	case !h.Speaks(protocol.Version):
		hc.Problem = fmt.Sprintf("its Comm Head speaks protocol %v, not %d: it needs updating", h.Protocols, protocol.Version)
	case h.Driver != protocol.StateRunning && h.DriverError != "":
		hc.Problem = "the driver is not running: " + h.DriverError
	case h.Driver != protocol.StateRunning:
		hc.Problem = "the driver is not running: it is " + h.Driver
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now, err := r.store.GetComputer(ctx, id)
	if err != nil {
		return HealthCheck{}, err
	}
	if now.Address == c.Address && now.AccessToken == c.AccessToken && now.CertSHA256 == c.CertSHA256 {
		now.LastHealthCheck = &hc
		if err := r.store.PutComputer(ctx, now); err != nil {
			return HealthCheck{}, err
		}
	}
	return hc, nil
}

// List returns every computer, by name whatever its capitals.
func (r *Registry) List(ctx context.Context) ([]Computer, error) {
	list, err := r.store.ListComputers(ctx)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(list, func(a, b Computer) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Name, b.Name))
	})
	return list, nil
}

// Get returns the computer with id.
func (r *Registry) Get(ctx context.Context, id string) (Computer, error) {
	return r.store.GetComputer(ctx, id)
}

// refuseTakenName answers ErrNameTaken when a computer other than the one
// with id has name, in any capitals. The caller holds r.mu; the store
// refuses such a name too, should another Console ever share it.
func (r *Registry) refuseTakenName(ctx context.Context, name, id string) error {
	list, err := r.store.ListComputers(ctx)
	if err != nil {
		return err
	}
	for _, other := range list {
		if other.ID != id && strings.EqualFold(other.Name, name) {
			return fmt.Errorf("%w: %q", ErrNameTaken, other.Name)
		}
	}
	return nil
}

// valid checks a computer's name and address against the rules, and
// returns them as the Console keeps them: the name without spaces at its
// ends, and the address as Comm Head's scheme, host and port alone
// ("https://10.0.0.59:8443", given with a slash at its end or not).
//
// Comm Head serves only https, its certificate pinned (pinned), so http
// is never taken, not even for this computer itself. No link-local or
// cloud metadata address is taken (169.254.169.254,
// metadata.google.internal): the Console's calls there would reach the
// machine's own credentials, not a Comm Head.
func valid(name, address string) (string, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", fmt.Errorf("%w: its name is blank", ErrRule)
	}
	address, err := CheckAddress(address)
	return name, address, err
}

// CheckAddress checks a Comm Head's address against the rules valid
// gives, and returns it as the Console keeps it. The Console asks it
// before it connects to an address to read its certificate, so it is
// never made to connect where no Comm Head can be.
func CheckAddress(address string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || !validPort(u) {
		return "", fmt.Errorf("%w: its address %q is not a Comm Head's: give https://, "+
			"a host and maybe a port, and nothing after, as in https://10.0.0.59:8443", ErrRule, address)
	}
	if Forbidden(u.Hostname()) {
		return "", fmt.Errorf("%w: its address %q is a link-local or cloud metadata address, never a Comm Head's", ErrRule, address)
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String(), nil
}

// metadata are the names and addresses of the cloud services that give a
// machine its own credentials, beside the link-local ones.
var metadata = []string{"metadata", "metadata.google.internal", "instance-data", "instance-data.ec2.internal", "100.100.100.200", "fd00:ec2::254"}

// Forbidden reports whether host, a name or an address, is one no Comm
// Head has: a link-local, multicast or unspecified address, or a cloud
// metadata service's. A name that resolves to one is refused as the
// Console connects.
func Forbidden(host string) bool {
	if slices.Contains(metadata, strings.ToLower(strings.TrimSuffix(host, "."))) {
		return true
	}
	host, _, _ = strings.Cut(host, "%") // an IPv6 zone, as in fe80::1%en0
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() ||
		slices.ContainsFunc(metadata, func(m string) bool { return net.ParseIP(m).Equal(ip) }))
}

// pinned checks a certificate's fingerprint, which every address needs,
// and returns it as the Console keeps it: 64 lowercase hex characters,
// from one given in capitals or with colons, as some tools print it.
func pinned(cert string) (string, error) {
	cert = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(cert), ":", ""))
	switch _, err := hex.DecodeString(cert); {
	case cert == "":
		return "", fmt.Errorf("%w: give the fingerprint of its Comm Head's certificate, "+
			"which commhead fingerprint prints on the computer", ErrRule)
	case err != nil || len(cert) != 64:
		return "", fmt.Errorf("%w: the certificate's fingerprint is 64 hex characters, as commhead fingerprint prints it", ErrRule)
	}
	return cert, nil
}

// validPort reports whether u has no port, or one from 1 to 65535; a host
// ending in a colon, as in "http://10.0.0.60:", has none to give.
func validPort(u *url.URL) bool {
	if strings.HasSuffix(u.Host, ":") {
		return false
	}
	p := u.Port()
	if p == "" {
		return true
	}
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535
}

// newID returns a new computer id, such as "c_5e1f0a9b2c3d4e7f".
func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return "c_" + hex.EncodeToString(b)
}
