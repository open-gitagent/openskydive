// The records the store keeps besides computers, and its errors.

// Package store is the only package with SQL: it keeps what the Console
// keeps, its computers, the versions of the workflows and agent
// definitions people save, and the sessions it started with their events.
// Postgres keeps them for the Console; Memory keeps the same in maps, for
// tests and a Console run without a database. Neither decides a rule: each
// keeps what it is given and refuses only what would break what it keeps.
package store

import (
	"errors"
	"time"
)

var (
	// ErrNotFound is the error for a workflow, agent, version or session
	// the store does not have.
	ErrNotFound = errors.New("not found")
	// ErrConflict is the error of a version or session the store has
	// already, such as a version saved by someone else first.
	ErrConflict = errors.New("already saved")
)

// WorkflowVersion is one saved version of a workflow: its file exactly as
// saved, and the name and description the file gives, to list it by.
type WorkflowVersion struct {
	WorkflowID  string
	Version     int
	Name        string
	Description string
	File        string
	SavedAt     time.Time
}

// AgentVersion is one saved version of an agent's definition: its files,
// what its agent.yaml says (name, label, description), and the model
// that runs it, as "connector:name".
type AgentVersion struct {
	AgentID     string
	Version     int
	Name        string
	Label       string
	Description string
	Model       string
	Files       map[string]string
	SavedAt     time.Time
	// Harness is what runs the agent: protocol.HarnessGitagent,
	// protocol.HarnessOwn or protocol.HarnessLive; "" was saved before
	// there was a choice, and is gitagent.
	Harness string
}

// Session is a session the Console started on a computer. AgentID is ""
// for one played as recorded, with no agent.
type Session struct {
	ID              string
	ComputerID      string
	WorkflowID      string
	WorkflowVersion int
	AgentID         string
	AgentVersion    int
	// Rows are the rows' plain cells: a sealed column's are never kept.
	// RowCount is how many there are, given also where the rows are not
	// read (NewestSessions).
	Rows      []map[string]string
	RowCount  int
	StartedAt time.Time
	// EndedAt is zero while the session runs.
	EndedAt time.Time
	Outcome string
	Reason  string
	// Forgotten says Comm Head has deleted its record of the session, so
	// every event is here.
	Forgotten bool
	// TriggerID is the trigger that started the session, "" for one a
	// person started.
	TriggerID string
	// TrialOf is the recording whose draft the session tries before it is
	// saved, "" for a run. A trial plays no saved workflow: its WorkflowID
	// is "", and its WorkflowVersion the draft's, counted from its changes.
	TrialOf string
	// PermissionMode is a chat's, ask or auto (protocol.PermissionAsk and
	// PermissionAuto); "" for a workflow's session.
	PermissionMode string
}

// Event is one of a session's events, as Comm Head sent it: its id and
// kind, and its exact bytes.
type Event struct {
	ID   int64
	Kind string
	Raw  []byte
}
