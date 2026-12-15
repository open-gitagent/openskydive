// The audit log, each change made through the Console, in Postgres.

package store

import (
	"context"
	"fmt"
	"time"
)

// AuditEntry is one change made through the Console: when, who made it,
// what was done, to what, and what changed in words, never a secret. The
// store gives it its ID and time.
type AuditEntry struct {
	ID      int64
	At      time.Time
	Actor   string
	Action  string
	Subject string
	Detail  string
}

// AddAudit keeps e in the audit log.
func (p *Postgres) AddAudit(ctx context.Context, e AuditEntry) error {
	_, err := p.pool.Exec(ctx, `INSERT INTO audit (actor, action, subject, detail) VALUES ($1, $2, $3, $4)`,
		e.Actor, e.Action, e.Subject, e.Detail)
	if err != nil {
		return fmt.Errorf("keep the audit entry %s %s: %w", e.Action, e.Subject, err)
	}
	return nil
}

// Audit returns the newest limit entries of the audit log, the newest
// first.
func (p *Postgres) Audit(ctx context.Context, limit int) ([]AuditEntry, error) {
	rows, err := p.pool.Query(ctx, `SELECT id, at, actor, action, subject, detail FROM audit ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("read the audit log: %w", err)
	}
	defer rows.Close()
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.At, &e.Actor, &e.Action, &e.Subject, &e.Detail); err != nil {
			return nil, fmt.Errorf("read the audit log: %w", err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the audit log: %w", err)
	}
	return out, nil
}
