// Permissions on Windows: the system asks a person for none.

package commhead

import "github.com/open-gitagent/openskydive/internal/protocol"

// systemPermissions says Comm Head may do all it needs: this system asks
// for no permission.
func systemPermissions() protocol.Permissions {
	return protocol.Permissions{Accessibility: true, Screen: true}
}

// askSystemPermission does nothing: there is nothing to grant.
func askSystemPermission(string) error {
	return nil
}
