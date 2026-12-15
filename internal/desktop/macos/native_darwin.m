// The macOS backend's calls into macOS: the Accessibility API for elements,
// Quartz for windows, the pointer, the keyboard and displays, and the
// person's own presses and keys while recording, AppKit for apps and the
// clipboard. Every element handed out is retained, and mac_release gives
// it back.
#import <AppKit/AppKit.h>
#import <ApplicationServices/ApplicationServices.h>
#include <dlfcn.h>
#include <libproc.h>
#include <limits.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include "native.h"

typedef AXError (*getwin_fn)(AXUIElementRef, CGWindowID *);

// getwin is the private call that gives a window element's window number;
// without it, an app's first window stands for all of them.
static getwin_fn getwin;
static AXUIElementRef systemWide;

// mac_init finds getwin and sets how long one Accessibility call may wait
// on an app before it gives up.
void mac_init(double timeout) {
	if (!systemWide) {
		getwin = (getwin_fn)dlsym(RTLD_DEFAULT, "_AXUIElementGetWindow");
		systemWide = AXUIElementCreateSystemWide();
	}
	AXUIElementSetMessagingTimeout(systemWide, (float)timeout);
}

// mac_trusted is 1 when this program has Accessibility access. Asked to
// prompt, macOS shows its own request once.
int mac_trusted(int prompt) {
	if (!prompt) {
		return AXIsProcessTrusted();
	}
	@autoreleasepool {
		NSDictionary *opts = @{(__bridge id)kAXTrustedCheckOptionPrompt : @YES};
		return AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef)opts);
	}
}

// mac_capture_allowed is 1 when this program may take pictures of the
// screen; asked to request it, macOS shows its own request.
int mac_capture_allowed(int request) {
	if (CGPreflightScreenCaptureAccess()) {
		return 1;
	}
	return request ? CGRequestScreenCaptureAccess() : 0;
}

// utf8Copy copies the UTF-8 text src into buf, of n bytes, cut short at a
// character's end, never in its middle, so a long title stays valid text.
static void utf8Copy(char *buf, const char *src, size_t n) {
	size_t l = strlcpy(buf, src ? src : "", n);
	if (l < n) {
		return;
	}
	size_t end = n - 1; // where strlcpy cut it
	size_t lead = end;
	while (lead > 0 && (buf[lead - 1] & 0xC0) == 0x80) {
		lead--; // back over the continuation bytes of the last character
	}
	if (lead > 0) {
		unsigned char c = (unsigned char)buf[lead - 1];
		size_t want = c >= 0xF0 ? 4 : c >= 0xE0 ? 3 : c >= 0xC0 ? 2 : 1;
		if (end - (lead - 1) < want) {
			end = lead - 1; // its last character was cut: drop it
		}
	}
	buf[end] = 0;
}

// copy writes a string, number, boolean or URL as UTF-8 into buf, cut at a
// character's end.
static void copy(CFTypeRef v, char *buf, size_t n) {
	buf[0] = 0;
	if (!v) {
		return;
	}
	CFTypeID t = CFGetTypeID(v);
	CFStringRef s = NULL;
	if (t == CFStringGetTypeID()) {
		s = (CFStringRef)v;
	} else if (t == CFNumberGetTypeID()) {
		double d = 0;
		CFNumberGetValue((CFNumberRef)v, kCFNumberDoubleType, &d);
		if (d == (double)(long long)d) {
			snprintf(buf, n, "%lld", (long long)d);
		} else {
			snprintf(buf, n, "%g", d);
		}
		return;
	} else if (t == CFBooleanGetTypeID()) {
		snprintf(buf, n, "%d", CFBooleanGetValue((CFBooleanRef)v) ? 1 : 0);
		return;
	} else if (t == CFURLGetTypeID()) {
		s = CFURLGetString((CFURLRef)v);
	} else if (t == CFAttributedStringGetTypeID()) {
		s = CFAttributedStringGetString((CFAttributedStringRef)v);
	}
	if (!s) {
		return;
	}
	CFIndex used = 0;
	CFStringGetBytes(s, CFRangeMake(0, CFStringGetLength(s)), kCFStringEncodingUTF8, '?', false, (UInt8 *)buf, (CFIndex)n - 1, &used);
	buf[used] = 0;
}

// missing reports an attribute the element does not have: a read of
// several attributes at once puts an error value in its place.
static int missing(CFTypeRef v) {
	return !v || (CFGetTypeID(v) == AXValueGetTypeID() && AXValueGetType((AXValueRef)v) == kAXValueTypeAXError);
}

// boolOf is 1 for a value that is the boolean true.
static int boolOf(CFTypeRef v) {
	return !missing(v) && CFGetTypeID(v) == CFBooleanGetTypeID() && CFBooleanGetValue((CFBooleanRef)v);
}

// windowID is a window element's window number, or 0 when it cannot be
// known.
static long windowID(AXUIElementRef w) {
	CGWindowID id = 0;
	if (getwin && getwin(w, &id) == kAXErrorSuccess) {
		return (long)id;
	}
	return 0;
}

// appWindows is an app's window elements, retained, or NULL. The app has
// half a second to answer, not the usual limit, as every app with a window
// is asked whenever the windows are listed, and one hung app must not hold
// up the list.
static CFArrayRef appWindows(int pid) {
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	AXUIElementSetMessagingTimeout(app, 0.5);
	CFTypeRef ws = NULL;
	AXUIElementCopyAttributeValue(app, kAXWindowsAttribute, &ws);
	CFRelease(app);
	if (ws && CFGetTypeID(ws) != CFArrayGetTypeID()) {
		CFRelease(ws);
		return NULL;
	}
	return (CFArrayRef)ws;
}

// titleOf writes a window element's title into buf.
static void titleOf(AXUIElementRef w, char *buf, size_t n) {
	CFTypeRef t = NULL;
	AXUIElementCopyAttributeValue(w, kAXTitleAttribute, &t);
	copy(t, buf, n);
	if (t) {
		CFRelease(t);
	}
}

// windowOwners are the pids of the apps that own a window people work in,
// on the screen or off it, as the window server knows them now.
static NSOrderedSet<NSNumber *> *windowOwners(void) {
	NSMutableOrderedSet<NSNumber *> *pids = [NSMutableOrderedSet orderedSet];
	CFArrayRef all = CGWindowListCopyWindowInfo(kCGWindowListOptionAll | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
	for (CFIndex i = 0; all && i < CFArrayGetCount(all); i++) {
		NSDictionary *d = (__bridge NSDictionary *)CFArrayGetValueAtIndex(all, i);
		if ([d[(id)kCGWindowLayer] intValue] == 0) {
			[pids addObject:d[(id)kCGWindowOwnerPID]];
		}
	}
	if (all) {
		CFRelease(all);
	}
	return pids;
}

// ownerName writes the name of the app with pid into buf, as the window
// server gives it.
static void ownerName(pid_t pid, char *buf, size_t n) {
	buf[0] = 0;
	CFArrayRef all = CGWindowListCopyWindowInfo(kCGWindowListOptionAll | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
	for (CFIndex i = 0; all && i < CFArrayGetCount(all); i++) {
		NSDictionary *d = (__bridge NSDictionary *)CFArrayGetValueAtIndex(all, i);
		NSString *name = d[(id)kCGWindowOwnerName];
		if ([d[(id)kCGWindowOwnerPID] intValue] == pid && name) {
			utf8Copy(buf, name.UTF8String, n);
			break;
		}
	}
	if (all) {
		CFRelease(all);
	}
}

// mac_windows lists the windows people work in, front to back, up to max:
// those on screen, then the minimised ones, then those on another desktop
// or of a hidden app. It returns how many it wrote.
int mac_windows(mac_window *out, int max) {
	@autoreleasepool {
		int n = 0;
		NSMutableSet *listed = [NSMutableSet set];
		CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
		NSMutableDictionary *cache = [NSMutableDictionary dictionary]; // pid -> {window id: title}
		for (CFIndex i = 0; list && i < CFArrayGetCount(list) && n < max; i++) {
			NSDictionary *d = (__bridge NSDictionary *)CFArrayGetValueAtIndex(list, i);
			if ([d[(id)kCGWindowLayer] intValue] != 0) {
				continue;
			}
			CGRect r;
			if (!CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)d[(id)kCGWindowBounds], &r) || r.size.width < 40 || r.size.height < 20) {
				continue;
			}
			mac_window *w = &out[n];
			memset(w, 0, sizeof *w);
			w->id = [d[(id)kCGWindowNumber] longValue];
			w->pid = [d[(id)kCGWindowOwnerPID] intValue];
			w->x = r.origin.x, w->y = r.origin.y, w->w = r.size.width, w->h = r.size.height;
			NSString *owner = d[(id)kCGWindowOwnerName];
			if (owner) {
				utf8Copy(w->owner, owner.UTF8String, sizeof w->owner);
			}
			// The app's own windows, with their titles: a window the app
			// does not list, such as a tab strip or an overlay, is left
			// out, and without Screen Recording the window server gives no
			// titles of its own.
			NSNumber *pid = @(w->pid);
			NSMutableDictionary *titles = cache[pid];
			if (!titles) {
				titles = [NSMutableDictionary dictionary];
				cache[pid] = titles;
				CFArrayRef ws = appWindows(w->pid);
				for (CFIndex j = 0; ws && getwin && j < CFArrayGetCount(ws); j++) {
					AXUIElementRef aw = (AXUIElementRef)CFArrayGetValueAtIndex(ws, j);
					char buf[512];
					titleOf(aw, buf, sizeof buf);
					titles[@(windowID(aw))] = [NSString stringWithUTF8String:buf] ?: @"";
				}
				if (ws) {
					CFRelease(ws);
				}
			}
			if (titles.count && !titles[@(w->id)]) {
				continue;
			}
			NSString *title = d[(id)kCGWindowName];
			if (!title.length) {
				title = titles[@(w->id)];
			}
			if (!title.length && r.size.height < 60) { // an untitled strip: a tab bar, a toolbar
				continue;
			}
			if (title) {
				utf8Copy(w->title, title.UTF8String, sizeof w->title);
			}
			[listed addObject:@(w->id)];
			n++;
		}
		if (list) {
			CFRelease(list);
		}
		// A minimised window is off the screen, so not in that list. Its app
		// is found among the window server's owners, which is current, not
		// NSWorkspace's apps, which go stale in a program with no app loop.
		for (NSNumber *owner in windowOwners()) {
			if (n >= max) {
				break;
			}
			pid_t pid = owner.intValue;
			CFArrayRef ws = appWindows(pid);
			for (CFIndex j = 0; ws && j < CFArrayGetCount(ws) && n < max; j++) {
				AXUIElementRef aw = (AXUIElementRef)CFArrayGetValueAtIndex(ws, j);
				CFTypeRef m = NULL;
				AXUIElementCopyAttributeValue(aw, kAXMinimizedAttribute, &m);
				int mini = boolOf(m);
				if (m) {
					CFRelease(m);
				}
				if (!mini) {
					continue;
				}
				mac_window *w = &out[n];
				memset(w, 0, sizeof *w);
				w->id = windowID(aw);
				w->pid = pid;
				w->minimized = 1;
				ownerName(pid, w->owner, sizeof w->owner);
				titleOf(aw, w->title, sizeof w->title);
				if (w->id) {
					[listed addObject:@(w->id)];
					n++;
				}
			}
			if (ws) {
				CFRelease(ws);
			}
		}
		// A window on another desktop (Space), or of a hidden app, is off
		// the screen and unknown to the Accessibility API until it is in
		// view. It is listed by the title the window server gives it, with
		// Screen Recording, so it is not taken for closed.
		CFArrayRef all = CGWindowListCopyWindowInfo(kCGWindowListOptionAll | kCGWindowListExcludeDesktopElements, kCGNullWindowID);
		for (CFIndex i = 0; all && i < CFArrayGetCount(all) && n < max; i++) {
			NSDictionary *d = (__bridge NSDictionary *)CFArrayGetValueAtIndex(all, i);
			NSString *title = d[(id)kCGWindowName];
			CGRect r;
			if ([d[(id)kCGWindowLayer] intValue] != 0 || [d[(id)kCGWindowIsOnscreen] boolValue] || [d[(id)kCGWindowAlpha] doubleValue] <= 0 || !title.length ||
				[listed containsObject:d[(id)kCGWindowNumber]] ||
				!CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)d[(id)kCGWindowBounds], &r) || r.size.width < 100 || r.size.height < 100) {
				continue;
			}
			mac_window *w = &out[n++];
			memset(w, 0, sizeof *w);
			w->id = [d[(id)kCGWindowNumber] longValue];
			w->pid = [d[(id)kCGWindowOwnerPID] intValue];
			w->offscreen = 1;
			w->x = r.origin.x, w->y = r.origin.y, w->w = r.size.width, w->h = r.size.height;
			NSString *owner = d[(id)kCGWindowOwnerName];
			if (owner) {
				utf8Copy(w->owner, owner.UTF8String, sizeof w->owner);
			}
			utf8Copy(w->title, title.UTF8String, sizeof w->title);
		}
		if (all) {
			CFRelease(all);
		}
		return n;
	}
}

// mac_window_onscreen says whether a window is in view: 1; 0 when it is on
// another desktop or its app is hidden; -1 when there is no such window.
int mac_window_onscreen(long wid) {
	@autoreleasepool {
		CFArrayRef l = CGWindowListCopyWindowInfo(kCGWindowListOptionIncludingWindow, (CGWindowID)wid);
		int on = -1;
		if (l && CFArrayGetCount(l) > 0) {
			NSDictionary *d = (__bridge NSDictionary *)CFArrayGetValueAtIndex(l, 0);
			on = [d[(id)kCGWindowIsOnscreen] boolValue] ? 1 : 0;
		}
		if (l) {
			CFRelease(l);
		}
		return on;
	}
}

// mac_frontmost_pid is the app that has the keyboard, asked of the
// Accessibility API: NSWorkspace's answer changes only in a program that
// runs an app loop, which the driver does not.
int mac_frontmost_pid(void) {
	CFTypeRef app = NULL;
	pid_t pid = 0;
	if (AXUIElementCopyAttributeValue(systemWide, kAXFocusedApplicationAttribute, &app) == kAXErrorSuccess && app) {
		AXUIElementGetPid((AXUIElementRef)app, &pid);
		CFRelease(app);
	}
	if (pid) {
		return pid;
	}
	@autoreleasepool {
		return NSWorkspace.sharedWorkspace.frontmostApplication.processIdentifier;
	}
}

// mac_focused_window is the number of an app's focused window, or 0.
long mac_focused_window(int pid) {
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	CFTypeRef w = NULL;
	AXUIElementCopyAttributeValue(app, kAXFocusedWindowAttribute, &w);
	CFRelease(app);
	if (!w) {
		return 0;
	}
	long id = windowID((AXUIElementRef)w);
	CFRelease(w);
	return id;
}

// mac_window_element is the element of an app's window with number id,
// retained, or NULL.
void *mac_window_element(int pid, long id) {
	CFArrayRef ws = appWindows(pid);
	AXUIElementRef found = NULL;
	for (CFIndex j = 0; ws && j < CFArrayGetCount(ws); j++) {
		AXUIElementRef aw = (AXUIElementRef)CFArrayGetValueAtIndex(ws, j);
		if (windowID(aw) == id || (!getwin && j == 0)) {
			found = (AXUIElementRef)CFRetain(aw);
			break;
		}
	}
	if (ws) {
		CFRelease(ws);
	}
	return (void *)found;
}

// mac_wake asks an app to publish its elements, as Chromium and Electron
// apps publish a page's only to a reader they notice: Electron listens for
// AXManualAccessibility, and Chrome for a reader asking the app for its
// role, which it takes for a screen reader at work.
void mac_wake(int pid) {
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	AXUIElementSetAttributeValue(app, CFSTR("AXManualAccessibility"), kCFBooleanTrue);
	CFTypeRef role = NULL;
	AXUIElementCopyAttributeValue(app, kAXRoleAttribute, &role);
	if (role) {
		CFRelease(role);
	}
	CFRelease(app);
}

// mac_enhance asks an app to publish all it knows, as it does for a screen
// reader (AXEnhancedUserInterface): Chrome publishes a page without it, but
// leaves out values such as a checkbox's state.
void mac_enhance(int pid) {
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	AXUIElementSetAttributeValue(app, CFSTR("AXEnhancedUserInterface"), kCFBooleanTrue);
	CFRelease(app);
}

// mac_release gives back an element handed out.
void mac_release(void *ref) {
	if (ref) {
		CFRelease((CFTypeRef)ref);
	}
}

// The attributes a read asks every element for, in one call.
enum { aRole, aSubrole, aTitle, aDesc, aValue, aEnabled, aFocused, aSelected, aExpanded, aPos, aSize, aChildren, aTitleUI, aPlaceholder, aURL, nAttrs };

// readAttrs are the names of those attributes, made once.
static CFArrayRef readAttrs(void) {
	static CFArrayRef attrs;
	if (!attrs) {
		CFStringRef names[nAttrs] = {kAXRoleAttribute, kAXSubroleAttribute, kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute,
			kAXEnabledAttribute, kAXFocusedAttribute, kAXSelectedAttribute, kAXExpandedAttribute, kAXPositionAttribute, kAXSizeAttribute,
			kAXChildrenAttribute, kAXTitleUIElementAttribute, kAXPlaceholderValueAttribute, kAXURLAttribute};
		attrs = CFArrayCreate(NULL, (const void **)names, nAttrs, &kCFTypeArrayCallBacks);
	}
	return attrs;
}

// hasPress is 1 for an element with a press action.
static int hasPress(AXUIElementRef el) {
	CFArrayRef acts = NULL;
	if (AXUIElementCopyActionNames(el, &acts) != kAXErrorSuccess || !acts) {
		return 0;
	}
	int ok = CFArrayContainsValue(acts, CFRangeMake(0, CFArrayGetCount(acts)), kAXPressAction);
	CFRelease(acts);
	return ok;
}

// fill reads one element into a node, and returns its children, retained.
// A password field's value is never read.
static CFArrayRef fill(AXUIElementRef el, mac_node *nd) {
	memset(nd, 0, sizeof *nd);
	nd->ref = (void *)CFRetain(el);
	nd->enabled = 1;
	CFArrayRef vals = NULL;
	if (AXUIElementCopyMultipleAttributeValues(el, readAttrs(), 0, &vals) != kAXErrorSuccess || !vals) {
		return NULL;
	}
	CFTypeRef v[nAttrs];
	for (int i = 0; i < nAttrs; i++) {
		v[i] = i < CFArrayGetCount(vals) ? CFArrayGetValueAtIndex(vals, i) : NULL;
		if (missing(v[i])) {
			v[i] = NULL;
		}
	}
	copy(v[aRole], nd->role, sizeof nd->role);
	copy(v[aSubrole], nd->subrole, sizeof nd->subrole);
	copy(v[aTitle], nd->name, sizeof nd->name);
	if (!nd->name[0] && v[aTitleUI] && CFGetTypeID(v[aTitleUI]) == AXUIElementGetTypeID()) {
		CFTypeRef t = NULL;
		AXUIElementCopyAttributeValue((AXUIElementRef)v[aTitleUI], kAXValueAttribute, &t);
		copy(t, nd->name, sizeof nd->name);
		if (t) {
			CFRelease(t);
		}
	}
	if (!nd->name[0]) {
		copy(v[aDesc], nd->name, sizeof nd->name);
	}
	if (!nd->name[0]) {
		copy(v[aPlaceholder], nd->name, sizeof nd->name);
	}
	int toggle = !strcmp(nd->role, "AXCheckBox") || !strcmp(nd->role, "AXRadioButton");
	// A password field's value comes in the same call as its other
	// attributes; it is dropped here, never kept or shown.
	nd->protected = !strcmp(nd->role, "AXSecureTextField") || !strcmp(nd->subrole, "AXSecureTextField");
	// A toggle's value is its state: AppKit gives a number (2 is mixed),
	// Chrome a boolean.
	if (toggle && v[aValue] && CFGetTypeID(v[aValue]) == CFNumberGetTypeID()) {
		int s = 0;
		CFNumberGetValue((CFNumberRef)v[aValue], kCFNumberIntType, &s);
		nd->checked = s == 1, nd->mixed = s == 2;
	} else if (toggle && v[aValue] && CFGetTypeID(v[aValue]) == CFBooleanGetTypeID()) {
		nd->checked = boolOf(v[aValue]);
	} else if (!nd->protected) {
		copy(v[aValue], nd->value, sizeof nd->value);
	}
	if (!nd->value[0] && v[aURL]) {
		copy(v[aURL], nd->value, sizeof nd->value);
	}
	if (v[aEnabled]) {
		nd->enabled = boolOf(v[aEnabled]);
	}
	nd->focused = boolOf(v[aFocused]);
	nd->selected = boolOf(v[aSelected]);
	if (v[aExpanded]) {
		nd->collapsible = 1, nd->expanded = boolOf(v[aExpanded]);
	}
	CGPoint p = {0, 0};
	CGSize sz = {0, 0};
	if (v[aPos] && CFGetTypeID(v[aPos]) == AXValueGetTypeID()) {
		AXValueGetValue((AXValueRef)v[aPos], kAXValueTypeCGPoint, &p);
	}
	if (v[aSize] && CFGetTypeID(v[aSize]) == AXValueGetTypeID()) {
		AXValueGetValue((AXValueRef)v[aSize], kAXValueTypeCGSize, &sz);
	}
	nd->x = p.x, nd->y = p.y, nd->w = sz.width, nd->h = sz.height;
	if (strcmp(nd->role, "AXStaticText") && strcmp(nd->role, "AXImage")) {
		nd->press = hasPress(el);
		Boolean settable = false;
		if (AXUIElementIsAttributeSettable(el, kAXValueAttribute, &settable) == kAXErrorSuccess) {
			nd->settable = settable;
		}
	}
	CFArrayRef kids = NULL;
	if (v[aChildren] && CFGetTypeID(v[aChildren]) == CFArrayGetTypeID()) {
		kids = (CFArrayRef)CFRetain(v[aChildren]);
	}
	CFRelease(vals);
	return kids;
}

// mac_read reads the tree under root into out, a parent before its
// children, up to max elements and maxdepth levels deep, and returns how
// many it read.
int mac_read(void *root, mac_node *out, int max, int maxdepth) {
	typedef struct {
		AXUIElementRef el;
		int parent, depth;
	} item;
	int cap = max + 64, top = 0, n = 0;
	item *stack = malloc(sizeof(item) * cap);
	stack[top++] = (item){(AXUIElementRef)CFRetain(root), -1, 0};
	while (top > 0) {
		item it = stack[--top];
		if (n >= max) {
			CFRelease(it.el);
			continue;
		}
		mac_node *nd = &out[n];
		CFArrayRef kids = fill(it.el, nd);
		nd->parent = it.parent;
		CFRelease(it.el);
		int me = n++;
		if (kids) {
			CFIndex k = CFArrayGetCount(kids);
			if (it.depth < maxdepth) {
				for (CFIndex i = k - 1; i >= 0; i--) { // backwards, so the children come off the stack in order
					if (top >= cap) {
						cap *= 2;
						stack = realloc(stack, sizeof(item) * cap);
					}
					stack[top++] = (item){(AXUIElementRef)CFRetain(CFArrayGetValueAtIndex(kids, i)), me, it.depth + 1};
				}
			}
			CFRelease(kids);
		}
	}
	free(stack);
	return n;
}

// mac_press runs an element's press action: mac_no_action when it has none.
int mac_press(void *el) {
	AXError e = AXUIElementPerformAction((AXUIElementRef)el, kAXPressAction);
	return e == kAXErrorActionUnsupported ? mac_no_action : (int)e;
}

// mac_set_value sets an element's value, as text or, for a slider, as a
// number: mac_no_action when it takes none.
int mac_set_value(void *el, const char *utf8, int numeric, double number) {
	CFTypeRef v;
	if (numeric) {
		v = CFNumberCreate(NULL, kCFNumberDoubleType, &number);
	} else {
		v = CFStringCreateWithCString(NULL, utf8, kCFStringEncodingUTF8);
	}
	AXError e = AXUIElementSetAttributeValue((AXUIElementRef)el, kAXValueAttribute, v);
	CFRelease(v);
	return e == kAXErrorAttributeUnsupported ? mac_no_action : (int)e;
}

// mac_focus gives an element the keyboard focus: mac_no_action when it
// takes none.
int mac_focus(void *el) {
	AXError e = AXUIElementSetAttributeValue((AXUIElementRef)el, kAXFocusedAttribute, kCFBooleanTrue);
	return e == kAXErrorAttributeUnsupported ? mac_no_action : (int)e;
}

// mac_has_focus is 1 when an element says it has the keyboard focus now, 0
// when it does not, mac_no_action when it says neither, or the error of
// the read.
int mac_has_focus(void *el) {
	CFTypeRef v = NULL;
	AXError e = AXUIElementCopyAttributeValue((AXUIElementRef)el, kAXFocusedAttribute, &v);
	if (e != kAXErrorSuccess) {
		return e == kAXErrorAttributeUnsupported || e == kAXErrorNoValue ? mac_no_action : (int)e;
	}
	int has = boolOf(v);
	if (v) {
		CFRelease(v);
	}
	return has;
}

// headerName writes what a column's header shows into buf: its title,
// description or value, else its first child's, as a web page's header
// cell holds its words in a text inside it.
static void headerName(AXUIElementRef h, char *buf, size_t n, int depth) {
	buf[0] = 0;
	CFStringRef attrs[] = {kAXTitleAttribute, kAXDescriptionAttribute, kAXValueAttribute};
	for (int i = 0; i < 3 && !buf[0]; i++) {
		CFTypeRef v = NULL;
		if (AXUIElementCopyAttributeValue(h, attrs[i], &v) == kAXErrorSuccess && v) {
			if (!missing(v)) {
				copy(v, buf, n);
			}
			CFRelease(v);
		}
	}
	CFTypeRef kids = NULL;
	if (buf[0] || depth == 0 || AXUIElementCopyAttributeValue(h, kAXChildrenAttribute, &kids) != kAXErrorSuccess || !kids) {
		return;
	}
	if (CFGetTypeID(kids) == CFArrayGetTypeID() && CFArrayGetCount(kids) > 0) {
		headerName((AXUIElementRef)CFArrayGetValueAtIndex(kids, 0), buf, n, depth - 1);
	}
	CFRelease(kids);
}

// columnHeaders are a table's column headers, retained: those the table
// lists, else each of its columns' own, as an AppKit table on a recent
// macOS lists none. NULL when it has neither.
static CFMutableArrayRef columnHeaders(AXUIElementRef table) {
	CFMutableArrayRef out = CFArrayCreateMutable(NULL, 0, &kCFTypeArrayCallBacks);
	CFTypeRef hs = NULL;
	if (AXUIElementCopyAttributeValue(table, kAXColumnHeaderUIElementsAttribute, &hs) == kAXErrorSuccess && hs && CFGetTypeID(hs) == CFArrayGetTypeID() &&
		CFArrayGetCount((CFArrayRef)hs) > 0) {
		CFArrayAppendArray(out, (CFArrayRef)hs, CFRangeMake(0, CFArrayGetCount((CFArrayRef)hs)));
	} else {
		CFTypeRef cols = NULL;
		if (AXUIElementCopyAttributeValue(table, kAXColumnsAttribute, &cols) == kAXErrorSuccess && cols && CFGetTypeID(cols) == CFArrayGetTypeID()) {
			for (CFIndex i = 0; i < CFArrayGetCount((CFArrayRef)cols); i++) {
				CFTypeRef h = NULL;
				if (AXUIElementCopyAttributeValue((AXUIElementRef)CFArrayGetValueAtIndex((CFArrayRef)cols, i), kAXHeaderAttribute, &h) == kAXErrorSuccess && h &&
					CFGetTypeID(h) == AXUIElementGetTypeID()) {
					CFArrayAppendValue(out, h);
				}
				if (h) {
					CFRelease(h);
				}
			}
		}
		if (cols) {
			CFRelease(cols);
		}
	}
	if (hs) {
		CFRelease(hs);
	}
	if (CFArrayGetCount(out) == 0) {
		CFRelease(out);
		return NULL;
	}
	return out;
}

// mac_column_headers writes the names of a table's column headers into
// buf, each ended by the byte 0x1f, as many as fit. It returns how many
// headers the table has, or -1 for one with none.
int mac_column_headers(void *el, char *buf, int n) {
	buf[0] = 0;
	CFMutableArrayRef hs = columnHeaders((AXUIElementRef)el);
	if (!hs) {
		return -1;
	}
	CFIndex count = CFArrayGetCount(hs);
	size_t used = 0;
	for (CFIndex i = 0; i < count; i++) {
		char name[512];
		headerName((AXUIElementRef)CFArrayGetValueAtIndex(hs, i), name, sizeof name, 2);
		size_t l = strlen(name);
		if (used + l + 2 > (size_t)n) {
			break;
		}
		memcpy(buf + used, name, l);
		used += l;
		buf[used++] = 0x1f;
		buf[used] = 0;
	}
	CFRelease(hs);
	return (int)count;
}

// mac_text writes an element's text, its value, as UTF-8 into buf, cut at a
// character's end. It answers mac_protected for a password field, whose
// text is never read, and mac_no_action for an element whose value is not
// text.
int mac_text(void *el, char *buf, int n) {
	buf[0] = 0;
	CFTypeRef role = NULL, sub = NULL, v = NULL;
	AXUIElementCopyAttributeValue((AXUIElementRef)el, kAXRoleAttribute, &role);
	AXUIElementCopyAttributeValue((AXUIElementRef)el, kAXSubroleAttribute, &sub);
	int secure = (role && CFEqual(role, CFSTR("AXSecureTextField"))) || (sub && CFEqual(sub, CFSTR("AXSecureTextField")));
	if (role) {
		CFRelease(role);
	}
	if (sub) {
		CFRelease(sub);
	}
	if (secure) {
		return mac_protected;
	}
	AXError e = AXUIElementCopyAttributeValue((AXUIElementRef)el, kAXValueAttribute, &v);
	if (e != kAXErrorSuccess) {
		return e == kAXErrorAttributeUnsupported || e == kAXErrorNoValue ? mac_no_action : (int)e;
	}
	int text = CFGetTypeID(v) == CFStringGetTypeID();
	if (text) {
		copy(v, buf, (size_t)n);
	}
	CFRelease(v);
	return text ? 0 : mac_no_action;
}

// mac_select_text selects part of an element's text, from start for length,
// counted in UTF-16 units.
int mac_select_text(void *el, long start, long length) {
	CFRange r = CFRangeMake(start, length);
	AXValueRef v = AXValueCreate(kAXValueTypeCFRange, &r);
	AXError e = AXUIElementSetAttributeValue((AXUIElementRef)el, kAXSelectedTextRangeAttribute, v);
	CFRelease(v);
	return e == kAXErrorAttributeUnsupported ? mac_no_action : (int)e;
}

// mac_bounds is where an element is, in points from the top left of the
// main display.
int mac_bounds(void *el, double *x, double *y, double *w, double *h) {
	CFTypeRef p = NULL, s = NULL;
	AXError e1 = AXUIElementCopyAttributeValue((AXUIElementRef)el, kAXPositionAttribute, &p);
	AXError e2 = AXUIElementCopyAttributeValue((AXUIElementRef)el, kAXSizeAttribute, &s);
	CGPoint pt = {0, 0};
	CGSize sz = {0, 0};
	if (p) {
		AXValueGetValue((AXValueRef)p, kAXValueTypeCGPoint, &pt);
		CFRelease(p);
	}
	if (s) {
		AXValueGetValue((AXValueRef)s, kAXValueTypeCGSize, &sz);
		CFRelease(s);
	}
	*x = pt.x, *y = pt.y, *w = sz.width, *h = sz.height;
	return e1 != kAXErrorSuccess ? (int)e1 : (int)e2;
}

// mac_focused_bounds is where the element with the keyboard focus is, in
// points from the top left of the main display; -1 when none has it.
int mac_focused_bounds(double *x, double *y, double *w, double *h) {
	CFTypeRef el = NULL;
	AXError e = AXUIElementCopyAttributeValue(systemWide, kAXFocusedUIElementAttribute, &el);
	if (e != kAXErrorSuccess || !el) {
		return e != kAXErrorSuccess ? (int)e : -1;
	}
	int r = mac_bounds((void *)el, x, y, w, h);
	CFRelease(el);
	return r;
}

// mac_activate makes an app the front one, and brings its window up, out of
// the Dock if it was minimised.
int mac_activate(int pid, long id) {
	AXUIElementRef app = AXUIElementCreateApplication(pid);
	AXError e = AXUIElementSetAttributeValue(app, kAXFrontmostAttribute, kCFBooleanTrue);
	CFRelease(app);
	AXUIElementRef w = (AXUIElementRef)mac_window_element(pid, id);
	if (w) {
		AXUIElementSetAttributeValue(w, kAXMinimizedAttribute, kCFBooleanFalse);
		AXUIElementPerformAction(w, kAXRaiseAction);
		AXUIElementSetAttributeValue(w, kAXMainAttribute, kCFBooleanTrue);
		CFRelease(w);
	}
	return (int)e;
}

// mac_window_act acts on a window as its title bar does: mac_minimize
// presses its minimise button, or sets it minimised when it has none;
// mac_restore brings it back from minimised and out of full screen;
// mac_close presses its close button, and answers mac_no_action when it
// has none.
int mac_window_act(int pid, long id, int what) {
	AXUIElementRef w = (AXUIElementRef)mac_window_element(pid, id);
	if (!w) {
		return kAXErrorInvalidUIElement;
	}
	AXError e = kAXErrorSuccess;
	CFTypeRef v = NULL;
	switch (what) {
	case mac_minimize:
		if (AXUIElementCopyAttributeValue(w, kAXMinimizeButtonAttribute, &v) == kAXErrorSuccess && !missing(v)) {
			e = AXUIElementPerformAction((AXUIElementRef)v, kAXPressAction);
		} else {
			e = AXUIElementSetAttributeValue(w, kAXMinimizedAttribute, kCFBooleanTrue);
		}
		break;
	case mac_restore:
		e = AXUIElementSetAttributeValue(w, kAXMinimizedAttribute, kCFBooleanFalse);
		if (e == kAXErrorSuccess && AXUIElementCopyAttributeValue(w, CFSTR("AXFullScreen"), &v) == kAXErrorSuccess && boolOf(v)) {
			e = AXUIElementSetAttributeValue(w, CFSTR("AXFullScreen"), kCFBooleanFalse);
		}
		break;
	case mac_close:
		if (AXUIElementCopyAttributeValue(w, kAXCloseButtonAttribute, &v) != kAXErrorSuccess || missing(v)) {
			e = mac_no_action;
		} else {
			e = AXUIElementPerformAction((AXUIElementRef)v, kAXPressAction);
		}
		break;
	}
	if (v) {
		CFRelease(v);
	}
	CFRelease(w);
	return (int)e;
}

// mac_window_frame sets a window's position and size, in points from the
// main display's top left: position, size, then position again, as macOS
// keeps a window on its display and a new size may move it.
int mac_window_frame(int pid, long id, double x, double y, double w, double h) {
	AXUIElementRef win = (AXUIElementRef)mac_window_element(pid, id);
	if (!win) {
		return kAXErrorInvalidUIElement;
	}
	CGPoint p = CGPointMake(x, y);
	CGSize s = CGSizeMake(w, h);
	AXValueRef pv = AXValueCreate(kAXValueTypeCGPoint, &p), sv = AXValueCreate(kAXValueTypeCGSize, &s);
	AXError e = AXUIElementSetAttributeValue(win, kAXPositionAttribute, pv);
	if (e == kAXErrorSuccess) {
		e = AXUIElementSetAttributeValue(win, kAXSizeAttribute, sv);
	}
	if (e == kAXErrorSuccess) {
		e = AXUIElementSetAttributeValue(win, kAXPositionAttribute, pv);
	}
	CFRelease(pv);
	CFRelease(sv);
	CFRelease(win);
	return (int)e;
}

// mac_visible_frame is the visible part of the display that holds a point,
// the menu bar and the Dock left out, in points from the main display's top
// left as the window server counts (AppKit counts up from the bottom). It
// is the display's whole rectangle when AppKit lists no screen.
int mac_visible_frame(double px, double py, double *x, double *y, double *w, double *h) {
	@autoreleasepool {
		NSArray<NSScreen *> *screens = NSScreen.screens;
		if (screens.count == 0) {
			CGDirectDisplayID id = 0;
			uint32_t n = 0;
			if (CGGetDisplaysWithPoint(CGPointMake(px, py), 1, &id, &n) != kCGErrorSuccess || n == 0) {
				id = CGMainDisplayID();
			}
			CGRect r = CGDisplayBounds(id);
			*x = r.origin.x, *y = r.origin.y, *w = r.size.width, *h = r.size.height;
			return 0;
		}
		CGFloat top = NSMaxY(screens[0].frame);
		NSScreen *at = screens[0];
		for (NSScreen *s in screens) {
			NSRect f = s.frame;
			if (CGRectContainsPoint(CGRectMake(f.origin.x, top - NSMaxY(f), f.size.width, f.size.height), CGPointMake(px, py))) {
				at = s;
				break;
			}
		}
		NSRect v = at.visibleFrame;
		*x = v.origin.x, *y = top - NSMaxY(v), *w = v.size.width, *h = v.size.height;
		return 0;
	}
}

// post sends an event to the system, as a device would, and frees it.
static int post(CGEventRef e) {
	if (!e) {
		return -1;
	}
	CGEventPost(kCGHIDEventTap, e);
	CFRelease(e);
	return 0;
}

// mac_move moves the pointer to a point.
int mac_move(double x, double y) {
	return post(CGEventCreateMouseEvent(NULL, kCGEventMouseMoved, CGPointMake(x, y), kCGMouseButtonLeft));
}

// mac_mouse sends one left button event at a point, for a drag: the press,
// a move with the button held (an app sees a drag only as these, never as
// plain moves), or the release.
int mac_mouse(double x, double y, int kind) {
	CGEventType t = kind == mac_button_down ? kCGEventLeftMouseDown : kind == mac_button_held ? kCGEventLeftMouseDragged : kCGEventLeftMouseUp;
	CGEventRef e = CGEventCreateMouseEvent(NULL, t, CGPointMake(x, y), kCGMouseButtonLeft);
	if (e && kind != mac_button_held) {
		CGEventSetIntegerValueField(e, kCGMouseEventClickState, 1);
	}
	return post(e);
}

// mac_click moves the pointer to a point and clicks count times with a
// button (0 left, 1 right, 2 middle), the modifiers in flags held.
int mac_click(double x, double y, int button, int count, uint64_t flags) {
	CGPoint p = CGPointMake(x, y);
	CGEventType down = kCGEventLeftMouseDown, up = kCGEventLeftMouseUp;
	CGMouseButton b = kCGMouseButtonLeft;
	if (button == 1) {
		down = kCGEventRightMouseDown, up = kCGEventRightMouseUp, b = kCGMouseButtonRight;
	} else if (button == 2) {
		down = kCGEventOtherMouseDown, up = kCGEventOtherMouseUp, b = kCGMouseButtonCenter;
	}
	if (mac_move(x, y)) {
		return -1;
	}
	usleep(20000);
	for (int i = 1; i <= count; i++) {
		CGEventRef d = CGEventCreateMouseEvent(NULL, down, p, b), u = CGEventCreateMouseEvent(NULL, up, p, b);
		if (!d || !u) {
			return -1;
		}
		CGEventSetIntegerValueField(d, kCGMouseEventClickState, i);
		CGEventSetIntegerValueField(u, kCGMouseEventClickState, i);
		if (flags) {
			CGEventSetFlags(d, (CGEventFlags)flags);
			CGEventSetFlags(u, (CGEventFlags)flags);
		}
		post(d);
		usleep(15000);
		post(u);
		usleep(40000);
	}
	return 0;
}

// mac_scroll moves the pointer to a point and turns the wheel by lines, dy
// up and dx left.
int mac_scroll(double x, double y, int dy, int dx) {
	if (mac_move(x, y)) {
		return -1;
	}
	usleep(20000);
	return post(CGEventCreateScrollWheelEvent(NULL, kCGScrollEventUnitLine, 2, dy, dx));
}

// mac_key presses and releases one key, the modifiers in flags held.
int mac_key(int keycode, uint64_t flags) {
	CGEventRef d = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)keycode, true), u = CGEventCreateKeyboardEvent(NULL, (CGKeyCode)keycode, false);
	if (!d || !u) {
		return -1;
	}
	CGEventSetFlags(d, (CGEventFlags)flags);
	CGEventSetFlags(u, (CGEventFlags)flags);
	post(d);
	usleep(8000);
	return post(u);
}

// mac_type types UTF-16 text, a character at a time, as key events that
// carry the character itself, so the keyboard layout cannot change it. It
// returns how many units it typed.
int mac_type(const uint16_t *chars, int n) {
	for (int i = 0; i < n; i++) {
		int len = (chars[i] >= 0xD800 && chars[i] < 0xDC00 && i + 1 < n) ? 2 : 1;
		CGEventRef d = CGEventCreateKeyboardEvent(NULL, 0, true), u = CGEventCreateKeyboardEvent(NULL, 0, false);
		if (!d || !u) {
			return i;
		}
		CGEventSetFlags(d, 0);
		CGEventSetFlags(u, 0);
		CGEventKeyboardSetUnicodeString(d, len, (const UniChar *)&chars[i]);
		CGEventKeyboardSetUnicodeString(u, len, (const UniChar *)&chars[i]);
		post(d);
		post(u);
		i += len - 1;
		usleep(6000);
	}
	return n;
}

// mac_screen is the rectangle that holds every display, in points.
int mac_screen(double *x, double *y, double *w, double *h) {
	CGDirectDisplayID ids[16];
	uint32_t n = 0;
	if (CGGetActiveDisplayList(16, ids, &n) != kCGErrorSuccess || n == 0) {
		return -1;
	}
	CGRect u = CGDisplayBounds(ids[0]);
	for (uint32_t i = 1; i < n; i++) {
		u = CGRectUnion(u, CGDisplayBounds(ids[i]));
	}
	*x = u.origin.x, *y = u.origin.y, *w = u.size.width, *h = u.size.height;
	return 0;
}

// mac_pasteboard_set puts UTF-8 text on the clipboard, marked as concealed
// and passing (nspasteboard.org's types), which clipboard managers and
// their history leave out; "" empties it. It never reads the clipboard.
int mac_pasteboard_set(const char *text) {
	@autoreleasepool {
		NSPasteboard *pb = NSPasteboard.generalPasteboard;
		if (text[0] == 0) {
			[pb clearContents];
			return 0;
		}
		NSString *s = [NSString stringWithUTF8String:text];
		if (s == nil) {
			return -1;
		}
		NSPasteboardType concealed = @"org.nspasteboard.ConcealedType", transient = @"org.nspasteboard.TransientType";
		[pb declareTypes:@[ NSPasteboardTypeString, concealed, transient ] owner:nil];
		if (![pb setString:s forType:NSPasteboardTypeString]) {
			return -1;
		}
		[pb setData:[NSData data] forType:concealed];
		[pb setData:[NSData data] forType:transient];
		return 0;
	}
}

// mac_pasteboard_count is the clipboard's change count, which macOS
// raises each time anything is put on it or it is emptied.
long mac_pasteboard_count(void) {
	@autoreleasepool {
		return (long)NSPasteboard.generalPasteboard.changeCount;
	}
}

// mac_running_apps lists the running apps people use, up to max, and
// returns how many it wrote: NSWorkspace's, and those that own a window,
// as NSWorkspace's list goes stale in a program with no app loop and
// leaves out an app started after it.
int mac_running_apps(mac_app *out, int max) {
	@autoreleasepool {
		int n = 0;
		NSMutableSet<NSNumber *> *seen = [NSMutableSet set];
		for (NSRunningApplication *app in NSWorkspace.sharedWorkspace.runningApplications) {
			if (app.activationPolicy != NSApplicationActivationPolicyRegular || n >= max) {
				continue;
			}
			mac_app *a = &out[n++];
			memset(a, 0, sizeof *a);
			a->pid = app.processIdentifier;
			[seen addObject:@(a->pid)];
			if (app.localizedName) {
				utf8Copy(a->name, app.localizedName.UTF8String, sizeof a->name);
			}
		}
		for (NSNumber *owner in windowOwners()) {
			if (n >= max) {
				break;
			}
			if ([seen containsObject:owner]) {
				continue;
			}
			mac_app *a = &out[n++];
			memset(a, 0, sizeof *a);
			a->pid = owner.intValue;
			ownerName(a->pid, a->name, sizeof a->name);
		}
		return n;
	}
}

// mac_bundle_pid is the pid of the app running from a bundle, its main
// program and not a helper, or 0. It asks the kernel, so it is current in a
// program with no app loop, where NSWorkspace's list goes stale.
int mac_bundle_pid(const char *bundle) {
	char real[PATH_MAX], prefix[PATH_MAX + 32], path[PROC_PIDPATHINFO_MAXSIZE];
	if (!realpath(bundle, real)) {
		return 0;
	}
	snprintf(prefix, sizeof prefix, "%s/Contents/MacOS/", real);
	int n = proc_listallpids(NULL, 0);
	if (n <= 0) {
		return 0;
	}
	pid_t *pids = calloc(n + 64, sizeof(pid_t));
	n = proc_listallpids(pids, (n + 64) * (int)sizeof(pid_t));
	int found = 0;
	for (int i = 0; i < n && !found; i++) {
		if (proc_pidpath(pids[i], path, sizeof path) > 0 && strncmp(path, prefix, strlen(prefix)) == 0) {
			found = pids[i];
		}
	}
	free(pids);
	return found;
}

// mac_pid_bundle writes the app bundle a program runs from into buf, and
// returns 0, or -1 for a program outside one.
int mac_pid_bundle(int pid, char *buf, int size) {
	char path[PROC_PIDPATHINFO_MAXSIZE];
	if (proc_pidpath(pid, path, sizeof path) <= 0) {
		return -1;
	}
	char *m = strstr(path, ".app/Contents/MacOS/");
	if (!m) {
		return -1;
	}
	m[4] = 0;
	utf8Copy(buf, path, (size_t)size);
	return 0;
}

// mac_input_allowed is 1 when this program may watch the person's presses
// and keys (Input Monitoring); asked to request it, macOS shows its own
// request once.
int mac_input_allowed(int request) {
	if (CGPreflightListenEventAccess()) {
		return 1;
	}
	if (request) {
		CGRequestListenEventAccess();
	}
	return 0;
}

// The event tap of the one recording: its port and run loop source, on a
// thread of its own whose loop runs until tapStopping is set.
static CFMachPortRef tapPort;
static CFRunLoopSourceRef tapSource;
static atomic_int tapStopping;

// tapped is the event tap's callback, on the tap's thread: it hands each
// press and key to the Go side at once and lets the event pass, as macOS
// switches off a tap whose callback is slow. A key held down repeating is
// one key.
static CGEventRef tapped(CGEventTapProxy proxy, CGEventType type, CGEventRef event, void *refcon) {
	switch (type) {
	case kCGEventTapDisabledByTimeout:
	case kCGEventTapDisabledByUserInput:
		CGEventTapEnable(tapPort, true); // macOS switched it off: on again
		break;
	case kCGEventLeftMouseDown:
	case kCGEventRightMouseDown:
	case kCGEventOtherMouseDown: {
		CGPoint at = CGEventGetLocation(event);
		macTapped(0, at.x, at.y, (int)CGEventGetIntegerValueField(event, kCGMouseEventButtonNumber), 0, (uint64_t)CGEventGetFlags(event));
		break;
	}
	case kCGEventKeyDown:
		if (!CGEventGetIntegerValueField(event, kCGKeyboardEventAutorepeat)) {
			CGPoint at = CGEventGetLocation(event); // where the pointer is, where a mark is made
			macTapped(1, at.x, at.y, 0, (int)CGEventGetIntegerValueField(event, kCGKeyboardEventKeycode), (uint64_t)CGEventGetFlags(event));
		}
		break;
	default:
		break;
	}
	return event;
}

// mac_tap_start puts a listen-only event tap for the person's presses and
// keys on the calling thread's run loop, and returns 0, or -1 when macOS
// refuses one, as it does without Input Monitoring.
int mac_tap_start(void) {
	CGEventMask mask = CGEventMaskBit(kCGEventLeftMouseDown) | CGEventMaskBit(kCGEventRightMouseDown) |
	                   CGEventMaskBit(kCGEventOtherMouseDown) | CGEventMaskBit(kCGEventKeyDown);
	tapPort = CGEventTapCreate(kCGSessionEventTap, kCGHeadInsertEventTap, kCGEventTapOptionListenOnly, mask, tapped, NULL);
	if (!tapPort) {
		return -1;
	}
	tapSource = CFMachPortCreateRunLoopSource(kCFAllocatorDefault, tapPort, 0);
	CFRunLoopAddSource(CFRunLoopGetCurrent(), tapSource, kCFRunLoopDefaultMode);
	atomic_store(&tapStopping, 0);
	CGEventTapEnable(tapPort, true);
	return 0;
}

// mac_tap_loop runs the run loop of the thread mac_tap_start ran on, a
// fifth of a second at a time, until mac_tap_stop, then takes the tap off.
void mac_tap_loop(void) {
	while (!atomic_load(&tapStopping)) {
		CFRunLoopRunInMode(kCFRunLoopDefaultMode, 0.2, false);
	}
	CGEventTapEnable(tapPort, false);
	CFRunLoopRemoveSource(CFRunLoopGetCurrent(), tapSource, kCFRunLoopDefaultMode);
	CFRelease(tapSource);
	CFMachPortInvalidate(tapPort);
	CFRelease(tapPort);
	tapSource = NULL;
	tapPort = NULL;
}

// mac_tap_stop asks the tap's loop to stop, which it does within a fifth
// of a second.
void mac_tap_stop(void) {
	atomic_store(&tapStopping, 1);
}

// maxChain is how many elements mac_element_at reads at most, from the
// element up: one deeper below its window is read without the window.
enum { maxChain = 64 };

// mac_element_at reads the element at a point on the screen and its
// ancestors up to its window into out, the window first, as mac_read reads
// them, and returns how many: 0 when there is none. pid and app say whose
// it is, and window the window's number: 0 for an element in no window, as
// the Dock's are. The elements are retained.
int mac_element_at(double x, double y, mac_node *out, int max, int *pid, long *window, char *app, int appn) {
	*pid = 0, *window = 0, app[0] = 0;
	AXUIElementRef el = NULL;
	if (AXUIElementCopyElementAtPosition(systemWide, (float)x, (float)y, &el) != kAXErrorSuccess || !el) {
		return 0;
	}
	pid_t p = 0;
	AXUIElementGetPid(el, &p);
	*pid = p;
	ownerName(p, app, (size_t)appn);
	AXUIElementRef chain[maxChain];
	int n = 0;
	for (AXUIElementRef cur = el; cur;) {
		CFTypeRef role = NULL;
		AXUIElementCopyAttributeValue(cur, kAXRoleAttribute, &role);
		int isApp = role && CFEqual(role, kAXApplicationRole);
		int isWindow = role && CFEqual(role, kAXWindowRole);
		if (role) {
			CFRelease(role);
		}
		if (isApp || n == maxChain || n == max) {
			CFRelease(cur);
			break;
		}
		chain[n++] = cur;
		if (isWindow) {
			*window = windowID(cur);
			break;
		}
		AXUIElementRef parent = NULL;
		if (AXUIElementCopyAttributeValue(cur, kAXParentAttribute, (CFTypeRef *)&parent) != kAXErrorSuccess) {
			parent = NULL;
		}
		cur = parent;
	}
	for (int i = 0; i < n; i++) {
		AXUIElementRef e = chain[n - 1 - i];
		CFArrayRef kids = fill(e, &out[i]);
		if (kids) {
			CFRelease(kids);
		}
		out[i].parent = i - 1;
		CFRelease(e);
	}
	return n;
}
