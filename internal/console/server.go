// The Console's server: listening for people, and shutting down.

// Package console is the Console's HTTP side: its routes and their
// handlers, which turn requests into calls on the core packages, such as
// computers, recordings and triggers, and on the store, and their results
// into answers. It is also the Console's client of each computer's Comm
// Head, over https with its certificate pinned: the calls the handlers
// make, the follower that keeps each session's events as its Comm Head
// streams them, the recordings it follows, and what the trigger
// dispatcher asks of it (triggers.Console). And of the model services: the
// prompts of a workflow's draft and of a recording's review, and how
// their answers are read.
package console

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/model"
	"github.com/open-gitagent/openskydive/internal/speech"
	"github.com/open-gitagent/openskydive/internal/store"
	"github.com/open-gitagent/openskydive/internal/triggers"
)

// keeper is what the Console keeps its records in: the store's Postgres,
// or its memory (internal/store).
type keeper interface {
	computers.Store
	triggers.Store
	SaveWorkflow(ctx context.Context, v store.WorkflowVersion) (store.WorkflowVersion, error)
	Workflows(ctx context.Context) ([]store.WorkflowVersion, error)
	WorkflowVersion(ctx context.Context, id string, n int) (store.WorkflowVersion, error)
	SaveAgent(ctx context.Context, v store.AgentVersion) (store.AgentVersion, error)
	Agents(ctx context.Context) ([]store.AgentVersion, error)
	AgentVersion(ctx context.Context, id string, n int) (store.AgentVersion, error)
	AddSession(ctx context.Context, s store.Session) error
	NewestSessions(ctx context.Context, workflow string, trials bool, limit int) ([]store.Session, error)
	Trials(ctx context.Context, recording string, limit int) ([]store.Session, error)
	TrialHeads(ctx context.Context, recordings []string) (map[string]store.TrialHead, error)
	PutRecording(ctx context.Context, r store.Recording) error
	Recording(ctx context.Context, id string) (store.Recording, error)
	Recordings(ctx context.Context, limit int) ([]store.Recording, error)
	StillRecording(ctx context.Context) ([]store.Recording, error)
	DeleteRecording(ctx context.Context, id string) error
	Session(ctx context.Context, id string) (store.Session, error)
	AddEvent(ctx context.Context, session string, e store.Event) error
	Events(ctx context.Context, session string, after int64) ([]store.Event, error)
	EventsOfKind(ctx context.Context, session string, kinds ...string) ([]store.Event, error)
	EventsOfKindIn(ctx context.Context, sessions []string, kinds ...string) (map[string][]store.Event, error)
	LastEventID(ctx context.Context, session string) (int64, error)
	EndSession(ctx context.Context, id, outcome, reason string) error
	ForgetSession(ctx context.Context, id string) error
	Following(ctx context.Context) ([]store.Session, error)
	AddAudit(ctx context.Context, e store.AuditEntry) error
	Audit(ctx context.Context, limit int) ([]store.AuditEntry, error)
}

// parts are what the routes answer with: the computers, the store, the
// follower of sessions' events, the model and speech services it has a
// key for, where a key a person enters is kept, the recordings held, and
// when each computer's screen was last shown.
type parts struct {
	reg     *computers.Registry
	st      keeper
	f       *follower
	models  *heldModels
	entered *entered
	recs    *recordingsHeld
	watched *watches
	lg      *log.Logger
	// allowPrivate takes trigger callbacks to http and private addresses,
	// for a development box.
	allowPrivate bool
	refused      *refusals
	replays      *triggers.Replays
	// closing is closed as the server shuts down, to end what would wait
	// on otherwise: a browser's event stream, a stop waiting on a
	// recording's last actions.
	closing chan struct{}
}

// Config is how the Console runs.
type Config struct {
	// Addr is the address to listen on, such as "127.0.0.1:8000".
	Addr string
	// Token is the access token every route asks for; "" for none.
	Token string
	// Build is the Console's version.
	Build string
	// Web is the folder that holds the page's built files, such as
	// "web/dist".
	Web string
	// OpenAIURL is the address of OpenAI, or of a service that speaks its
	// API, and OpenAIKey the account's key there; "" for no key, when a
	// route that asks one of its models says to set one. The same key
	// turns speech into text, for the microphone in a chat's message box.
	OpenAIURL, OpenAIKey string
	// AnthropicURL is Anthropic's address, and AnthropicKey the account's
	// key; "" for no key.
	AnthropicURL, AnthropicKey string
	// LyzrURL is Lyzr's address, and LyzrKey the account's key; "" for no
	// key.
	LyzrURL, LyzrKey string
	// KeysFile keeps the keys a person enters on the Setup screen, which
	// win over OpenAIKey and AnthropicKey; "" to take none there.
	KeysFile string
	// DatabaseURL is the Postgres database the Console keeps its records
	// in; "" to keep them in memory, lost when it stops. Key seals the
	// secrets kept there (Comm Head access tokens, the triggers' secrets
	// and their records' fields), store.KeySize bytes.
	DatabaseURL string
	Key         []byte
	// AllowPrivateCallbacks lets triggers call back over http and to
	// private addresses, as on a development box; production takes only
	// public https.
	AllowPrivateCallbacks bool
	// NotifyURL is a webhook told of each run that needs a person or
	// failed, as a chat's incoming webhook takes {"text"}; "" tells no
	// one. URL is the Console's address as people open it, for the link
	// to the run; "" for none.
	NotifyURL, URL string
}

// Serve listens on cfg.Addr and answers until ctx ends. It then stops
// taking requests, ends the browsers' event streams, which would run on,
// and waits up to 15 seconds for the requests under way, as long as a
// health check may take.
func Serve(ctx context.Context, cfg Config, lg *log.Logger) error {
	cfg, err := keysFrom(cfg)
	if err != nil {
		return err
	}
	var st keeper = store.NewMemory()
	if cfg.DatabaseURL != "" {
		p, err := store.Open(ctx, cfg.DatabaseURL, cfg.Key)
		if err != nil {
			return err
		}
		defer p.Close()
		st = p
	} else {
		lg.Printf("the Console keeps its records in memory, lost when it stops: set CONSOLE_DATABASE_URL to keep them")
	}
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Addr, err)
	}
	follows, stopFollowing := context.WithCancel(context.WithoutCancel(ctx))
	ps := newParts(follows, st, modelClients(cfg), lg)
	ps.allowPrivate = cfg.AllowPrivateCallbacks
	ps.entered.file = cfg.KeysFile
	ps.entered.urls = map[string]string{model.OpenAIConnector: cfg.OpenAIURL, model.AnthropicConnector: cfg.AnthropicURL}
	if cfg.OpenAIKey != "" {
		ps.models.speech = speech.New(cfg.OpenAIURL, cfg.OpenAIKey)
	}
	var n *notifier
	if cfg.NotifyURL != "" {
		n = newNotifier(cfg.NotifyURL, cfg.URL, st, ps.reg, lg)
		ps.f.notify = n.ended
	}
	dispatched, watched := make(chan struct{}), make(chan struct{})
	defer func() {
		stopFollowing()
		// The dispatcher starts sessions, each followed from then on: it
		// must be done before the follower is waited for, or one could
		// start following while the wait has begun.
		<-dispatched
		<-watched
		ps.f.wait()
		if n != nil {
			n.wait() // before the store closes, as each reads it
		}
	}()
	if err := ps.recs.restore(ctx); err != nil {
		lg.Printf("%v", err) // the recordings left recording stay so until the next start
	}
	if err := ps.f.resume(ctx); err != nil {
		close(dispatched)
		close(watched)
		return err
	}
	go func() {
		defer close(dispatched)
		newDispatcher(ps, time.Now).Run(follows)
	}()
	go func() {
		defer close(watched)
		watchHealth(follows, ps.reg)
	}()
	srv := &http.Server{Handler: routes(ps, cfg.Token, os.DirFS(cfg.Web)), ReadHeaderTimeout: 10 * time.Second, ErrorLog: lg}
	srv.RegisterOnShutdown(func() { close(ps.closing) })
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	lg.Printf("the Console %s is listening on %s", cfg.Build, ln.Addr())
	select {
	case err := <-served:
		return fmt.Errorf("serve on %s: %w", cfg.Addr, err)
	case <-ctx.Done():
	}
	shut, cancel := context.WithTimeout(context.Background(), healthLimit+5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shut); err != nil {
		return fmt.Errorf("shut down: %w", err)
	}
	return nil
}

// newParts are the parts the routes answer with, keeping records in st
// and asking the model services m; the follower follows sessions until
// ctx ends.
func newParts(ctx context.Context, st keeper, m models, lg *log.Logger) parts {
	reg := computers.NewRegistry(st)
	closing := make(chan struct{})
	return parts{reg: reg, st: st, f: newFollower(ctx, reg, st, lg), models: &heldModels{models: m},
		entered: &entered{urls: map[string]string{model.OpenAIConnector: model.OpenAIAddress, model.AnthropicConnector: model.AnthropicAddress}},
		recs:    newRecordingsHeld(ctx, reg, st, lg, closing), watched: newWatches(), lg: lg,
		refused: newRefusals(), replays: triggers.NewReplays(), closing: closing}
}
