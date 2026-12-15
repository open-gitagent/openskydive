// The saved versions of workflows and agent definitions, in Postgres.

package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// SaveWorkflow keeps v as its workflow's next version, which must be one
// above the newest, and returns it with the time it was saved.
func (p *Postgres) SaveWorkflow(ctx context.Context, v WorkflowVersion) (WorkflowVersion, error) {
	err := p.saveVersion(ctx, "workflow_versions", "workflow_id", "workflow", v.WorkflowID, v.Version,
		`INSERT INTO workflow_versions (workflow_id, version, name, description, file) VALUES ($1, $2, $3, $4, $5)
		RETURNING saved_at`, []any{v.WorkflowID, v.Version, v.Name, v.Description, v.File}, &v.SavedAt)
	if err != nil {
		return WorkflowVersion{}, err
	}
	v.SavedAt = v.SavedAt.UTC()
	return v, nil
}

// Workflows returns each workflow's newest version, by name.
func (p *Postgres) Workflows(ctx context.Context) ([]WorkflowVersion, error) {
	rows, err := p.pool.Query(ctx, `SELECT * FROM (SELECT DISTINCT ON (workflow_id) `+workflowColumns+`
		FROM workflow_versions ORDER BY workflow_id, version DESC) newest ORDER BY lower(name), workflow_id`)
	if err != nil {
		return nil, fmt.Errorf("list the workflows: %w", err)
	}
	list, err := pgx.CollectRows(rows, scanWorkflow)
	if err != nil {
		return nil, fmt.Errorf("list the workflows: %w", err)
	}
	return list, nil
}

// WorkflowVersion returns version n of workflow id, its newest when n is 0.
func (p *Postgres) WorkflowVersion(ctx context.Context, id string, n int) (WorkflowVersion, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+workflowColumns+` FROM workflow_versions
		WHERE workflow_id = $1 AND ($2 = 0 OR version = $2) ORDER BY version DESC LIMIT 1`, id, n)
	if err != nil {
		return WorkflowVersion{}, fmt.Errorf("read workflow %s: %w", id, err)
	}
	return oneVersion(rows, scanWorkflow, "workflow", id, n)
}

// workflowColumns are a workflow version's columns, in the order
// scanWorkflow reads them.
const workflowColumns = "workflow_id, version, name, description, file, saved_at"

// scanWorkflow reads one workflow version's row.
func scanWorkflow(row pgx.CollectableRow) (WorkflowVersion, error) {
	var v WorkflowVersion
	err := row.Scan(&v.WorkflowID, &v.Version, &v.Name, &v.Description, &v.File, &v.SavedAt)
	v.SavedAt = v.SavedAt.UTC()
	return v, err
}

// SaveAgent keeps v as its agent's next version, as SaveWorkflow does.
func (p *Postgres) SaveAgent(ctx context.Context, v AgentVersion) (AgentVersion, error) {
	err := p.saveVersion(ctx, "agent_versions", "agent_id", "agent", v.AgentID, v.Version,
		`INSERT INTO agent_versions (agent_id, version, name, label, description, model, files, harness)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING saved_at`,
		[]any{v.AgentID, v.Version, v.Name, v.Label, v.Description, v.Model, v.Files, v.Harness}, &v.SavedAt)
	if err != nil {
		return AgentVersion{}, err
	}
	v.SavedAt = v.SavedAt.UTC()
	return v, nil
}

// Agents returns each agent's newest version, by name.
func (p *Postgres) Agents(ctx context.Context) ([]AgentVersion, error) {
	rows, err := p.pool.Query(ctx, `SELECT * FROM (SELECT DISTINCT ON (agent_id) `+agentColumns+`
		FROM agent_versions ORDER BY agent_id, version DESC) newest ORDER BY lower(name), agent_id`)
	if err != nil {
		return nil, fmt.Errorf("list the agents: %w", err)
	}
	list, err := pgx.CollectRows(rows, scanAgent)
	if err != nil {
		return nil, fmt.Errorf("list the agents: %w", err)
	}
	return list, nil
}

// AgentVersion returns version n of agent id, its newest when n is 0.
func (p *Postgres) AgentVersion(ctx context.Context, id string, n int) (AgentVersion, error) {
	rows, err := p.pool.Query(ctx, `SELECT `+agentColumns+` FROM agent_versions
		WHERE agent_id = $1 AND ($2 = 0 OR version = $2) ORDER BY version DESC LIMIT 1`, id, n)
	if err != nil {
		return AgentVersion{}, fmt.Errorf("read agent %s: %w", id, err)
	}
	return oneVersion(rows, scanAgent, "agent", id, n)
}

// agentColumns are an agent version's columns, in the order scanAgent
// reads them.
const agentColumns = "agent_id, version, name, label, description, model, files, saved_at, harness"

// scanAgent reads one agent version's row.
func scanAgent(row pgx.CollectableRow) (AgentVersion, error) {
	var v AgentVersion
	err := row.Scan(&v.AgentID, &v.Version, &v.Name, &v.Label, &v.Description, &v.Model, &v.Files, &v.SavedAt, &v.Harness)
	v.SavedAt = v.SavedAt.UTC()
	return v, err
}

// saveVersion inserts version n of what (a workflow or an agent) with id,
// by insert and its args, scanning the time it was saved into savedAt.
// Version n must follow the newest in table: a version taken is
// ErrConflict, one above a version missing ErrNotFound.
func (p *Postgres) saveVersion(ctx context.Context, table, idColumn, what, id string, n int, insert string, args []any, savedAt any) error {
	if n < 1 {
		return fmt.Errorf("save version %d of %s %s: versions start at 1", n, what, id)
	}
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if n > 1 {
			var before bool
			err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM "+table+" WHERE "+idColumn+" = $1 AND version = $2)", id, n-1).Scan(&before)
			switch {
			case err != nil:
				return fmt.Errorf("save version %d of %s %s: %w", n, what, id, err)
			case !before:
				return fmt.Errorf("%w: version %d of %s %s, to save version %d after", ErrNotFound, n-1, what, id, n)
			}
		}
		err := tx.QueryRow(ctx, insert, args...).Scan(savedAt)
		switch {
		case refused(err, keyTaken):
			return fmt.Errorf("%w: version %d of %s %s", ErrConflict, n, what, id)
		case err != nil:
			return fmt.Errorf("save version %d of %s %s: %w", n, what, id, err)
		}
		return nil
	})
}

// oneVersion reads the one version rows hold, by scan: ErrNotFound when
// they hold none.
func oneVersion[V any](rows pgx.Rows, scan pgx.RowToFunc[V], what, id string, n int) (V, error) {
	v, err := pgx.CollectExactlyOneRow(rows, scan)
	switch {
	case errors.Is(err, pgx.ErrNoRows) && n == 0:
		return v, fmt.Errorf("%w: %s %s", ErrNotFound, what, id)
	case errors.Is(err, pgx.ErrNoRows):
		return v, fmt.Errorf("%w: version %d of %s %s", ErrNotFound, n, what, id)
	case err != nil:
		return v, fmt.Errorf("read %s %s: %w", what, id, err)
	}
	return v, nil
}
