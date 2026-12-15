// The computers, in Postgres.

package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/open-gitagent/openskydive/internal/computers"
	"github.com/open-gitagent/openskydive/internal/protocol"
)

// computerColumns are a computer's columns, in the order scanComputer
// reads them.
const computerColumns = "id, name, address, access_token, health_at, health, health_problem, vault, cert_sha256, triggers_paused"

// ListComputers returns every computer, in no order.
func (p *Postgres) ListComputers(ctx context.Context) ([]computers.Computer, error) {
	rows, err := p.pool.Query(ctx, "SELECT "+computerColumns+" FROM computers")
	if err != nil {
		return nil, fmt.Errorf("list the computers: %w", err)
	}
	list, err := pgx.CollectRows(rows, p.scanComputer)
	if err != nil {
		return nil, fmt.Errorf("list the computers: %w", err)
	}
	return list, nil
}

// GetComputer returns the computer with id.
func (p *Postgres) GetComputer(ctx context.Context, id string) (computers.Computer, error) {
	rows, err := p.pool.Query(ctx, "SELECT "+computerColumns+" FROM computers WHERE id = $1", id)
	if err != nil {
		return computers.Computer{}, fmt.Errorf("read computer %s: %w", id, err)
	}
	c, err := pgx.CollectExactlyOneRow(rows, p.scanComputer)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return computers.Computer{}, fmt.Errorf("%w: %s", computers.ErrNotFound, id)
	case err != nil:
		return computers.Computer{}, fmt.Errorf("read computer %s: %w", id, err)
	}
	return c, nil
}

// PutComputer adds c, or replaces the computer with its id, unless another
// has its name in any capitals. Its access token is kept sealed, bound to
// the computer's id, address, certificate and pause (tokenBinding); its
// vault settings and its certificate's fingerprint hold nothing secret.
func (p *Postgres) PutComputer(ctx context.Context, c computers.Computer) error {
	var at *time.Time
	var health []byte
	problem := ""
	if hc := c.LastHealthCheck; hc != nil {
		at, problem = &hc.At, hc.Problem
		if hc.Health != nil {
			b, err := json.Marshal(hc.Health)
			if err != nil {
				return fmt.Errorf("keep computer %s: %w", c.ID, err)
			}
			health = b
		}
	}
	var vault []byte
	if c.Vault != nil {
		b, err := json.Marshal(c.Vault)
		if err != nil {
			return fmt.Errorf("keep computer %s: %w", c.ID, err)
		}
		vault = b
	}
	_, err := p.pool.Exec(ctx, `INSERT INTO computers (`+computerColumns+`) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (id) DO UPDATE SET name = $2, address = $3, access_token = $4, health_at = $5, health = $6, health_problem = $7, vault = $8,
			cert_sha256 = $9, triggers_paused = $10`,
		c.ID, c.Name, c.Address, p.seal(c.AccessToken, tokenBinding(c.ID, c.Address, c.CertSHA256, c.Paused)), at, health, problem, vault, c.CertSHA256, c.Paused)
	switch {
	case refused(err, keyTaken):
		return fmt.Errorf("%w: %q", computers.ErrNameTaken, c.Name)
	case err != nil:
		return fmt.Errorf("keep computer %s: %w", c.ID, err)
	}
	return nil
}

// DeleteComputer removes the computer with id.
func (p *Postgres) DeleteComputer(ctx context.Context, id string) error {
	tag, err := p.pool.Exec(ctx, "DELETE FROM computers WHERE id = $1", id)
	switch {
	case err != nil:
		return fmt.Errorf("remove computer %s: %w", id, err)
	case tag.RowsAffected() == 0:
		return fmt.Errorf("%w: %s", computers.ErrNotFound, id)
	}
	return nil
}

// scanComputer reads one computer's row, its access token opened.
func (p *Postgres) scanComputer(row pgx.CollectableRow) (computers.Computer, error) {
	var c computers.Computer
	var sealed, health, vault []byte
	var at *time.Time
	var problem string
	if err := row.Scan(&c.ID, &c.Name, &c.Address, &sealed, &at, &health, &problem, &vault, &c.CertSHA256, &c.Paused); err != nil {
		return c, err
	}
	if vault != nil {
		c.Vault = &protocol.VaultSettings{}
		if err := json.Unmarshal(vault, c.Vault); err != nil {
			return c, fmt.Errorf("computer %s's vault: %w", c.ID, err)
		}
	}
	token, err := p.open(sealed, tokenBinding(c.ID, c.Address, c.CertSHA256, c.Paused))
	if err != nil {
		return c, fmt.Errorf("computer %s: %w", c.ID, err)
	}
	c.AccessToken = token
	if at != nil {
		hc := &computers.HealthCheck{At: at.UTC(), Problem: problem}
		if health != nil {
			var h protocol.Health
			if err := json.Unmarshal(health, &h); err != nil {
				return c, fmt.Errorf("computer %s's health: %w", c.ID, err)
			}
			hc.Health = &h
		}
		c.LastHealthCheck = hc
	}
	return c, nil
}
