// The handlers of /api/computers, and asking a computer's Comm Head for its
// health.

package console

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/protocol"
)

// healthLimit is how long a health check waits for a Comm Head.
const healthLimit = 10 * time.Second

// healthEvery is how often the Console checks each computer's health by
// itself, so a computer's card says its Comm Head stopped answering within
// a minute, not only once a person asks or a session fails.
const healthEvery = time.Minute

// checkAll checks every computer's health at once, each within
// healthLimit, keeping what each found; a computer that does not answer
// keeps why.
func checkAll(ctx context.Context, reg *computers.Registry) {
	list, err := reg.List(ctx)
	if err != nil {
		return // the next check reads the list again
	}
	var wg sync.WaitGroup
	for _, c := range list {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(ctx, healthLimit)
			defer cancel()
			reg.CheckHealth(ctx, c.ID, askHealth) // kept as the computer's last check, problem and all
		})
	}
	wg.Wait()
}

// watchHealth checks every computer's health every healthEvery until ctx
// ends.
func watchHealth(ctx context.Context, reg *computers.Registry) {
	every := time.NewTicker(healthEvery)
	defer every.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-every.C:
			checkAll(ctx, reg)
		}
	}
}

// computerView is a computer as the Console answers it: whether it has an
// access token, never the token.
type computerView struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Address        string `json:"address"`
	HasAccessToken bool   `json:"has_access_token"`
	// CertSHA256 is the fingerprint of the certificate pinned for its Comm
	// Head, "" for an http address.
	CertSHA256 string `json:"cert_sha256"`
	// TriggersPaused says its triggers wait for a person to confirm its new
	// address or certificate.
	TriggersPaused  bool             `json:"triggers_paused"`
	LastHealthCheck *healthCheckView `json:"last_health_check,omitempty"`
	// Vault is how its Comm Head reaches its vault, nothing secret.
	Vault *protocol.VaultSettings `json:"vault,omitempty"`
	// InUse is the session running on it, nil for none; a computer takes
	// one session at a time.
	InUse *inUseView `json:"in_use,omitempty"`
}

// inUseView is the session running on a computer: which, whether it is a
// chat, the recording whose draft it tries when it is a trial, and since
// when.
type inUseView struct {
	ID        string    `json:"id"`
	Chat      bool      `json:"chat"`
	TrialOf   string    `json:"trial_of,omitempty"`
	StartedAt time.Time `json:"started_at"`
}

// inUse returns the session running on each computer that has one, by the
// computer's id: those the Console follows that have not ended. A chat is
// the session with no workflow that tries no recording's draft.
func inUse(ctx context.Context, st keeper) (map[string]*inUseView, error) {
	followed, err := st.Following(ctx)
	if err != nil {
		return nil, err
	}
	on := map[string]*inUseView{}
	for _, s := range followed {
		if s.EndedAt.IsZero() {
			on[s.ComputerID] = &inUseView{ID: s.ID, Chat: s.WorkflowID == "" && s.TrialOf == "", TrialOf: s.TrialOf, StartedAt: s.StartedAt}
		}
	}
	return on, nil
}

// healthCheckView is a health check as the Console answers it.
type healthCheckView struct {
	At      time.Time        `json:"at"`
	Health  *protocol.Health `json:"health,omitempty"`
	Problem string           `json:"problem"`
}

// viewOf is c as the Console answers it.
func viewOf(c computers.Computer) computerView {
	v := computerView{ID: c.ID, Name: c.Name, Address: c.Address, HasAccessToken: c.AccessToken != "", Vault: c.Vault,
		CertSHA256: c.CertSHA256, TriggersPaused: c.Paused}
	if c.LastHealthCheck != nil {
		hv := healthView(*c.LastHealthCheck)
		v.LastHealthCheck = &hv
	}
	return v
}

// healthView is hc as the Console answers it.
func healthView(hc computers.HealthCheck) healthCheckView {
	return healthCheckView{At: hc.At, Health: hc.Health, Problem: hc.Problem}
}

// addComputer answers POST /api/computers: it adds the computer the body
// gives, {"name", "address", "access_token", "cert_sha256"}. An address
// with no fingerprint pins the certificate its Comm Head presents now,
// once the address keeps the rules, answered for the person to compare
// with what commhead fingerprint prints on the computer.
func addComputer(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var body struct {
			Name        string `json:"name"`
			Address     string `json:"address"`
			AccessToken string `json:"access_token"`
			CertSHA256  string `json:"cert_sha256"`
		}
		if err := readBody(w, r, &body); err != nil {
			return err
		}
		if body.CertSHA256 == "" {
			address, err := computers.CheckAddress(body.Address)
			if err != nil {
				return err
			}
			if body.CertSHA256, err = presented(r.Context(), address, p.lg); err != nil {
				return err
			}
		}
		c, err := p.reg.Add(r.Context(), computers.Computer{Name: body.Name, Address: body.Address, AccessToken: body.AccessToken, CertSHA256: body.CertSHA256})
		if err != nil {
			return err
		}
		answer(w, http.StatusCreated, viewOf(c))
		return nil
	}
}

// listComputers answers GET /api/computers: every computer, by name, with
// the session running on it.
func listComputers(reg *computers.Registry, st keeper) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		all, err := reg.List(r.Context())
		if err != nil {
			return err
		}
		on, err := inUse(r.Context(), st)
		if err != nil {
			return err
		}
		list := []computerView{}
		for _, c := range all {
			v := viewOf(c)
			v.InUse = on[c.ID]
			list = append(list, v)
		}
		answer(w, http.StatusOK, list)
		return nil
	}
}

// getComputer answers GET /api/computers/{id}: the computer, with the
// session running on it.
func getComputer(reg *computers.Registry, st keeper) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		c, err := reg.Get(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		on, err := inUse(r.Context(), st)
		if err != nil {
			return err
		}
		v := viewOf(c)
		v.InUse = on[c.ID]
		answer(w, http.StatusOK, v)
		return nil
	}
}

// changeComputer answers PUT /api/computers/{id}: it gives the computer the
// name and address the body gives, its access token when the body has one,
// and its certificate's fingerprint when the body has one. A new address
// with no fingerprint pins the certificate its Comm Head presents now,
// once the address keeps the rules. A new address or certificate pauses the computer's triggers until a
// person confirms it (POST /api/computers/{id}/confirm).
func changeComputer(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var body struct {
			Name        string  `json:"name"`
			Address     string  `json:"address"`
			AccessToken *string `json:"access_token"`
			CertSHA256  *string `json:"cert_sha256"`
		}
		if err := readBody(w, r, &body); err != nil {
			return err
		}
		was, err := p.reg.Get(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		address, err := computers.CheckAddress(body.Address)
		if err != nil {
			return err
		}
		if body.CertSHA256 == nil && address != was.Address {
			cert, err := presented(r.Context(), address, p.lg)
			if err != nil {
				return err
			}
			body.CertSHA256 = &cert
		}
		c, err := p.reg.Update(r.Context(), was.ID, body.Name, body.Address, body.AccessToken, body.CertSHA256)
		if err != nil {
			return err
		}
		answer(w, http.StatusOK, viewOf(c))
		return nil
	}
}

// confirmComputer answers POST /api/computers/{id}/confirm: a person has
// checked the computer's new address or certificate, and its triggers play
// on it again; 200 with the computer.
func confirmComputer(reg *computers.Registry) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		c, err := reg.Confirm(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		answer(w, http.StatusOK, viewOf(c))
		return nil
	}
}

// setVault answers PUT /api/computers/{id}/vault: the computer's vault
// settings, nothing secret, as {"kind", "address", "region", "tenant_id",
// "client_id", "sign_in"}, or {"kind": ""} for none, kept and sent to its
// Comm Head, which then uses them; 200 with the computer, whether its Comm
// Head took them and why not, and, when it did, a fresh health check.
// A field for a key is refused with any other it does not know: a key is
// set on the computer, never sent here.
func setVault(reg *computers.Registry) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var v protocol.VaultSettings
		if err := readBody(w, r, &v); err != nil {
			return err
		}
		c, err := reg.SetVault(r.Context(), r.PathValue("id"), &v)
		if err != nil {
			return err
		}
		sent := protocol.VaultSettings{}
		if c.Vault != nil {
			sent = *c.Vault
		}
		view := vaultSetView{computerView: viewOf(c)}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), healthLimit)
		defer cancel()
		status, reply, err := callCommHead(ctx, c, http.MethodPut, "/v1/vault", sent)
		switch {
		case err != nil:
			view.VaultProblem = err.Error()
		case status != http.StatusOK:
			view.VaultProblem = cmp.Or(reasonIn(reply), http.StatusText(status))
		default:
			view.VaultSent = true
			if hc, err := reg.CheckHealth(ctx, c.ID, askHealth); err == nil {
				hv := healthView(hc)
				view.LastHealthCheck = &hv
			}
		}
		answer(w, http.StatusOK, view)
		return nil
	}
}

// vaultSetView is a computer as the Console answers it once its vault is
// set: whether its Comm Head took the settings, and, when not, why. The
// settings are kept either way, to be sent again.
type vaultSetView struct {
	computerView
	VaultSent    bool   `json:"vault_sent"`
	VaultProblem string `json:"vault_problem,omitempty"`
}

// setSettings answers PUT /api/computers/{id}/settings: the computer's
// settings, {"screenshots": "on" | "off"}, sent to its Comm Head, which
// keeps them and applies them at once; 200 with the computer and a fresh
// health check, which shows them. Comm Head keeps the only copy, so what
// the Console shows is what the computer does. A Comm Head running a
// session refuses them, 409: they change only between sessions.
func setSettings(reg *computers.Registry) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		var s protocol.Settings
		if err := readBody(w, r, &s); err != nil {
			return err
		}
		if err := s.Check(); err != nil {
			return &badRequest{err}
		}
		c, err := reg.Get(r.Context(), r.PathValue("id"))
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), healthLimit)
		defer cancel()
		status, reply, err := callCommHead(ctx, c, http.MethodPut, "/v1/settings", s)
		switch {
		case err != nil:
			return err
		case status == http.StatusConflict:
			return fmt.Errorf("%w: its settings change only between sessions", errBusy)
		case status == http.StatusNotFound:
			return &commHeadRefused{"take settings", http.StatusText(status), "it is too old to have them: update it"}
		case status != http.StatusOK:
			return &commHeadRefused{"take the settings", http.StatusText(status), reasonIn(reply)}
		}
		hc, err := reg.CheckHealth(ctx, c.ID, askHealth)
		if err != nil {
			return err
		}
		c.LastHealthCheck = &hc
		answer(w, http.StatusOK, viewOf(c))
		return nil
	}
}

// errInUse is the error of a computer that cannot be removed while a
// session runs on it or a person records on it.
var errInUse = errors.New("the computer is in use")

// removedView is what a removal answers: the id and name of what was
// removed, which the audit log keeps as the removal's words.
type removedView struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// removeComputer answers DELETE /api/computers/{id}: 200 with its id and
// name; 409 while a session runs on it or a person records on it, as its
// Comm Head would go on playing with nobody able to see or stop it.
func removeComputer(p parts) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id := r.PathValue("id")
		on, err := inUse(r.Context(), p.st)
		switch {
		case err != nil:
			return err
		case on[id] != nil:
			return fmt.Errorf("%w: session %s runs on it: stop it first", errInUse, on[id].ID)
		case p.recs.recordingOn(id):
			return fmt.Errorf("%w: a person records on it: stop the recording first", errInUse)
		}
		c, err := p.reg.Remove(r.Context(), id)
		if err != nil {
			return err
		}
		answer(w, http.StatusOK, removedView{ID: c.ID, Name: c.Name})
		return nil
	}
}

// checkHealth answers POST /api/computers/{id}/health-check: a health check
// of the computer, kept as its last. It runs to its end even when the
// caller hangs up, so a caller gone is never kept as "could not be
// reached".
func checkHealth(reg *computers.Registry) routeFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), healthLimit)
		defer cancel()
		hc, err := reg.CheckHealth(ctx, r.PathValue("id"), askHealth)
		if err != nil {
			return err
		}
		answer(w, http.StatusOK, healthView(hc))
		return nil
	}
}

// askHealth asks computer c's Comm Head for its health with GET
// /v1/health.
func askHealth(ctx context.Context, c computers.Computer) (protocol.Health, error) {
	return askCommHead[protocol.Health](ctx, c, http.MethodGet, "/v1/health", "health")
}

// askCommHead sends method to path on computer c's Comm Head, with no
// body, and reads its answer as a T, leniently, so the fields of a newer
// Comm Head are skipped. what names the answer, for the errors.
func askCommHead[T any](ctx context.Context, c computers.Computer, method, path, what string) (T, error) {
	var v T
	req, err := commHeadRequest(ctx, c, method, path, nil)
	if err != nil {
		return v, fmt.Errorf("ask the computer's Comm Head for its %s: %w", what, err)
	}
	res, err := doCommHead(c, req)
	if err != nil {
		return v, fmt.Errorf("%w: %w", errNotReached, err)
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return v, errors.New("the computer's Comm Head refused the access token")
	default:
		return v, fmt.Errorf("the computer's Comm Head answered %s", res.Status)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&v); err != nil {
		return v, fmt.Errorf("read the %s the computer's Comm Head answered: %w", what, err)
	}
	return v, nil
}
