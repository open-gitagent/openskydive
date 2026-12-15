// The Java Access Bridge reader: reading a Java window's elements (Swing,
// AWT, Oracle Forms) through the bridge, and acting on them.

package windows

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	sys "golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/open-gitagent/openskydive/internal/desktop"
)

const (
	// jabDLL is the bridge's 64-bit client DLL.
	jabDLL = "windowsaccessbridge-64.dll"
	// maxJavaChildren is the most items in view of one table, list or tree
	// that a read reads.
	maxJavaChildren = 500
	// maxTreeVisits is the most items of one tree a read visits, in view
	// or not.
	maxTreeVisits = 2000
	// javaReadBudget bounds one read of a window: a stalled JVM takes
	// seconds per call.
	javaReadBudget = 8 * time.Second
	// javaHelloWait is how long to wait for a JVM the bridge has not heard
	// from yet.
	javaHelloWait = 2 * time.Second
	// javaSlow is how long a failed call took if it timed out: the bridge
	// gives up after 4 seconds.
	javaSlow = 3 * time.Second
	// javaCloseLimit bounds handing every element back as the driver ends.
	javaCloseLimit = 2 * time.Second
	// javaCheckLimit bounds asking whether the bridge sees a window: the
	// wait for its JVM, and a timeout or two.
	javaCheckLimit = 12 * time.Second
)

// The message pump's flags: PM_REMOVE, QS_ALLINPUT and MWMO_INPUTAVAILABLE.
const (
	pmRemove           = 0x0001
	qsAllInput         = 0x04ff
	mwmoInputAvailable = 0x0004
)

var (
	procPeekMessageW              = user32.NewProc("PeekMessageW")
	procTranslateMessage          = user32.NewProc("TranslateMessage")
	procDispatchMessageW          = user32.NewProc("DispatchMessageW")
	procMsgWaitForMultipleObjects = user32.NewProc("MsgWaitForMultipleObjectsEx")
)

// errJavaBusy means the bridge gave up on a call because the app's event
// thread is busy, behind a modal dialog or on a long task. Its elements
// are not gone.
var errJavaBusy = errors.New("the Java app is not answering (its event thread is busy, perhaps behind a dialog): use a screenshot and points, or try again shortly")

// jab is the Java Access Bridge reader.
//
// The bridge's DLL finds JVMs through window messages, so one locked
// thread loads it, pumps those messages for the life of the process, and
// makes every bridge call: the DLL's list of JVMs changes as that thread
// handles messages, with no lock. The DLL of this computer's Java is
// loaded as the backend starts; without one, the DLL in a Java app's own
// Java is loaded the first time one of its windows is read, when the app
// may lend it (loadOwn).
type jab struct {
	w *worker // the thread's queue, served once a DLL is loaded

	mu    sync.Mutex
	dll   string            // the loaded DLL's path, "" until one is loaded
	tried map[string]string // the apps whose own Java was searched for the DLL, with why none was loaded

	// Set by the thread before it says the DLL is loaded.
	wake  sys.Handle // set when work is queued
	procs map[string]uintptr

	// Used on the thread only.
	unseen  map[uintptr]bool    // AWT windows the bridge did not know after waiting
	stalled map[int32][]int64   // JVMs that timed out a call, and the elements waiting to go back to them
	live    map[javaObject]bool // elements held, handed back as the driver ends
	hwnd    sys.HWND            // the window being read
	until   time.Time           // the read's deadline
	cut     string              // why the read stopped early
}

// javaObject is a Java element: its JVM, and a global reference there.
type javaObject struct {
	vm int32
	ac int64
}

// jabExports are the DLL's functions the reader needs: without any of
// them, the DLL is not used.
var jabExports = []string{
	"Windows_run", "isJavaWindow", "getAccessibleContextFromHWND", "getAccessibleContextInfo",
	"getAccessibleChildFromContext", "releaseJavaObject", "getAccessibleTableInfo", "getAccessibleTableCellInfo",
	"setTextContents", "requestFocus", "getAccessibleTextInfo", "getAccessibleTextRange",
	"getCurrentAccessibleValueFromContext",
}

// jabCandidates are where the bridge's DLL may be, in order: beside the
// driver's own program, for a computer whose only Java is 32-bit and so
// has no 64-bit DLL; System32, where some installers copy it; $JAVA_HOME;
// the Java homes in the registry; then the usual install folders. In each
// Java home it is in bin, or in jre\bin for a JDK 8.
func jabCandidates() []string {
	var out []string
	if exe, err := os.Executable(); err == nil {
		out = append(out, filepath.Join(filepath.Dir(exe), jabDLL))
	}
	if sys32, err := sys.GetSystemDirectory(); err == nil {
		out = append(out, filepath.Join(sys32, jabDLL))
	}
	homes := registryJavaHomes()
	if h := os.Getenv("JAVA_HOME"); h != "" {
		homes = append([]string{h}, homes...)
	}
	for _, env := range []string{"ProgramFiles", "ProgramW6432"} {
		pf := os.Getenv(env)
		if pf == "" {
			continue
		}
		for _, vendor := range []string{"Java", "Eclipse Adoptium", "Microsoft", "Amazon Corretto", "Zulu", "BellSoft"} {
			dirs, _ := filepath.Glob(filepath.Join(pf, vendor, "*"))
			homes = append(homes, dirs...)
		}
	}
	for _, h := range homes {
		out = append(out, filepath.Join(h, "bin", jabDLL), filepath.Join(h, "jre", "bin", jabDLL))
	}
	return out
}

// registryJavaHomes reads the Java homes Oracle's installers record, under
// SOFTWARE\JavaSoft\<product>\<version> as JavaHome.
func registryJavaHomes() []string {
	var out []string
	for _, product := range []string{"JDK", "JRE", "Java Runtime Environment", "Java Development Kit"} {
		base := `SOFTWARE\JavaSoft\` + product
		k, err := registry.OpenKey(registry.LOCAL_MACHINE, base, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue
		}
		versions, _ := k.ReadSubKeyNames(-1)
		k.Close()
		for _, v := range versions {
			vk, err := registry.OpenKey(registry.LOCAL_MACHINE, base+`\`+v, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			if home, _, err := vk.GetStringValue("JavaHome"); err == nil && home != "" {
				out = append(out, home)
			}
			vk.Close()
		}
	}
	return out
}

// appJavaCandidates are where an app that brings its own Java keeps the
// bridge's DLL, from the path of the app's program: beside it, or in the
// bin folder of a runtime next to it (jre, jbr).
func appJavaCandidates(exe string) []string {
	if exe == "" {
		return nil
	}
	dir := filepath.Dir(exe)
	var out []string
	for _, d := range []string{dir, filepath.Join(dir, "jre", "bin"), filepath.Join(dir, "..", "bin"), filepath.Join(dir, "..", "jre", "bin"), filepath.Join(dir, "..", "jbr", "bin")} {
		out = append(out, filepath.Join(d, jabDLL))
	}
	return out
}

// newJAB makes the Java Access Bridge reader, and loads the DLL of this
// computer's Java when it has one.
func newJAB() *jab {
	j := &jab{tried: map[string]string{}, unseen: map[uintptr]bool{}, stalled: map[int32][]int64{}, live: map[javaObject]bool{}}
	j.w = &worker{api: "the Java Access Bridge", wake: func() { sys.SetEvent(j.wake) }}
	j.load(jabCandidates())
	return j
}

// load loads the DLL from the first candidate that has it, on a thread of
// its own, unless one is loaded already, and reports whether one is. The
// caller holds j.mu, or has not shared j yet.
func (j *jab) load(candidates []string) bool {
	if j.dll != "" {
		return true
	}
	ready := make(chan string, 1)
	go j.loop(ready, candidates)
	j.dll = <-ready
	return j.dll != ""
}

// noBridge says a Java window is read without the bridge because none was
// found for it.
const noBridge = "a Java app: no Java Access Bridge was found for it (in this computer's Java or the app's own)"

// loadFor makes sure a DLL is loaded for a Java window's app: this
// computer's Java's, loaded at the start, or else the one in the app's own
// Java, searched the first time one of its windows is read. It answers why
// none is loaded, "" when one is.
func (j *jab) loadFor(pid int) string {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.dll != "" {
		return ""
	}
	exe := processImage(uint32(pid))
	if exe == "" {
		return noBridge
	}
	if why, tried := j.tried[exe]; tried {
		return why
	}
	why := j.loadOwn(uint32(pid), exe)
	j.tried[exe] = why
	return why
}

// loadOwn loads the DLL in a Java app's own Java, and answers why it did
// not, "" when it did. A program could put a DLL of its own making beside
// itself and open a window of Java's class, so the driver loads one only
// from a folder only administrators change (Program Files, or a Java home
// the computer's installers recorded), and only for an app with at least
// the driver's privilege. One it refuses is said on stderr too, which Comm
// Head logs, and the window is read through UI Automation. The caller
// holds j.mu.
func (j *jab) loadOwn(pid uint32, exe string) string {
	protected := protectedFolders()
	var safe, open []string
	for _, p := range appJavaCandidates(exe) {
		switch _, err := os.Stat(p); {
		case err != nil:
		case inFolder(p, protected):
			safe = append(safe, p)
		default:
			open = append(open, p)
		}
	}
	theirs, denied := integrity(pid)
	lesser := !denied && (theirs == 0 || theirs < ownIntegrity())
	var why string
	switch {
	case len(safe) > 0 && !lesser && j.load(safe):
		return ""
	case len(safe) > 0 && lesser:
		why = "its app runs with less privilege than the driver, so the Java Access Bridge of its own Java is not loaded"
	case len(open) > 0:
		why = "the Java Access Bridge of its own Java (" + open[0] + ") is in a folder people other than administrators can change, so it is not loaded: install a 64-bit Java 8 or later under Program Files, whose bridge is"
	default:
		return noBridge
	}
	fmt.Fprintf(os.Stderr, "desktop-driver: a Java app (%s): %s\n", exe, why)
	return "a Java app: " + why
}

// protectedFolders are the folders only administrators change, where a
// Java app's own Java Access Bridge may be loaded from: Program Files,
// both of them, and the Java homes the computer's installers recorded.
func protectedFolders() []string {
	var out []string
	for _, id := range []*sys.KNOWNFOLDERID{sys.FOLDERID_ProgramFiles, sys.FOLDERID_ProgramFilesX86} {
		if p, err := sys.KnownFolderPath(id, 0); err == nil {
			out = append(out, p)
		}
	}
	return append(out, registryJavaHomes()...)
}

// loop is the reader's thread: it loads the DLL, says which it loaded (""
// for none), then pumps the bridge's messages and runs the queued calls
// for the life of the process.
func (j *jab) loop(ready chan<- string, candidates []string) {
	runtime.LockOSThread() // never unlocked: the bridge's window belongs to this thread
	var h sys.Handle
	var path string
	for _, p := range candidates {
		if _, err := os.Stat(p); err != nil {
			continue
		}
		// The DLL's own folder is searched first for what it needs, such as
		// the C runtime beside it.
		if dll, err := sys.LoadLibraryEx(p, 0, sys.LOAD_WITH_ALTERED_SEARCH_PATH); err == nil {
			h, path = dll, p
			break
		}
	}
	if h == 0 {
		ready <- ""
		return
	}
	procs := map[string]uintptr{}
	for _, name := range jabExports {
		addr, err := sys.GetProcAddress(h, name)
		if err != nil {
			// An older or a foreign DLL. It is never unloaded, as its
			// detach would have to run on this thread.
			ready <- ""
			return
		}
		procs[name] = addr
	}
	// A bridge without these still reads and acts, but selects no text,
	// reads no table's column headers, and reads no option a combo box
	// shows.
	for _, name := range []string{"selectTextRange", "getAccessibleTableColumnHeader",
		"getAccessibleSelectionCountFromContext", "getAccessibleSelectionFromContext"} {
		if addr, err := sys.GetProcAddress(h, name); err == nil {
			procs[name] = addr
		}
	}
	wake, err := sys.CreateEvent(nil, 0, 0, nil)
	if err != nil {
		ready <- ""
		return
	}
	j.procs, j.wake = procs, wake
	syscall.SyscallN(j.procs["Windows_run"])
	ready <- path
	handles := [1]sys.Handle{wake}
	for {
		// Woken by work or by messages. The messages go first, as a JVM's
		// hello among them may be what the work asks about.
		procMsgWaitForMultipleObjects.Call(1, uintptr(unsafe.Pointer(&handles[0])), 1000, qsAllInput, mwmoInputAvailable)
		j.pump()
		j.w.drain()
	}
}

// pump dispatches the thread's waiting window messages.
func (j *jab) pump() {
	var m msg
	for {
		r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, pmRemove)
		if uint32(r) == 0 {
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// reads takes a Java window (Swing, AWT, Oracle Forms), known by its class,
// SunAwt…, when a DLL is loaded for its app and the bridge sees the
// window. A busy JVM thus never holds up an ordinary window's read. A Java
// window it cannot read it declines, saying how to fix that, and UI
// Automation reads it. A Java app that is busy is an error, as its
// elements are not gone.
func (j *jab) reads(ctx context.Context, w desktop.Window, class string) (bool, string, error) {
	if !strings.HasPrefix(class, "SunAwt") {
		return false, "", nil
	}
	if why := j.loadFor(w.PID); why != "" {
		if why == noBridge && is32bit(uint32(w.PID)) {
			return false, "a Java app: its Java is 32-bit, and this computer has no 64-bit Java Access Bridge for the driver to load: install any 64-bit Java 8 or later (only its bridge is used), or put " + jabDLL + " beside desktop-driver.exe", nil
		}
		return false, why, nil
	}
	seen, err := call(ctx, j.w, "a check of a Java window", javaCheckLimit, func() (bool, error) { return j.sees(uintptr(w.ID)) }, nil)
	if err != nil {
		return false, "", err
	}
	if !seen {
		return false, "a Java app: the Java Access Bridge does not see it: run jabswitch -enable (in the bin folder of the app's Java), restart the app, and read again", nil
	}
	return true, "", nil
}

// tree reads a Java window's elements. A read that comes back after its
// caller left is released.
func (j *jab) tree(ctx context.Context, w desktop.Window) (*desktop.Element, error) {
	return call(ctx, j.w, fmt.Sprintf("a read of Java window %d", w.ID), readLimit, func() (*desktop.Element, error) { return j.read(uintptr(w.ID), w.Title) }, j.releaseTree)
}

// press runs an element's own action, which for a Java element is left to
// the pointer.
func (j *jab) press(ctx context.Context, h handle) error {
	return act(ctx, j.w, "a click on an element", h.(*jabRef).press)
}

// focus gives an element the keyboard focus.
func (j *jab) focus(ctx context.Context, h handle) error {
	return act(ctx, j.w, "a focus on an element", h.(*jabRef).focus)
}

// setValue replaces an editable element's text.
func (j *jab) setValue(ctx context.Context, h handle, v string) error {
	r := h.(*jabRef)
	return act(ctx, j.w, "a value set on an element", func() error { return r.setText(v) })
}

// options names a Swing combo box's options while its list is closed, the
// items of its popup's list (comboItems), so a value none of them is
// refused before the list opens; ErrNoAction for any other element.
func (j *jab) options(ctx context.Context, h handle) ([]string, error) {
	r := h.(*jabRef)
	return call(ctx, j.w, "a read of a Java combo box's options", readLimit, func() ([]string, error) {
		info, _, err := r.shown()
		if err != nil {
			return nil, err
		}
		if strings.ToLower(fromUTF16(info.RoleEnUS[:])) != "combo box" {
			return nil, desktop.ErrNoAction
		}
		return r.j.comboItems(r.vm, r.ac)
	}, nil)
}

// selectText selects the characters span picks of an element's text.
func (j *jab) selectText(ctx context.Context, h handle, span func(string) (int, int, error)) error {
	r := h.(*jabRef)
	return act(ctx, j.w, "a selection of Java text", func() error { return r.selectText(span) })
}

// bounds is where an element is on the screen.
func (j *jab) bounds(ctx context.Context, h handle) (desktop.Rect, error) {
	return call(ctx, j.w, "a read of where an element is", readLimit, h.(*jabRef).bounds, nil)
}

// release gives elements back on the reader's thread.
func (j *jab) release(hs []handle) {
	j.w.run(fmt.Sprintf("a release of %d Java elements", len(hs)), func() {
		for _, h := range hs {
			r := h.(*jabRef)
			j.free(r.vm, r.ac)
		}
	})
}

// table reads a table through the bridge, rows out of view too. The cells
// it reads that the window's read did not hold are given back when the
// read fails, or when its caller leaves before it ends.
func (j *jab) table(ctx context.Context, t *desktop.Element, start, max int) (desktop.Table, error) {
	r := t.Ref.(*jabRef)
	var fresh []*desktop.Element
	giveBack := func() {
		for _, n := range fresh {
			j.releaseTree(n)
		}
	}
	return call(ctx, j.w, "a read of a Java table", readLimit, func() (desktop.Table, error) {
		tb, err := r.table(t, start, max, &fresh)
		if err != nil {
			giveBack()
		}
		return tb, err
	}, func(desktop.Table) { giveBack() })
}

// close hands back every element still held, waiting at most
// javaCloseLimit: a JVM keeps an element the driver never hands back for
// as long as it runs.
func (j *jab) close() error {
	j.mu.Lock()
	loaded := j.dll != ""
	j.mu.Unlock()
	if !loaded {
		return nil
	}
	done := make(chan struct{})
	j.w.post(func() {
		for o := range j.live {
			j.free(o.vm, o.ac)
		}
		close(done)
	})
	select {
	case <-done:
		return nil
	case <-time.After(javaCloseLimit):
		return fmt.Errorf("hand back the Java elements: the Java Access Bridge did not finish within %v", javaCloseLimit)
	}
}

// releaseTree releases every element of a read. It runs on the thread.
func (j *jab) releaseTree(n *desktop.Element) {
	if r, ok := n.Ref.(*jabRef); ok {
		j.free(r.vm, r.ac)
	}
	for _, c := range n.Children {
		j.releaseTree(c)
	}
}

// proc calls one of the DLL's functions by name.
func (j *jab) proc(name string, args ...uintptr) uintptr {
	r, _, _ := syscall.SyscallN(j.procs[name], args...)
	return r
}

// timed makes one call to a JVM and says whether it worked, or timed out:
// failed after javaSlow or more. A JVM that timed out is stalled, its
// bridge thread still inside that call, and since handing an element back
// has no timeout, its elements wait. A JVM that answers again gets them
// back.
func (j *jab) timed(vm int32, f func() bool) (ok, timedOut bool) {
	start := time.Now()
	if ok = f(); ok {
		if waiting, stalled := j.stalled[vm]; stalled {
			delete(j.stalled, vm)
			for _, ac := range waiting {
				j.free(vm, ac)
			}
		}
		return true, false
	}
	if time.Since(start) < javaSlow {
		return false, false
	}
	if _, stalled := j.stalled[vm]; !stalled {
		j.stalled[vm] = []int64{}
	}
	return false, true
}

// free hands one Java element back to its JVM, or keeps it waiting while
// the JVM is stalled.
func (j *jab) free(vm int32, ac int64) {
	if ac == 0 {
		return
	}
	delete(j.live, javaObject{vm, ac})
	if waiting, stalled := j.stalled[vm]; stalled {
		j.stalled[vm] = append(waiting, ac)
		return
	}
	j.proc("releaseJavaObject", uintptr(uint32(vm)), uintptr(ac))
}

// jabRef is an element read through the Java Access Bridge: its JVM and a
// global reference there, given back through Release.
type jabRef struct {
	j        *jab
	vm       int32
	ac       int64
	hwnd     sys.HWND     // its window, to map a scaled app's bounds
	clip     desktop.Rect // the part of the window it can show in (its viewports'), in Java's coordinates
	cell     bool         // a table's cell, at row and col, from 0
	row, col int
}

// owner is the reader that read the element.
func (r *jabRef) owner() reader { return r.j }

// sees says whether the bridge knows an AWT window's JVM. A JVM announces
// itself through window messages, so one the bridge has not heard from
// gets a moment, the first time. One that times out is busy, not unseen.
// It runs on the thread.
func (j *jab) sees(hwnd uintptr) (bool, error) {
	wait := javaHelloWait
	if j.unseen[hwnd] {
		wait = 0
	}
	for deadline := time.Now().Add(wait); ; {
		start := time.Now()
		if uint32(j.proc("isJavaWindow", hwnd)) != 0 {
			delete(j.unseen, hwnd)
			return true, nil
		}
		if time.Since(start) >= javaSlow {
			return false, errJavaBusy
		}
		if time.Now().After(deadline) {
			j.unseen[hwnd] = true
			return false, nil
		}
		time.Sleep(50 * time.Millisecond)
		j.pump()
	}
}

// describe reads an element's context. The bridge says it worked once its
// message was delivered, even when the JVM failed and zeroed the struct,
// so an empty role is a failure too.
func (j *jab) describe(vm int32, ac int64) (info *accessibleContextInfo, ok, timedOut bool) {
	info = new(accessibleContextInfo)
	ok, timedOut = j.timed(vm, func() bool {
		r, _, _ := syscall.SyscallN(j.procs["getAccessibleContextInfo"], uintptr(uint32(vm)), uintptr(ac), uintptr(unsafe.Pointer(info)))
		return uint32(r) != 0 && info.RoleEnUS[0] != 0
	})
	return info, ok, timedOut
}

// child is a container's i-th child, or 0 when it is gone (the container
// shrank since its count was read) or the JVM timed out.
func (j *jab) child(vm int32, ac int64, i int) (c int64, timedOut bool) {
	_, timedOut = j.timed(vm, func() bool {
		c = int64(j.proc("getAccessibleChildFromContext", uintptr(uint32(vm)), uintptr(ac), uintptr(uint32(int32(i)))))
		return c != 0
	})
	return c, timedOut
}

// javaRect is where the bridge says an element is, in Java's coordinates.
func javaRect(info *accessibleContextInfo) desktop.Rect {
	return desktop.Rect{X: int(info.X), Y: int(info.Y), W: int(info.Width), H: int(info.Height)}
}

// read reads a Java window's elements within javaReadBudget. It stops at
// the first call the JVM times out, since one that has stopped answering
// takes seconds per call. It runs on the thread.
func (j *jab) read(hwnd uintptr, title string) (*desktop.Element, error) {
	var vm int32
	var ac int64
	start := time.Now()
	r, _, _ := syscall.SyscallN(j.procs["getAccessibleContextFromHWND"], hwnd, uintptr(unsafe.Pointer(&vm)), uintptr(unsafe.Pointer(&ac)))
	if uint32(r) == 0 || ac == 0 {
		if time.Since(start) >= javaSlow {
			return nil, errJavaBusy
		}
		return nil, fmt.Errorf("the Java Access Bridge did not give window %d's elements", hwnd)
	}
	info, ok, timedOut := j.describe(vm, ac)
	if !ok {
		j.free(vm, ac)
		if timedOut {
			return nil, errJavaBusy
		}
		return nil, fmt.Errorf("the Java app did not describe window %d", hwnd)
	}
	j.hwnd, j.until, j.cut = sys.HWND(hwnd), time.Now().Add(javaReadBudget), ""
	kept := 0
	root := j.build(vm, ac, info, 0, &kept, javaRect(info), false)
	root.Name = title
	switch {
	case j.cut != "":
		root.Children = append(root.Children, note(j.cut+": only part of the window was read; read it again"))
	case kept >= maxElements:
		root.Children = append(root.Children, note(fmt.Sprintf("the window has more than %d elements and only those were read: narrow with query", maxElements)))
	}
	return root, nil
}

// valueRoles are the roles whose Java value means something to show. A
// Java button has a value too, 0 or 1 for whether it is pressed, which
// says nothing its checked or selected state does not.
var valueRoles = map[string]bool{"slider": true, "scrollbar": true, "progressbar": true, "spinbutton": true}

// stop says whether the read should stop, and notes why.
func (j *jab) stop(kept *int) bool {
	if j.cut == "" && time.Now().After(j.until) {
		j.cut = "the Java app answered slowly"
	}
	return j.cut != "" || *kept >= maxElements
}

// stopped is why a read stopped when the JVM timed out.
const stopped = "the Java app stopped answering"

// element reads a child element, taking ownership of ac. It is nil, with
// ac released, when the element is not showing or the JVM failed. It runs
// on the thread.
func (j *jab) element(vm int32, ac int64, depth int, kept *int, clip desktop.Rect) *desktop.Element {
	info, ok, timedOut := j.describe(vm, ac)
	if !ok {
		j.free(vm, ac)
		if timedOut {
			j.cut = stopped
		}
		return nil
	}
	if !javaStates(fromUTF16(info.StatesEnUS[:]))["showing"] {
		j.free(vm, ac)
		return nil
	}
	return j.build(vm, ac, info, depth, kept, clip, false)
}

// build makes the driver's view of an element whose context was read,
// taking ownership of ac. It runs on the thread.
//
// clip is the part of the window its viewports show. Swing says a
// component scrolled out of view is showing, so one outside the clip is
// marked offscreen, and the core will not point at it. One the bridge
// gives no place at all, as it gives none to what a renderer draws (a
// table's cells, its header's columns), is not: where it is is not known.
// A leaf's children are not read.
func (j *jab) build(vm int32, ac int64, info *accessibleContextInfo, depth int, kept *int, clip desktop.Rect, leaf bool) *desktop.Element {
	*kept++
	j.live[javaObject{vm, ac}] = true
	states := javaStates(fromUTF16(info.StatesEnUS[:]))
	javaName := strings.ToLower(fromUTF16(info.RoleEnUS[:]))
	editable := states["editable"]
	role := javaRole(javaName)
	if javaName == "text" && !editable {
		role = "text"
	}
	b := javaRect(info)
	n := &desktop.Element{Role: role, Name: fromUTF16(info.Name[:]), Ref: &jabRef{j: j, vm: vm, ac: ac, hwnd: j.hwnd, clip: clip}}
	add := func(s string) { n.States = append(n.States, s) }
	for _, s := range []string{"focused", "checked", "selected"} {
		if states[s] {
			add(s)
		}
	}
	if states["expandable"] { // a tree's leaf says collapsed too
		if states["expanded"] {
			add("expanded")
		} else if states["collapsed"] {
			add("collapsed")
		}
	}
	if !states["enabled"] && desktop.Interactive(role) {
		add("disabled")
	}
	if editable && role == "textbox" {
		add("editable")
	}
	if javaName == "password text" {
		add("protected")
	}
	outside := depth > 0 && !empty(b) && empty(intersect(b, clip))
	if outside {
		add("offscreen")
	}
	switch {
	case javaName == "password text": // a password is never read
	case info.AccessibleText != 0 && (editable || javaName == "text"):
		n.Value = j.text(vm, ac, desktop.MaxTextRunes)
	case javaName == "combo box":
		n.Value = j.shownOption(vm, ac)
	case valueRoles[role] && info.AccessibleInterfaces&jabValueInterface != 0:
		buf := make([]uint16, 257)
		if r, _, _ := syscall.SyscallN(j.procs["getCurrentAccessibleValueFromContext"], uintptr(uint32(vm)), uintptr(ac), uintptr(unsafe.Pointer(&buf[0])), 256); uint32(r) != 0 {
			n.Value = fromUTF16(buf)
		}
	}
	n.Press = info.AccessibleAction != 0
	n.Settable = info.AccessibleText != 0 && editable
	if leaf || outside {
		return n
	}
	inner := clip
	if javaName == "viewport" {
		inner = intersect(clip, b)
	}
	switch javaName {
	case "table":
		n.Children = j.tableCells(vm, ac, b, depth, kept, inner)
	case "list":
		n.Children = j.listItems(vm, ac, int(info.ChildrenCount), depth, kept, inner)
	case "tree":
		w := &treeWalk{}
		j.treeItems(vm, ac, int(info.ChildrenCount), depth, kept, inner, w)
		n.Children = w.out
	case "combo box":
		// Its first child is its popup, read only while it is open, its
		// list being in view then; the popup may reach past the window, so
		// it keeps all of its place. An editable one's text box comes after.
		n.Children = append(j.children(vm, ac, 0, 1, depth, kept, anywhere), j.children(vm, ac, 1, int(info.ChildrenCount), depth, kept, inner)...)
	default:
		n.Children = j.children(vm, ac, 0, int(info.ChildrenCount), depth, kept, inner)
	}
	return n
}

// children reads an element's children from the from-th up to count, each
// one showing. It runs on the thread.
func (j *jab) children(vm int32, ac int64, from, count, depth int, kept *int, clip desktop.Rect) []*desktop.Element {
	var out []*desktop.Element
	for i := from; i < count && !j.stop(kept); i++ {
		c, timedOut := j.child(vm, ac, i)
		if timedOut {
			j.cut = stopped
			break
		}
		if c == 0 {
			continue // gone since the count was read
		}
		if child := j.element(vm, c, depth+1, kept, clip); child != nil {
			out = append(out, child)
		}
	}
	return out
}

// anywhere is a clip that keeps all of an element's place: a combo box's
// options show in a popup, which may reach past its window.
var anywhere = desktop.Rect{X: -1 << 30, Y: -1 << 30, W: 1 << 31, H: 1 << 31}

// shownOption is the option a Swing combo box shows: the name of the first
// of its selection, read through the bridge; "" when it has none, the
// bridge reads no selection, or the JVM did not answer. It runs on the
// thread.
func (j *jab) shownOption(vm int32, ac int64) string {
	if j.procs["getAccessibleSelectionCountFromContext"] == 0 || j.procs["getAccessibleSelectionFromContext"] == 0 {
		return ""
	}
	var sel int64
	ok, _ := j.timed(vm, func() bool {
		if int32(j.proc("getAccessibleSelectionCountFromContext", uintptr(uint32(vm)), uintptr(ac))) < 1 {
			return false
		}
		sel = int64(j.proc("getAccessibleSelectionFromContext", uintptr(uint32(vm)), uintptr(ac), 0))
		return sel != 0
	})
	if !ok {
		return ""
	}
	defer j.free(vm, sel)
	info, ok, _ := j.describe(vm, sel)
	if !ok {
		return ""
	}
	return fromUTF16(info.Name[:])
}

// comboItems names the items of the list in a Swing combo box's popup,
// its first child, read though the popup is closed. It answers
// ErrNoAction for one with no such list; and an error when it cannot name
// them all: a list longer than maxJavaChildren, one the app fills only as
// it opens (empty till then), or an item the JVM did not give. Its open
// list then may show only some, and the keys decide. It runs on the
// thread.
func (j *jab) comboItems(vm int32, ac int64) ([]string, error) {
	popup, _ := j.child(vm, ac, 0)
	list := j.findList(vm, popup, 3)
	if list == 0 {
		return nil, desktop.ErrNoAction
	}
	defer j.free(vm, list)
	info, ok, _ := j.describe(vm, list)
	switch {
	case !ok:
		return nil, errors.New("its options could not be read")
	case info.ChildrenCount > maxJavaChildren:
		return nil, fmt.Errorf("it has %d options, more than %d to name", info.ChildrenCount, maxJavaChildren)
	case info.ChildrenCount == 0:
		return nil, errors.New("it names no options until its list opens")
	}
	names := make([]string, info.ChildrenCount)
	for i := range names {
		c, ci, ok := j.item(vm, list, i)
		if !ok {
			return nil, fmt.Errorf("its option %d could not be read", i+1)
		}
		names[i] = fromUTF16(ci.Name[:])
		j.free(vm, c)
	}
	return names, nil
}

// findList is the list at or under ac, looked for depth levels down, as a
// combo box's popup holds its list in a scroll pane's viewport; 0 when
// there is none. It takes ownership of ac, and of every context it passes
// on the way; the caller frees the list it returns. It runs on the
// thread.
func (j *jab) findList(vm int32, ac int64, depth int) int64 {
	if ac == 0 {
		return 0
	}
	info, ok, _ := j.describe(vm, ac)
	switch {
	case !ok:
		j.free(vm, ac)
		return 0
	case strings.ToLower(fromUTF16(info.RoleEnUS[:])) == "list":
		return ac
	}
	defer j.free(vm, ac)
	for i := 0; i < int(info.ChildrenCount) && depth > 0; i++ {
		c, _ := j.child(vm, ac, i)
		if list := j.findList(vm, c, depth-1); list != 0 {
			return list
		}
	}
	return 0
}

// item reads a container's i-th child's context, for a look at where it
// is; the caller builds it or frees it. ok is false when there is none,
// and the read is cut when the JVM timed out.
func (j *jab) item(vm int32, ac int64, i int) (c int64, info *accessibleContextInfo, ok bool) {
	c, timedOut := j.child(vm, ac, i)
	if c == 0 {
		if timedOut {
			j.cut = stopped
		}
		return 0, nil, false
	}
	info, ok, timedOut = j.describe(vm, c)
	if !ok {
		j.free(vm, c)
		if timedOut {
			j.cut = stopped
		}
		return 0, nil, false
	}
	return c, info, true
}

// listItems reads the items of a list that are in view. Items run top to
// bottom, so the first in view is found by a binary search rather than by
// reading every item of a long list. It runs on the thread.
func (j *jab) listItems(vm int32, ac int64, count, depth int, kept *int, clip desktop.Rect) []*desktop.Element {
	lo, hi := 0, count
	for lo < hi && !j.stop(kept) {
		mid := (lo + hi) / 2
		c, info, ok := j.item(vm, ac, mid)
		if !ok {
			return nil
		}
		b := javaRect(info)
		j.free(vm, c)
		if b.Y+b.H <= clip.Y {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	var out []*desktop.Element
	for i := lo; i < count && !j.stop(kept); i++ {
		c, info, ok := j.item(vm, ac, i)
		if !ok {
			break
		}
		b := javaRect(info)
		if b.Y >= clip.Y+clip.H {
			j.free(vm, c)
			break
		}
		if len(out) == maxJavaChildren {
			j.free(vm, c)
			out = append(out, note(fmt.Sprintf("only the first %d items in view were read", maxJavaChildren)))
			break
		}
		out = append(out, j.build(vm, c, info, depth+1, kept, clip, true))
	}
	return out
}

// tableCells reads the cells of the rows of a table that are in view, b
// its place. The bridge gives a Swing table's cell as the renderer that
// draws it, which has no place on the screen, so the rows in view come
// from the table's own place (rowsInView), and each is read whole. It runs
// on the thread.
func (j *jab) tableCells(vm int32, ac int64, b desktop.Rect, depth int, kept *int, clip desktop.Rect) []*desktop.Element {
	var ti accessibleTableInfo
	ok, timedOut := j.timed(vm, func() bool {
		ret, _, _ := syscall.SyscallN(j.procs["getAccessibleTableInfo"], uintptr(uint32(vm)), uintptr(ac), uintptr(unsafe.Pointer(&ti)))
		return uint32(ret) != 0
	})
	if !ok {
		if timedOut {
			j.cut = stopped
		}
		return []*desktop.Element{note("the table's cells could not be read")}
	}
	j.free(vm, ti.AccessibleContext) // another reference to this table
	defer j.free(vm, ti.AccessibleTable)
	first, end := rowsInView(b, int(ti.RowCount), clip)
	var out []*desktop.Element
	for r := first; r < end && !j.stop(kept); r++ {
		for c := 0; c < int(ti.ColumnCount) && !j.stop(kept); c++ {
			h, info, ok := j.cellAt(vm, ti.AccessibleTable, r, c)
			if !ok {
				return out
			}
			if len(out) == maxJavaChildren {
				j.free(vm, h)
				return append(out, note(fmt.Sprintf("only the first %d cells in view were read", maxJavaChildren)))
			}
			out = append(out, j.cell(vm, h, info, depth+1, kept, clip, r, c))
		}
	}
	return out
}

// cellAt reads the context of a table's cell at a row and column. It is
// false where there is none, and the read is cut when the JVM timed out.
// It runs on the thread.
func (j *jab) cellAt(vm int32, table int64, row, col int) (int64, *accessibleContextInfo, bool) {
	var ci accessibleTableCellInfo
	ok, timedOut := j.timed(vm, func() bool {
		ret, _, _ := syscall.SyscallN(j.procs["getAccessibleTableCellInfo"], uintptr(uint32(vm)), uintptr(table), uintptr(uint32(int32(row))), uintptr(uint32(int32(col))), uintptr(unsafe.Pointer(&ci)))
		return uint32(ret) != 0 && ci.AccessibleContext != 0
	})
	if !ok {
		if timedOut {
			j.cut = stopped
		}
		return 0, nil, false
	}
	info, ok, timedOut := j.describe(vm, ci.AccessibleContext)
	if !ok {
		j.free(vm, ci.AccessibleContext)
		if timedOut {
			j.cut = stopped
		}
		return 0, nil, false
	}
	return ci.AccessibleContext, info, true
}

// cell builds a table's cell, with role cell, at its row and column. Its
// own role is its renderer's, a label as a rule, which says nothing a cell
// does not. It runs on the thread.
func (j *jab) cell(vm int32, ac int64, info *accessibleContextInfo, depth int, kept *int, clip desktop.Rect, row, col int) *desktop.Element {
	n := j.build(vm, ac, info, depth, kept, clip, true)
	r := n.Ref.(*jabRef)
	n.Role, r.cell, r.row, r.col = "cell", true, row, col
	return n
}

// columnHeaders are a table's column headers, through the bridge's table
// of them, or nil when it gives none. It runs on the thread.
func (j *jab) columnHeaders(vm int32, ac int64, cols int) []string {
	if j.procs["getAccessibleTableColumnHeader"] == 0 {
		return nil
	}
	var hi accessibleTableInfo
	if ok, _ := j.timed(vm, func() bool {
		ret, _, _ := syscall.SyscallN(j.procs["getAccessibleTableColumnHeader"], uintptr(uint32(vm)), uintptr(ac), uintptr(unsafe.Pointer(&hi)))
		return uint32(ret) != 0 && hi.AccessibleTable != 0
	}); !ok {
		return nil
	}
	j.free(vm, hi.AccessibleContext)
	defer j.free(vm, hi.AccessibleTable)
	out, named := make([]string, cols), false
	for c := range min(cols, int(hi.ColumnCount)) {
		h, info, ok := j.cellAt(vm, hi.AccessibleTable, 0, c)
		if !ok {
			break
		}
		out[c] = strings.TrimSpace(fromUTF16(info.Name[:]))
		named = named || out[c] != ""
		j.free(vm, h)
	}
	if !named {
		return nil
	}
	return out
}

// treeWalk is one tree's read: what it holds so far, how many items it
// visited, and whether it is over.
type treeWalk struct {
	out    []*desktop.Element
	visits int
	done   bool
}

// treeItems reads the items of a tree that are in view, flattened in the
// order shown. It runs on the thread.
//
// An item scrolled out above the view still holds the shown items under it
// when it is expanded, so expanded items are walked whether in view or
// not. The walk ends at the first item below the view, or after
// maxTreeVisits items with a note.
func (j *jab) treeItems(vm int32, ac int64, count, depth int, kept *int, clip desktop.Rect, w *treeWalk) {
	for i := 0; i < count && !w.done; i++ {
		if j.stop(kept) {
			w.done = true
			return
		}
		if w.visits == maxTreeVisits || len(w.out) == maxJavaChildren {
			w.out = append(w.out, note("only part of the tree was read: collapse or scroll it, and read again"))
			w.done = true
			return
		}
		w.visits++
		c, info, ok := j.item(vm, ac, i)
		if !ok {
			w.done = j.cut != ""
			continue // gone since the count was read
		}
		b := javaRect(info)
		if b.Y >= clip.Y+clip.H { // this item and all after it are below the view
			j.free(vm, c)
			w.done = true
			return
		}
		inView := !empty(intersect(b, clip))
		if inView {
			w.out = append(w.out, j.build(vm, c, info, depth+1, kept, clip, true))
		}
		if javaStates(fromUTF16(info.StatesEnUS[:]))["expanded"] && info.ChildrenCount > 0 {
			j.treeItems(vm, c, int(info.ChildrenCount), depth, kept, clip, w)
		}
		if !inView {
			j.free(vm, c)
		}
	}
}

// text reads an element's text, up to max characters as Java counts them,
// in UTF-16 units.
func (j *jab) text(vm int32, ac int64, max int) string {
	var ti accessibleTextInfo
	r, _, _ := syscall.SyscallN(j.procs["getAccessibleTextInfo"], uintptr(uint32(vm)), uintptr(ac), uintptr(unsafe.Pointer(&ti)), 0, 0)
	if uint32(r) == 0 || ti.CharCount <= 0 {
		return ""
	}
	end := min(int(ti.CharCount), max) - 1 // the range includes its end
	buf := make([]uint16, end+2)
	r, _, _ = syscall.SyscallN(j.procs["getAccessibleTextRange"], uintptr(uint32(vm)), uintptr(ac), 0, uintptr(uint32(int32(end))),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(uint16(len(buf)-1)))
	if uint32(r) == 0 {
		return ""
	}
	buf[len(buf)-1] = 0 // the bridge does not end a full buffer with a NUL
	return fromUTF16(buf)
}

// shown reads the element's context now. An element no longer showing,
// as in a dialog that closed, is gone, so an old token cannot act on it.
// It runs on the thread.
func (r *jabRef) shown() (*accessibleContextInfo, map[string]bool, error) {
	info, ok, timedOut := r.j.describe(r.vm, r.ac)
	if timedOut {
		return nil, nil, errJavaBusy
	}
	if !ok {
		return nil, nil, desktop.ErrGone
	}
	states := javaStates(fromUTF16(info.StatesEnUS[:]))
	if !states["showing"] {
		return nil, nil, desktop.ErrGone
	}
	return info, states, nil
}

// press leaves a Java click to the pointer, answering ErrNoAction. The
// bridge runs an action on the app's event thread and waits for it, so an
// action that opens a modal dialog, as Oracle Forms often does, would hold
// every later bridge call until the dialog closed. It runs on the thread.
func (r *jabRef) press() error {
	if _, _, err := r.shown(); err != nil {
		return err
	}
	return desktop.ErrNoAction
}

// setText replaces an editable element's text. It runs on the thread.
func (r *jabRef) setText(v string) error {
	info, states, err := r.shown()
	if err != nil {
		return err
	}
	if info.AccessibleText == 0 || !states["editable"] {
		return desktop.ErrNoAction
	}
	if len(utf16.Encode([]rune(v))) > jabMaxString-1 {
		return fmt.Errorf("the Java Access Bridge sets at most %d characters at once: type the rest", jabMaxString-1)
	}
	buf := make([]uint16, jabMaxString)
	toUTF16(v, buf)
	ok, timedOut := r.j.timed(r.vm, func() bool {
		ret, _, _ := syscall.SyscallN(r.j.procs["setTextContents"], uintptr(uint32(r.vm)), uintptr(r.ac), uintptr(unsafe.Pointer(&buf[0])))
		return uint32(ret) != 0
	})
	switch {
	case timedOut:
		return fmt.Errorf("%w; the text may still be set, so look before setting it again", errJavaBusy)
	case !ok:
		return errors.New("the Java app refused the new text")
	}
	return nil
}

// selectText selects the characters span picks of an element's text. It
// runs on the thread.
//
// The bridge's selectTextRange counts Java's UTF-16 units, its end not
// included, and selects only in a text component, its editable text. It
// answers ErrNoAction elsewhere, or with a bridge that lacks it. The
// element gets the keyboard focus first, as a drag over its text would
// give it, so keys typed next replace the selection. A password field's
// text is never read.
func (r *jabRef) selectText(span func(string) (int, int, error)) error {
	info, _, err := r.shown()
	if err != nil {
		return err
	}
	if strings.EqualFold(strings.TrimSpace(fromUTF16(info.RoleEnUS[:])), "password text") {
		return errProtected
	}
	if r.j.procs["selectTextRange"] == 0 || info.AccessibleText == 0 {
		return desktop.ErrNoAction
	}
	text := r.j.text(r.vm, r.ac, desktop.MaxTextRunes)
	start, end, err := span(text)
	if err != nil {
		return err
	}
	if err := r.focus(); errors.Is(err, desktop.ErrGone) || errors.Is(err, errJavaBusy) {
		return err
	}
	s16, e16 := desktop.UTF16Span(text, start, end)
	ok, timedOut := r.j.timed(r.vm, func() bool {
		ret, _, _ := syscall.SyscallN(r.j.procs["selectTextRange"], uintptr(uint32(r.vm)), uintptr(r.ac), uintptr(uint32(int32(s16))), uintptr(uint32(int32(e16))))
		return uint32(ret) != 0
	})
	switch {
	case timedOut:
		return errJavaBusy
	case !ok:
		return desktop.ErrNoAction
	}
	return nil
}

// focus gives an element the keyboard focus and waits until Java says it
// has it, as AWT moves the focus later. It answers ErrNoAction when that
// fails, so the core clicks the element instead. It runs on the thread.
func (r *jabRef) focus() error {
	if _, _, err := r.shown(); err != nil {
		return err
	}
	ok, timedOut := r.j.timed(r.vm, func() bool {
		ok, _, _ := syscall.SyscallN(r.j.procs["requestFocus"], uintptr(uint32(r.vm)), uintptr(r.ac))
		return uint32(ok) != 0
	})
	if timedOut {
		return errJavaBusy
	}
	if !ok {
		return desktop.ErrNoAction
	}
	for deadline := time.Now().Add(500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		has, err := r.hasFocus()
		if err != nil {
			return err
		}
		if has {
			return nil
		}
	}
	return desktop.ErrNoAction
}

// hasFocus reports whether Java says a showing element has the keyboard
// focus now. It runs on the thread.
func (r *jabRef) hasFocus() (bool, error) {
	_, states, err := r.shown()
	if err != nil {
		return false, err
	}
	return states["focused"], nil
}

// bounds is where a showing element is, cut to the view it was read in,
// in physical pixels; empty when it has scrolled out of that view. Windows
// scales the coordinates of an app that is not DPI aware (Java 8, or a
// launcher without a manifest), so they are mapped through the window's
// frame; an aware app's map unchanged. It runs on the thread.
func (r *jabRef) bounds() (desktop.Rect, error) {
	info, _, err := r.shown()
	if err != nil {
		return desktop.Rect{}, err
	}
	b := intersect(javaRect(info), r.clip)
	if empty(b) {
		return desktop.Rect{}, nil
	}
	return toPhysical(r.hwnd, b), nil
}

// table reads a table: its size, its column headers, and its rows from
// start, at most max. Each cell is the window read's own where that read
// holds it (those in view), or else read now, in view or not; fresh gets
// each cell read now, for the caller to give back should it leave. It
// runs on the thread.
func (r *jabRef) table(t *desktop.Element, start, max int, fresh *[]*desktop.Element) (desktop.Table, error) {
	j := r.j
	var ti accessibleTableInfo
	ok, timedOut := j.timed(r.vm, func() bool {
		ret, _, _ := syscall.SyscallN(j.procs["getAccessibleTableInfo"], uintptr(uint32(r.vm)), uintptr(r.ac), uintptr(unsafe.Pointer(&ti)))
		return uint32(ret) != 0
	})
	switch {
	case timedOut:
		return desktop.Table{}, errJavaBusy
	case !ok:
		return desktop.Table{}, desktop.ErrNoAction
	}
	j.free(r.vm, ti.AccessibleContext) // another reference to this table
	defer j.free(r.vm, ti.AccessibleTable)
	rows, cols := int(ti.RowCount), int(ti.ColumnCount)
	var cells []gridCell
	held := map[[2]int]bool{}
	for _, c := range t.Children {
		if cr, ok := c.Ref.(*jabRef); ok && cr.cell {
			cells = append(cells, gridCell{c, cr.row, cr.col})
			held[[2]int{cr.row, cr.col}] = true
		}
	}
	j.hwnd, j.until, j.cut = r.hwnd, time.Now().Add(javaReadBudget), ""
	kept := 0
	for row := start; row < min(rows, start+max) && !j.stop(&kept); row++ {
		for col := 0; col < cols && !j.stop(&kept); col++ {
			if held[[2]int{row, col}] {
				continue
			}
			h, info, ok := j.cellAt(r.vm, ti.AccessibleTable, row, col)
			if !ok {
				continue
			}
			n := j.cell(r.vm, h, info, 1, &kept, r.clip, row, col)
			*fresh = append(*fresh, n)
			cells = append(cells, gridCell{n, row, col})
		}
	}
	if j.cut == stopped {
		return desktop.Table{}, errJavaBusy
	}
	tb := gridTable(rows, cols, cells, start, max)
	tb.Headers = j.columnHeaders(r.vm, r.ac, cols)
	return tb, nil
}
