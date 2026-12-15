// The store in Postgres: opening it, bringing its tables up to date, and
// sealing the secrets it keeps, each bound to its row.

package store

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// KeySize is the size of the key the secrets kept are sealed with, in
// bytes: the Comm Head access tokens, the triggers' secrets and their
// records' fields.
const KeySize = 32

// migrations are the SQL files that bring the tables up to date, applied
// in the order of their numbers.
//
//go:embed migrations/*.sql
var migrations embed.FS

// Postgres keeps the Console's records in a Postgres database.
type Postgres struct {
	pool *pgxpool.Pool
	aead cipher.AEAD
}

// Open connects to the database at url, applies the migrations it has not
// yet, and returns the store. key, KeySize bytes, seals the secrets it
// keeps: the Comm Head access tokens, the triggers' secrets, and a
// trigger's records' fields.
func Open(ctx context.Context, url string, key []byte) (*Postgres, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("open the store: the key is %d bytes, not %d", len(key), KeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("open the store: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("open the store: %w", err)
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("open the store: %w", err)
	}
	p := &Postgres{pool: pool, aead: aead}
	if err := p.migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return p, nil
}

// Close ends the store's connections.
func (p *Postgres) Close() {
	p.pool.Close()
}

// migrate applies each migration above the database's schema_version, in
// order, each in a transaction with the version it brings. The table is
// locked first, so two programs starting at once apply each one once.
func (p *Postgres) migrate(ctx context.Context) error {
	if _, err := p.pool.Exec(ctx, "CREATE TABLE IF NOT EXISTS schema_version (version integer NOT NULL)"); err != nil {
		return fmt.Errorf("bring the tables up to date: %w", err)
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return fmt.Errorf("bring the tables up to date: %w", err)
	}
	slices.Sort(files)
	for _, file := range files {
		n, err := strconv.Atoi(strings.SplitN(path.Base(file), "_", 2)[0])
		if err != nil {
			return fmt.Errorf("bring the tables up to date: %s has no number", file)
		}
		if err := p.apply(ctx, file, n); err != nil {
			return fmt.Errorf("bring the tables up to date with %s: %w", file, err)
		}
	}
	return nil
}

// rebinds are what migrations seal the secrets kept anew with, by the
// migration's number, in its own transaction: 009 binds to its row each
// secret kept before secrets were bound, and 011 binds each access token
// to its computer's certificate and pause too. Only then is a secret opened
// bound to less than its row now is: a value in an older form, written to
// the database later, never opens, whatever the sealing table says.
var rebinds = map[int]func(p *Postgres, ctx context.Context, tx pgx.Tx) error{
	9:  (*Postgres).bindToRows,
	11: (*Postgres).bindToCertificates,
}

// apply runs migration file, number n, unless the database has it, and
// seals the secrets kept anew as it says (rebinds), in its transaction.
func (p *Postgres) apply(ctx context.Context, file string, n int) error {
	sql, err := migrations.ReadFile(file)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, p.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "LOCK TABLE schema_version"); err != nil {
			return err
		}
		var at int
		if err := tx.QueryRow(ctx, "SELECT coalesce(max(version), 0) FROM schema_version").Scan(&at); err != nil {
			return err
		}
		if at >= n {
			return nil
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			return err
		}
		if rebind := rebinds[n]; rebind != nil {
			if err := rebind(p, ctx, tx); err != nil {
				return fmt.Errorf("seal the secrets kept anew: %w", err)
			}
		}
		_, err := tx.Exec(ctx, "INSERT INTO schema_version (version) VALUES ($1)", n)
		return err
	})
}

// boundTo is what a secret is bound to as it is sealed: the column it is
// kept in and its row's ids, such as "computers.access_token", "c_1" and
// the computer's address. A sealed value copied to another row or column,
// or kept in a row changed in the database, then cannot be opened.
func boundTo(column string, row ...string) []byte {
	return []byte(strings.Join(append([]string{column}, row...), "\x00"))
}

// tokenBinding is what a computer's access token is bound to: its id, its
// address, the certificate pinned for it and whether its triggers are
// paused. Any of them changed in the database, rather than through the
// store, which seals the token again, leaves the token unopened, and the
// Console reaches the computer with no token, which the dispatcher plays
// no trigger's records on.
func tokenBinding(id, address, cert string, paused bool) []byte {
	return boundTo("computers.access_token", id, address, cert, strconv.FormatBool(paused))
}

// seal encrypts a secret to keep it, bound to its row (boundTo): a
// computer's access token, a trigger's secret, a record's fields; nil for
// none.
func (p *Postgres) seal(secret string, bound []byte) []byte {
	if secret == "" {
		return nil
	}
	nonce := make([]byte, p.aead.NonceSize())
	rand.Read(nonce)
	return p.aead.Seal(nonce, nonce, []byte(secret), bound)
}

// open decrypts a secret seal kept, bound to bound; "" for none.
func (p *Postgres) open(sealed, bound []byte) (string, error) {
	if len(sealed) == 0 {
		return "", nil
	}
	n := p.aead.NonceSize()
	if len(sealed) < n {
		return "", errors.New("the secret kept is cut short")
	}
	plain, err := p.aead.Open(nil, sealed[:n], sealed[n:], bound)
	if err != nil {
		return "", errors.New("the secret kept cannot be opened with this key (CONSOLE_KEY), or its row was changed: give it again")
	}
	return string(plain), nil
}

// sealedCell is one secret kept, for a migration that seals it anew
// (rebinds): the statement that writes it back, its new value $1 and its
// row's ids after; those ids; its value as kept; what it was bound to and
// what it is bound to now.
type sealedCell struct {
	update   string
	ids      []any
	sealed   []byte
	from, to []byte
}

// sealAnew seals each of cells anew, bound to what it is bound to now,
// in tx. One already bound so is left; one that opens neither way, sealed
// with another key, is left as it is and cannot be opened: it is given
// again.
func (p *Postgres) sealAnew(ctx context.Context, tx pgx.Tx, cells []sealedCell) error {
	for _, c := range cells {
		if _, err := p.open(c.sealed, c.to); err == nil {
			continue
		}
		plain, err := p.open(c.sealed, c.from)
		if err != nil {
			continue
		}
		if _, err := tx.Exec(ctx, c.update, append([]any{p.seal(plain, c.to)}, c.ids...)...); err != nil {
			return err
		}
	}
	return nil
}

// bindToRows binds to its row each secret kept bound to nothing, as
// migration 009 makes secrets bound: the computers' access tokens (to
// their id and address, as the table then is), the triggers' two secrets,
// the records' fields; and marks the sealing table 2.
func (p *Postgres) bindToRows(ctx context.Context, tx pgx.Tx) error {
	var cells []sealedCell
	var id, other string
	var sealed, more []byte
	// A query's error comes back from ForEachRow, as pgx allows.
	rows, _ := tx.Query(ctx, "SELECT id, address, access_token FROM computers WHERE access_token IS NOT NULL")
	if _, err := pgx.ForEachRow(rows, []any{&id, &other, &sealed}, func() error {
		cells = append(cells, sealedCell{"UPDATE computers SET access_token = $1 WHERE id = $2", []any{id}, sealed, nil,
			boundTo("computers.access_token", id, other)})
		return nil
	}); err != nil {
		return err
	}
	rows, _ = tx.Query(ctx, "SELECT id, secret, callback_secret FROM triggers")
	if _, err := pgx.ForEachRow(rows, []any{&id, &sealed, &more}, func() error {
		cells = append(cells, sealedCell{"UPDATE triggers SET secret = $1 WHERE id = $2", []any{id}, sealed, nil, boundTo("triggers.secret", id)},
			sealedCell{"UPDATE triggers SET callback_secret = $1 WHERE id = $2", []any{id}, more, nil, boundTo("triggers.callback_secret", id)})
		return nil
	}); err != nil {
		return err
	}
	rows, _ = tx.Query(ctx, "SELECT trigger_id, id, fields FROM trigger_records WHERE fields IS NOT NULL")
	if _, err := pgx.ForEachRow(rows, []any{&other, &id, &sealed}, func() error {
		cells = append(cells, sealedCell{"UPDATE trigger_records SET fields = $1 WHERE trigger_id = $2 AND id = $3", []any{other, id},
			sealed, nil, boundTo("trigger_records.fields", other, id)})
		return nil
	}); err != nil {
		return err
	}
	if err := p.sealAnew(ctx, tx, cells); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "UPDATE sealing SET version = 2")
	return err
}

// bindToCertificates binds each access token, bound to its computer's id
// and address since 009, to its certificate and pause too
// (tokenBinding), as migration 011 makes them bound.
func (p *Postgres) bindToCertificates(ctx context.Context, tx pgx.Tx) error {
	var cells []sealedCell
	var id, address, cert string
	var paused bool
	var sealed []byte
	rows, _ := tx.Query(ctx, "SELECT id, address, cert_sha256, triggers_paused, access_token FROM computers WHERE access_token IS NOT NULL")
	if _, err := pgx.ForEachRow(rows, []any{&id, &address, &cert, &paused, &sealed}, func() error {
		cells = append(cells, sealedCell{"UPDATE computers SET access_token = $1 WHERE id = $2", []any{id}, sealed,
			boundTo("computers.access_token", id, address), tokenBinding(id, address, cert, paused)})
		return nil
	}); err != nil {
		return err
	}
	return p.sealAnew(ctx, tx, cells)
}

// The codes Postgres refuses a row with that the store tells apart: a key
// another row has, and a row it refers to that is not there.
const (
	keyTaken    = "23505"
	referMissed = "23503"
)

// refused reports whether err is Postgres refusing a row with code.
func refused(err error, code string) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == code
}
