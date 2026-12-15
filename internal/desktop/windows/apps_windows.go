// The installed apps (the Start Menu, the Store apps and App Paths), and
// starting one through the shell, as a double click would.

package windows

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	sys "golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

var (
	shell32                  = sys.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW      = shell32.NewProc("ShellExecuteExW")
	procSHGetKnownFolderItem = shell32.NewProc("SHGetKnownFolderItem")
)

// appPathsKey is the registry key of App Paths, the names Windows' Run box
// knows.
const appPathsKey = `Software\Microsoft\Windows\CurrentVersion\App Paths`

// errAppNotFound means no installed app has the name asked for.
var errAppNotFound = errors.New("no such app")

// ShellExecuteEx's flags and COM's, for starting an app.
const (
	seeMaskNoCloseProcess = 0x00000040
	seeMaskNoAsync        = 0x00000100
	seeMaskFlagNoUI       = 0x00000400
	swShowNormal          = 1
	coinitDisableOLE1DDE  = 0x4
)

// shortcut is an app the shell starts: its name, and the shortcut file or
// path that starts it.
type shortcut struct{ name, path string }

// shortcuts reads the Start Menu, the computer's and the person's, leaving
// out uninstallers.
func shortcuts() []shortcut {
	var out []shortcut
	for _, id := range []*sys.KNOWNFOLDERID{sys.FOLDERID_CommonPrograms, sys.FOLDERID_Programs} {
		root, err := sys.KnownFolderPath(id, 0)
		if err != nil {
			continue
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.EqualFold(filepath.Ext(p), ".lnk") {
				return nil
			}
			name := strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
			if !strings.HasPrefix(strings.ToLower(name), "uninstall") {
				out = append(out, shortcut{name, p})
			}
			return nil
		})
	}
	return out
}

// maxStoreApps bounds a read of the Apps folder.
const maxStoreApps = 2000

// storeApps reads the packaged apps, such as Terminal, Calculator,
// Settings and Copilot, from the shell's Apps folder, as the Start Menu
// has no shortcut file for them. Each comes with the path the shell starts
// it by: shell:AppsFolder\ and its app id.
func storeApps() []shortcut {
	defer shellThread()()
	var folder com
	if r, _, _ := procSHGetKnownFolderItem.Call(uintptr(unsafe.Pointer(sys.FOLDERID_AppsFolder)), 0, 0, uintptr(unsafe.Pointer(&iidIShellItem)), uintptr(unsafe.Pointer(&folder.p))); failed(uint32(r)) || folder.isNil() {
		return nil
	}
	defer folder.release()
	var items com
	if hr := folder.callValPtrPtrOut(slotShellItemBindToHandler, 0, unsafe.Pointer(&bhidEnumItems), unsafe.Pointer(&iidIEnumShellItems), unsafe.Pointer(&items.p)); failed(hr) || items.isNil() {
		return nil
	}
	defer items.release()
	var out []shortcut
	for range maxStoreApps {
		var item com
		var got uint32
		if hr := items.callValPtrOut(slotEnumShellItemsNext, 1, unsafe.Pointer(&item.p), unsafe.Pointer(&got)); hr != 0 || got != 1 || item.isNil() {
			break
		}
		name, id := displayName(item, sigdnNormalDisplay), displayName(item, sigdnParentRelativeParsing)
		item.release()
		if name != "" && strings.Contains(id, "!") { // a package's app; the others have shortcuts
			out = append(out, shortcut{name, `shell:AppsFolder\` + id})
		}
	}
	return out
}

// displayName is a shell item's name of one kind.
func displayName(item com, kind uint32) string {
	var p *uint16
	if hr := item.callValOut(slotShellItemGetDisplayName, uintptr(kind), unsafe.Pointer(&p)); failed(hr) || p == nil {
		return ""
	}
	defer sys.CoTaskMemFree(unsafe.Pointer(p))
	return sys.UTF16PtrToString(p)
}

// packageName is the short name in a packaged app's path, WindowsTerminal
// in shell:AppsFolder\Microsoft.WindowsTerminal_8wekyb3d8bbwe!App: the
// name a person may know it by when its display name is shorter
// ("Terminal").
func packageName(path string) string {
	id := strings.TrimPrefix(path, `shell:AppsFolder\`)
	if i := strings.IndexAny(id, "_!"); i >= 0 {
		id = id[:i]
	}
	return id[strings.LastIndexByte(id, '.')+1:]
}

// appPaths reads App Paths, the computer's and the person's, by program
// name in lower case.
func appPaths() map[string]string {
	out := map[string]string{}
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		k, err := registry.OpenKey(root, appPathsKey, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue
		}
		names, _ := k.ReadSubKeyNames(-1)
		k.Close()
		for _, n := range names {
			sk, err := registry.OpenKey(root, appPathsKey+`\`+n, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			v, typ, err := sk.GetStringValue("")
			sk.Close()
			if err != nil || v == "" {
				continue
			}
			if typ == registry.EXPAND_SZ {
				if x, err := registry.ExpandString(v); err == nil {
					v = x
				}
			}
			if _, seen := out[strings.ToLower(n)]; !seen {
				out[strings.ToLower(n)] = strings.Trim(v, `"`)
			}
		}
	}
	return out
}

// apps lists the running apps, one for each process with a window, then
// the installed ones by name.
func apps() ([]desktop.App, error) {
	ws, err := windows()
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
	var installed []desktop.App
	links := shortcuts()
	for _, s := range links {
		installed = append(installed, desktop.App{Name: s.name, LaunchPath: s.path})
	}
	for _, s := range storeApps() {
		if !slices.ContainsFunc(links, func(l shortcut) bool { return desktop.SameName(l.name, s.name) }) {
			installed = append(installed, desktop.App{Name: s.name, LaunchPath: s.path})
		}
	}
	for exe, path := range appPaths() {
		installed = append(installed, desktop.App{Name: strings.TrimSuffix(exe, ".exe"), LaunchPath: path})
	}
	sort.Slice(installed, func(i, j int) bool { return strings.ToLower(installed[i].Name) < strings.ToLower(installed[j].Name) })
	return append(out, installed...), nil
}

// resolve finds what to start, and the arguments to start it with: a
// launch path as given (a program and its arguments), or else the Start
// Menu shortcut, App Paths entry, packaged app or command of that name.
// Names match loosely, as desktop.SameName says.
//
// A command found only on the PATH is never a script: a .cmd such as
// npx.cmd runs through cmd.exe with whatever urls follow it. A shortcut or
// an App Paths entry is an installed app, and starts as its installer
// made it; a launch path runs as written.
func resolve(name, launchPath string) (string, string, error) {
	if file, args := splitCommand(launchPath); file != "" {
		return file, args, nil
	}
	name = strings.TrimSpace(name)
	for _, s := range shortcuts() {
		if desktop.SameName(s.name, name) {
			return s.path, "", nil
		}
	}
	for k, p := range appPaths() {
		if desktop.SameName(strings.TrimSuffix(k, ".exe"), name) {
			return p, "", nil
		}
	}
	for _, s := range storeApps() {
		if desktop.SameName(s.name, name) || desktop.SameName(packageName(s.path), name) {
			return s.path, "", nil
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		if desktop.Script(p) {
			return "", "", fmt.Errorf("%q is the script %s on the PATH, which open_app never runs by name: give its launch_path", name, p)
		}
		return p, "", nil
	}
	return "", "", fmt.Errorf("%w %q: find_apps lists the installed ones", errAppNotFound, name)
}

// launchLimit bounds the shell's start of an app: a shell extension or a
// DDE handoff can keep ShellExecuteEx from returning.
const launchLimit = 15 * time.Second

// launch starts an app through the shell, as a double click would, and
// returns its pid when the shell gives one. A launcher, or an app already
// running, may hand off to another process; then the pid is 0.
func launch(ctx context.Context, name, launchPath string, urls []string) (int, error) {
	file, given, err := resolve(name, launchPath)
	if err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	type started struct {
		pid int
		err error
	}
	// turn settles, once, which came first: the shell starting the app or
	// the caller leaving. A stopped launch never starts the app, and one the
	// shell has begun is reported as begun.
	var turn atomic.Int32        // 0 pending, 1 started, 2 abandoned
	out := make(chan started, 1) // the shell's answer, even after the caller left
	go func() {
		pid, err := shellOpen(file, given, urls, func() bool { return turn.CompareAndSwap(0, 1) })
		out <- started{pid, err}
	}()
	in, cancel := context.WithTimeout(ctx, launchLimit)
	defer cancel()
	select {
	case s := <-out:
		return s.pid, s.err
	case <-in.Done():
		if turn.CompareAndSwap(0, 2) {
			return 0, fmt.Errorf("start %s: %w", file, in.Err()) // the shell had not begun: nothing starts
		}
		return 0, fmt.Errorf("the Windows shell has not finished starting %s; it may still start, so find its windows before opening it again", file)
	}
}

// shellThread readies the calling goroutine's thread for the shell, which
// may use COM: locked, in a single-threaded apartment. The func it returns
// undoes that.
func shellThread() func() {
	runtime.LockOSThread()
	err := sys.CoInitializeEx(0, sys.COINIT_APARTMENTTHREADED|coinitDisableOLE1DDE)
	return func() {
		if err == nil || errors.Is(err, syscall.Errno(hrFalse)) {
			sys.CoUninitialize()
		}
		runtime.UnlockOSThread()
	}
}

// shortcutTarget is a shortcut's program and arguments, read with the
// shell's own reader. It is false for a shortcut to something else, such
// as a shell folder or a Store app.
func shortcutTarget(path string) (target, args string, ok bool) {
	defer shellThread()()
	link, hr := coCreate(&clsidShellLink, &iidIShellLinkW)
	if failed(hr) || link.isNil() {
		return "", "", false
	}
	defer link.release()
	var file com
	if hr := link.callPtrOut(slotQueryInterface, unsafe.Pointer(&iidIPersistFile), unsafe.Pointer(&file.p)); failed(hr) || file.isNil() {
		return "", "", false
	}
	defer file.release()
	p, err := sys.UTF16PtrFromString(path)
	if err != nil {
		return "", "", false
	}
	if hr := file.callPtrVal(slotPersistFileLoad, unsafe.Pointer(p), stgmRead); failed(hr) {
		return "", "", false
	}
	buf := make([]uint16, sys.MAX_LONG_PATH)
	if hr := link.callPtrValPtrVal(slotShellLinkGetPath, unsafe.Pointer(&buf[0]), uintptr(len(buf)), nil, 0); hr != 0 { // S_FALSE: no program
		return "", "", false
	}
	target = fromUTF16(buf)
	buf = make([]uint16, 32768)
	if hr := link.callPtrVal(slotShellLinkGetArguments, unsafe.Pointer(&buf[0]), uintptr(len(buf))); !failed(hr) {
		args = fromUTF16(buf)
	}
	return target, args, target != ""
}

// errLeft means the caller left before the shell began starting the app.
var errLeft = errors.New("the launch was stopped before the app started")

// shellOpen starts a file through the shell's "open", with the arguments
// given and the urls, if begin still allows it just before. A shortcut to
// a Chromium browser starts the browser itself, so it gets the flags it
// needs.
func shellOpen(file, given string, urls []string, begin func() bool) (int, error) {
	defer shellThread()()
	if strings.EqualFold(filepath.Ext(file), ".lnk") {
		if target, args, ok := shortcutTarget(file); ok && chromiumExes[strings.ToLower(baseName(target))] {
			file, given = target, strings.TrimSpace(args+" "+given)
		}
	}
	params := strings.TrimSpace(given + " " + quoteArgs(launchArgs(file, urls)))
	verb, _ := sys.UTF16PtrFromString("open")
	f, err := sys.UTF16PtrFromString(file)
	if err != nil {
		return 0, fmt.Errorf("launch_path %q: %w", file, err)
	}
	var p *uint16
	if params != "" {
		if p, err = sys.UTF16PtrFromString(params); err != nil {
			return 0, fmt.Errorf("urls: %w", err)
		}
	}
	info := shellExecuteInfo{Mask: seeMaskNoCloseProcess | seeMaskNoAsync | seeMaskFlagNoUI, Verb: verb, File: f, Parameters: p, Show: swShowNormal}
	info.Size = uint32(unsafe.Sizeof(info))
	if !begin() {
		return 0, errLeft
	}
	r, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info)))
	runtime.KeepAlive(verb)
	runtime.KeepAlive(f)
	runtime.KeepAlive(p)
	if uint32(r) == 0 {
		return 0, fmt.Errorf("start %s: %v", file, callErr)
	}
	if info.Process == 0 {
		return 0, nil
	}
	h := sys.Handle(info.Process)
	defer sys.CloseHandle(h)
	pid, err := sys.GetProcessId(h)
	if err != nil {
		return 0, nil
	}
	return int(pid), nil
}
