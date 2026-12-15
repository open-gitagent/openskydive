// Comm Head's health: what it is, what it speaks, and whether its programs run.

package protocol

import "slices"

// The states of a program Comm Head supervises, as Health reports them.
const (
	StateRunning  = "running"
	StateStarting = "starting"
	StateStopped  = "stopped"
)

// Health is the reply of GET /v1/health. The Console reads it as it reads
// events: a field it does not know is ignored, so a newer Comm Head can add
// one.
type Health struct {
	// Build is Comm Head's version, as git describe gave it.
	Build string `json:"build"`
	// Protocols are the protocol versions it speaks.
	Protocols []int `json:"protocols"`
	// System is Go's name for it: windows, darwin or linux.
	System string `json:"system"`
	// Driver and Gitagent are the states of the programs Comm Head runs.
	Driver   string `json:"driver"`
	Gitagent string `json:"gitagent"`
	// DriverError says why the driver last stopped, while it is not
	// running: "desktop-driver: no desktop backend for darwin yet".
	DriverError string `json:"driver_error,omitempty"`
	// Vault is the vault the computer reads its secrets from; nil when it
	// has none.
	Vault *Vault `json:"vault,omitempty"`
	// Screenshots is the computer's screenshots setting (Settings), on or
	// off; "" from a Comm Head too old to have one.
	Screenshots string `json:"screenshots,omitempty"`
	// Browsers names each browser whose extension is connected to the
	// driver, as "chrome" or "edge": its pages are read through the page
	// itself. With none, pages are read through accessibility.
	Browsers []string `json:"browsers,omitempty"`
}

// Speaks reports whether Comm Head speaks protocol version v, so the Console
// can tell a computer needs updating before it sends a session.
func (h Health) Speaks(v int) bool {
	return slices.Contains(h.Protocols, v)
}
