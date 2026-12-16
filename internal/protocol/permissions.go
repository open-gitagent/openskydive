// What the system lets Comm Head and the driver do on a computer.

package protocol

// Permissions is the reply of GET /v1/permissions and of POST
// /v1/permissions/{name}: what the system lets Comm Head and the driver it
// runs do. On macOS a person grants each in System Settings; Windows and
// Linux ask for neither, so there both are true.
type Permissions struct {
	// Accessibility lets the driver read what is on screen and press and
	// type there.
	Accessibility bool `json:"accessibility"`
	// Screen lets the driver take pictures of the screen.
	Screen bool `json:"screen"`
}

// The permissions a person can be asked for, as POST
// /v1/permissions/{name} names them.
const (
	PermissionAccessibility = "accessibility"
	PermissionScreen        = "screen"
)
