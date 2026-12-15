// The access token rule Comm Head and the Console follow, and the checks
// that keep a web page in a browser from calling either.

// Package access is the access token both servers ask for: a server
// listens on this computer only, unless it has a token, and then every
// request must carry it. It also refuses what only a web page in a
// browser would send: a change that is not JSON, a call from another
// site, and, with no token, a name that is not this computer's own. It
// stands until people sign in to the Console.
package access

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// wrongLimit is how many wrong tokens one address may send in
	// wrongWindow before each further one is answered 429, wrongDelay
	// later, so a token is not guessed at speed. The right token is never
	// held back.
	wrongLimit  = 10
	wrongWindow = time.Minute
	wrongDelay  = time.Second
	// strikesMost is how many addresses the wrong tokens are counted for
	// at once; past it, a new address is not counted until the counts are
	// next cleared, at most once a window.
	strikesMost = 10000
)

// OnlyThisComputer reports whether addr, a "host:port" to listen on, is
// reached only from this computer: localhost, or a loopback address such as
// 127.0.0.1 or ::1. An empty host, as in ":8080", is every address the
// computer has.
func OnlyThisComputer(addr string) (bool, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false, err
	}
	return Loopback(host), nil
}

// Loopback reports whether host, a name or an address without its port,
// is this computer's own: localhost, or a loopback address such as
// 127.0.0.1 or ::1.
func Loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Require passes to next only what a server's own callers send.
//
// A change (any method but GET, HEAD and OPTIONS) must say its body is
// JSON, 415 otherwise: a web page can send a form or plain text to any
// address without asking, but JSON only to its own site. A request whose
// Origin is not the server's own is refused, 403. With token, the request
// must carry it as "Authorization: Bearer <token>", 401 otherwise; an
// address that sent wrongLimit wrong tokens in a minute has each further
// wrong one answered 429, wrongDelay later, for the rest of that minute,
// while the right token from it is still taken, so a guesser behind the
// same proxy as people never locks them out. With no token, which is allowed only on an
// address this computer alone reaches, the Host must be one of this
// computer's own names, 403 otherwise: a page whose name was pointed at
// 127.0.0.1 (DNS rebinding) sends its own.
//
// The token is hashed, then compared in constant time, so how fast the
// answer comes says nothing of it, not even its length.
func Require(token string, next http.Handler) http.Handler {
	want := sha256.Sum256([]byte("Bearer " + token))
	wrong := newStrikes()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case unsafe(r.Method) && !isJSON(r.Header.Get("Content-Type")):
			refuse(w, http.StatusUnsupportedMediaType, "a change must be sent as JSON (Content-Type: application/json)")
			return
		case r.Header.Get("Origin") != "" && !sameSite(r.Header.Get("Origin"), r.Host):
			refuse(w, http.StatusForbidden, "a call from another site is refused")
			return
		case token == "" && !Loopback(hostOf(r.Host)):
			refuse(w, http.StatusForbidden, "with no access token, only this computer's own names, such as localhost, are answered")
			return
		case token == "":
			next.ServeHTTP(w, r)
			return
		}
		got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if subtle.ConstantTimeCompare(got[:], want[:]) == 1 {
			next.ServeHTTP(w, r)
			return
		}
		from := hostOf(r.RemoteAddr)
		if wait := wrong.add(from, time.Now()); wait > 0 {
			select {
			case <-time.After(wrongDelay):
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Retry-After", strconv.Itoa(int(wait.Seconds())+1))
			refuse(w, http.StatusTooManyRequests, "too many wrong access tokens: wait and try again")
			return
		}
		w.Header().Set("WWW-Authenticate", "Bearer")
		refuse(w, http.StatusUnauthorized, "missing or wrong access token")
	})
}

// refuse answers status with why, as {"error": "..."}.
func refuse(w http.ResponseWriter, status int, why string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": why})
}

// unsafe reports whether method may change something.
func unsafe(method string) bool {
	return method != http.MethodGet && method != http.MethodHead && method != http.MethodOptions
}

// isJSON reports whether a Content-Type header says JSON, with or without
// a charset.
func isJSON(contentType string) bool {
	kind, _, err := mime.ParseMediaType(contentType)
	return err == nil && kind == "application/json"
}

// sameSite reports whether origin, as a browser sends it
// ("https://console.example.com"), names host, the one the request was
// sent to. "null", which a sandboxed page sends, names none.
func sameSite(origin, host string) bool {
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && strings.EqualFold(u.Host, host)
}

// hostOf is a "host:port" without its port, or the text itself when it has
// none, an IPv6 address's brackets taken off.
func hostOf(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return host
	}
	return strings.Trim(hostport, "[]")
}

// strikes counts the wrong tokens each address sent in its current window.
type strikes struct {
	mu      sync.Mutex
	since   map[string]time.Time // when the address's window began
	count   map[string]int
	cleared time.Time // when the passed windows were last cleared
}

// newStrikes returns strikes that have counted none.
func newStrikes() *strikes {
	return &strikes{since: map[string]time.Time{}, count: map[string]int{}}
}

// add counts a wrong token from address at now, and returns how long the
// address must now wait, or 0 when it is under wrongLimit. An address
// whose window has passed starts a new one. Only when strikesMost
// addresses are counted, and at most once a window, are the passed
// windows cleared, so a token is never paid for with a scan of them all;
// a new address that still finds no room is not counted.
func (s *strikes) add(address string, now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.since[address]
	if ok && now.Sub(at) >= wrongWindow {
		ok = false
	}
	if !ok {
		if _, kept := s.since[address]; !kept && len(s.since) >= strikesMost {
			if now.Sub(s.cleared) < wrongWindow {
				return 0
			}
			s.clear(now)
			if len(s.since) >= strikesMost {
				return 0
			}
		}
		s.since[address], s.count[address] = now, 0
	}
	s.count[address]++
	if s.count[address] <= wrongLimit {
		return 0
	}
	return max(0, wrongWindow-now.Sub(s.since[address]))
}

// clear forgets the addresses whose window has passed at now. The caller
// holds s.mu.
func (s *strikes) clear(now time.Time) {
	for a, at := range s.since {
		if now.Sub(at) >= wrongWindow {
			delete(s.since, a)
			delete(s.count, a)
		}
	}
	s.cleared = now
}
