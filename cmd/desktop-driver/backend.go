// The backend for the system the driver runs on.

package main

import "github.com/open-gitagent/openskydive/internal/desktop"

// newBackend makes this system's backend. The Windows, macOS and Linux
// backends each set it in a file built only on that system; on any other
// system it is nil, and the driver says so.
var newBackend func() (desktop.Backend, error)
