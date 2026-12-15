// A trigger's calls and callbacks: how they are signed and checked, the
// records a call hands over, and when a callback is tried again.

// Package triggers lets another system start a workflow with no person in
// the Console: its call, signed with the trigger's secret, hands over
// records, each a row of the workflow, queued and played on the trigger's
// computer; each record's end is called back to that system, signed with
// the trigger's other secret. The package knows nothing of HTTP or SQL:
// the Console serves the calls and keeps the records.
package triggers

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/open-gitagent/openskydive/internal/protocol"
	"github.com/open-gitagent/openskydive/internal/workflows"
)

const (
	// MaxBody is the most bytes a call's body may hold.
	MaxBody = 256 << 10
	// MaxRecords is the most records one call hands over.
	MaxRecords = 100
	// MaxContext is the most bytes of a record's context.
	MaxContext = 1 << 10
	// Skew is how far a call's time may be from ours: a call signed
	// longer ago is refused, so one overheard cannot be sent again later.
	Skew = 5 * time.Minute
	// MaxAttempts is how many times a callback is tried before it is
	// given up.
	MaxAttempts = 8
)

// The statuses of a record: queued until a session takes it, running in
// it, then done, failed, skipped by a person, or needs_person when its row
// stopped at a question only a person can answer, which its message says.
const (
	Queued      = "queued"
	Running     = "running"
	Done        = "done"
	Failed      = "failed"
	Skipped     = "skipped"
	NeedsPerson = "needs_person"
)

// ErrSignature is the error of a call whose signature does not match.
var ErrSignature = errors.New("the call's signature does not match")

// validID reports whether id can be a record's: its caller's own, unique
// per trigger, one line of at most 128 bytes.
func validID(id string) bool {
	return id != "" && len(id) <= 128 && !strings.ContainsAny(id, "\r\n")
}

// Sign is the signature of body, sent at unix time ts, with secret:
// "sha256=" and the hex of HMAC-SHA256 over the time, a dot, and the body.
func Sign(secret string, ts int64, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(strconv.FormatInt(ts, 10) + "."))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

// Verify checks a call: its time header within Skew of now, and its
// signature header that of body at that time, compared in constant time.
func Verify(secret, timestamp, signature string, body []byte, now time.Time) error {
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return fmt.Errorf("%w: its timestamp is not unix seconds", ErrSignature)
	}
	if d := now.Sub(time.Unix(ts, 0)); d > Skew || d < -Skew {
		return fmt.Errorf("%w: its timestamp is more than %v from the Console's clock", ErrSignature, Skew)
	}
	if !hmac.Equal([]byte(signature), []byte(Sign(secret, ts, body))) {
		return ErrSignature
	}
	return nil
}

// Replays remembers the signatures of the calls kept, each while its time
// could still be taken, so the same signed call sent again, as one
// overheard would be, queues nothing again: a record that ended not done
// meanwhile would otherwise be queued again with its old fields. A call
// that failed before its records were kept is not remembered, so it may be
// sent again as it was signed. One Console remembers its own, in memory: a
// restart forgets them, and a call signed before it may be taken once
// more.
type Replays struct {
	mu    sync.Mutex
	until map[string]time.Time // by signature, when its window has passed
}

// NewReplays returns a Replays that has seen no signature.
func NewReplays() *Replays {
	return &Replays{until: map[string]time.Time{}}
}

// Kept reports whether a call with signature was kept, as told by Keep,
// within its window, as of now.
func (r *Replays) Kept(signature string, now time.Time) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	until, kept := r.until[signature]
	return kept && !now.After(until)
}

// Keep remembers signature, of a call whose records were kept now. A call
// taken now was signed within Skew of now, so it could be taken again
// until 2*Skew from now; signatures past their window are forgotten.
func (r *Replays) Keep(signature string, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	maps.DeleteFunc(r.until, func(_ string, until time.Time) bool { return now.After(until) })
	r.until[signature] = now.Add(2 * Skew)
}

// NewSecrets are a trigger's two new random secrets, each 64 hex
// characters after its prefix: call ("trs_"), which signs the calls it
// takes, and callback ("tcs_"), which signs its callbacks. The whole text
// is the HMAC key.
func NewSecrets() (call, callback string) {
	secret := func(prefix string) string {
		b := make([]byte, 32)
		rand.Read(b)
		return prefix + hex.EncodeToString(b)
	}
	return secret("trs_"), secret("tcs_")
}

// Ended is a record's status, and why, from how its row in the session
// ended: done, skipped by a person, or else failed.
func Ended(outcome, why string) (string, string) {
	switch outcome {
	case protocol.OutcomeDone:
		return Done, ""
	case protocol.OutcomeSkipped:
		return Skipped, why
	case protocol.OutcomeNeedsPerson:
		return NeedsPerson, why
	}
	return Failed, why
}

// cutWidths are the widths, in characters, at which the driver cuts a
// long value it quotes, with "…" after.
var cutWidths = []int{40, 60, 80}

// Mask puts each field's value in message as its column's reference, as a
// callback never carries a field: "no bank 999999999" becomes "no bank
// ⟪bank_number⟫". A value is found as it is, with its spaces run
// together, escaped as a quote escapes it, and cut short with "…" at the
// widths the driver cuts at. A value under three characters is left, as
// one so short is a word as often as a value ("an", "to").
func Mask(message string, fields map[string]string) string {
	for _, column := range slices.Sorted(maps.Keys(fields)) {
		v := fields[column]
		if len(v) < 3 {
			continue
		}
		joined := strings.Join(strings.Fields(v), " ")
		var forms []string
		for _, f := range []string{v, joined} {
			forms = append(forms, f, escaped(f))
		}
		for _, w := range cutWidths {
			if r := []rune(joined); len(r) > w {
				cut := string(r[:w]) + "…"
				forms = append(forms, cut, escaped(cut))
			}
		}
		slices.SortFunc(forms, func(a, b string) int { return len(b) - len(a) }) // the longest first, so a part never hides the whole
		for _, f := range forms {
			message = strings.ReplaceAll(message, f, workflows.Reference(column))
		}
	}
	return message
}

// called is one record as a call hands it over: its id, unique per
// trigger, so a repeated call is a duplicate, never a second run; its
// fields by the workflow's column; and its context.
type called struct {
	ID      string            `json:"id"`
	Fields  map[string]string `json:"fields"`
	Context string            `json:"context,omitempty"`
}

// Read reads a call's body: {"records": [...]}, or one record bare, each
// queued. It refuses a body with no record or more than MaxRecords, and a
// record with no id, no fields, or a context over MaxContext.
func Read(body []byte) ([]Record, error) {
	var list struct {
		Records *[]called `json:"records"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("read the call's body: %w", err)
	}
	var calls []called
	if list.Records != nil {
		calls = *list.Records
	} else {
		var one called
		if err := json.Unmarshal(body, &one); err != nil {
			return nil, fmt.Errorf("read the call's body: %w", err)
		}
		calls = []called{one}
	}
	rs := make([]Record, len(calls))
	for i, c := range calls {
		rs[i] = Record{ID: c.ID, Fields: c.Fields, Context: c.Context, Status: Queued}
	}
	switch {
	case len(rs) == 0:
		return nil, errors.New("the call hands over no record")
	case len(rs) > MaxRecords:
		return nil, fmt.Errorf("the call hands over %d records; at most %d", len(rs), MaxRecords)
	}
	for i, r := range rs {
		switch {
		case !validID(r.ID):
			return nil, fmt.Errorf("record %d has no id, or one over 128 characters", i+1)
		case len(r.Fields) == 0:
			return nil, fmt.Errorf("record %s has no fields", r.ID)
		case len(r.Context) > MaxContext:
			return nil, fmt.Errorf("record %s's context is over %d bytes", r.ID, MaxContext)
		}
	}
	return rs, nil
}

// Check checks records against the workflow's rows columns: each record
// gives every column and no other. It names the columns, never a value,
// which may be sealed.
func Check(rs []Record, columns []string) error {
	for _, r := range rs {
		var missing, unknown []string
		for _, c := range columns {
			if _, ok := r.Fields[c]; !ok {
				missing = append(missing, c)
			}
		}
		for f := range r.Fields {
			if !slices.Contains(columns, f) {
				unknown = append(unknown, f)
			}
		}
		slices.Sort(unknown)
		switch {
		case len(missing) > 0 && len(unknown) > 0:
			return fmt.Errorf("record %s lacks %s and gives %s, which the workflow has no column for", r.ID, strings.Join(missing, ", "), strings.Join(unknown, ", "))
		case len(missing) > 0:
			return fmt.Errorf("record %s lacks %s", r.ID, strings.Join(missing, ", "))
		case len(unknown) > 0:
			return fmt.Errorf("record %s gives %s, which the workflow has no column for", r.ID, strings.Join(unknown, ", "))
		}
	}
	return nil
}

// retries are the waits after each failed attempt of a callback: about an
// hour in all, so a caller down for a while still hears.
var retries = []time.Duration{15 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute, 10 * time.Minute, 15 * time.Minute, 25 * time.Minute}

// Retry is how long after its attempt n, from 1, failed a callback is
// tried again; false once it has been tried MaxAttempts times.
func Retry(n int) (time.Duration, bool) {
	if n < 1 || n >= MaxAttempts {
		return 0, false
	}
	return retries[n-1], true
}

// CallbackAddress checks where callbacks go: https, to a host that is not
// a private address, as a callback must not reach into the Console's own
// network; allowPrivate takes http and private addresses too, for a
// development box. A host name is checked again as each callback connects,
// against the addresses it resolves to (Private).
func CallbackAddress(raw string, allowPrivate bool) error {
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Host == "" || u.Hostname() == "":
		return fmt.Errorf("the callback address %q is not a web address", raw)
	case u.User != nil:
		return errors.New("the callback address carries a user name or password: give them as the signature instead")
	case u.Scheme != "https" && (u.Scheme != "http" || !allowPrivate):
		return errors.New("the callback address must be https")
	}
	if allowPrivate {
		return nil
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return errors.New("the callback address is this computer's own")
	}
	if ip, err := netip.ParseAddr(host); err == nil && Private(ip) {
		return fmt.Errorf("the callback address %s is a private address", host)
	}
	return nil
}

// escaped is s as a Go quote writes it, without the quotes around it.
func escaped(s string) string {
	q := strconv.Quote(s)
	return q[1 : len(q)-1]
}

// inside are address ranges that are not on the public internet though Go
// does not call them private: carrier-grade NAT (where one cloud keeps its
// metadata service), the IPv6 translation of IPv4, and another cloud's
// host service.
var inside = []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("168.63.129.16/32")}

// Private reports whether ip is not on the public internet: loopback,
// private, link-local, unspecified, or one of inside.
func Private(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() ||
		slices.ContainsFunc(inside, func(p netip.Prefix) bool { return p.Contains(ip) })
}
