// Permissions on macOS: Accessibility and Screen Recording, which a person
// grants in System Settings to the app that started Comm Head.

package commhead

// #cgo LDFLAGS: -framework ApplicationServices -framework CoreFoundation
// #include <ApplicationServices/ApplicationServices.h>
//
// // osd_ask_accessibility has macOS show its own request for
// // Accessibility, which it shows once.
// static void osd_ask_accessibility(void) {
// 	const void *keys[] = {kAXTrustedCheckOptionPrompt};
// 	const void *values[] = {kCFBooleanTrue};
// 	CFDictionaryRef opts = CFDictionaryCreate(NULL, keys, values, 1,
// 		&kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
// 	AXIsProcessTrustedWithOptions(opts);
// 	CFRelease(opts);
// }
import "C"

import (
	"os/exec"

	"github.com/open-gitagent/openskydive/internal/protocol"
)

// settingsPanes are the pages of System Settings where each permission is
// granted.
var settingsPanes = map[string]string{
	protocol.PermissionAccessibility: "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility",
	protocol.PermissionScreen:        "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture",
}

// systemPermissions asks macOS what it lets this program do. Screen
// Recording granted while Comm Head runs is seen only after it starts
// again: macOS decides it once for a running program.
func systemPermissions() protocol.Permissions {
	return protocol.Permissions{Accessibility: bool(C.AXIsProcessTrusted() != 0), Screen: bool(C.CGPreflightScreenCaptureAccess())}
}

// askSystemPermission has macOS show its own request for the permission
// name, which adds this program to the list in System Settings, and opens
// that list, as macOS shows its request only once.
func askSystemPermission(name string) error {
	if name == protocol.PermissionAccessibility {
		C.osd_ask_accessibility()
	} else {
		C.CGRequestScreenCaptureAccess()
	}
	return exec.Command("open", settingsPanes[name]).Run()
}
