// What a vault is to Comm Head, and how a read of one fails.

// Package vault reads secrets by name from the computer's vault, for Comm
// Head to hand to the guard as sealed values. It is the only package that
// reads secrets, and only Comm Head imports it.
package vault

import (
	"context"
	"errors"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// Vault is a computer's vault: Azure Key Vault, AWS Secrets Manager, or a
// pretend one in Comm Head's tests.
type Vault interface {
	// Read signs in once and reads each named secret. The first that fails
	// ends it, with an error that names it and never holds a value.
	Read(ctx context.Context, names []string) (map[string]string, error)
	// Test signs in and checks that the vault answers and lets this
	// computer read, reading nothing back.
	Test(ctx context.Context) error
	// About says which vault it is and how Comm Head signs in to it.
	About() protocol.Vault
}

// The ways a vault refuses a secret it was asked for; a read's error wraps
// one, after the secret's name.
var (
	// ErrNotFound is a secret the vault does not hold.
	ErrNotFound = errors.New("no such secret in the vault")
	// ErrNoAccess is a secret the vault would not give: the identity lacks
	// the role, or the vault's firewall refused the computer.
	ErrNoAccess = errors.New("not allowed to read it")
)
