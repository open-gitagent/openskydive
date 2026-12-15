// The running and installed apps, and starting one.

package linux

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

// Apps lists the running apps, one for each process with a window, then
// the installed ones, each with its desktop entry's command as its launch
// path.
func (b *Backend) Apps(context.Context) ([]desktop.App, error) {
	ws, err := b.x.windows()
	if err != nil {
		return nil, err
	}
	var out []desktop.App
	running := map[int]bool{}
	for _, w := range ws {
		if w.PID > 0 && !running[w.PID] {
			running[w.PID] = true
			out = append(out, desktop.App{Name: w.App, PID: w.PID})
		}
	}
	for _, e := range entries() {
		out = append(out, desktop.App{Name: e.name, LaunchPath: launchLine(e)})
	}
	return out, nil
}

// Launch starts an app in a session of its own, so it outlives the driver,
// with ACCESSIBILITY_ENABLED=1, which Chromium and the apps built on it
// read before they publish their elements to AT-SPI.
func (b *Backend) Launch(_ context.Context, name, launchPath string, urls []string) (int, error) {
	args, err := command(name, launchPath, urls)
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = append(os.Environ(), "ACCESSIBILITY_ENABLED=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start %s: %w", args[0], err)
	}
	go cmd.Wait() // reaped when it exits
	return cmd.Process.Pid, nil
}
