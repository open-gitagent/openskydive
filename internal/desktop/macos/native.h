// The macOS backend's calls into macOS, made in native_darwin.m. An
// element is a retained AXUIElementRef, handed to Go as a plain pointer and
// given back with mac_release.
//
// What the calls answer besides 0: two codes of their own, and the
// errors of macOS's (AXError) the backend tells apart, by name.
enum {
	mac_no_action = -2,      // the element has no such action or attribute
	mac_protected = -3,      // a password field, whose text is never read
	mac_gone = -25202,       // kAXErrorInvalidUIElement: the element no longer exists
	mac_no_answer = -25204,  // kAXErrorCannotComplete: the app did not answer in time
	mac_no_access = -25211,  // kAXErrorAPIDisabled: no Accessibility access
};

// What mac_window_act does to a window, as its title bar would.
enum { mac_minimize, mac_restore, mac_close };

// What mac_mouse sends, for a drag: the left button's press, a move with
// it held, and its release.
enum { mac_button_down, mac_button_held, mac_button_up };
#include <stdint.h>

typedef struct {
	long id;
	int pid;
	int minimized;
	int offscreen; // on another desktop (Space), or of a hidden app
	double x, y, w, h;
	char owner[256];
	char title[512];
} mac_window;

typedef struct {
	void *ref;
	int parent; // its parent's place in the same array; -1 for the root
	char role[48];
	char subrole[48];
	char name[512];
	char value[1024];
	int focused, enabled, selected, expanded, collapsible, checked, mixed;
	int settable, press;
	int protected; // a password field, whose value is never read
	double x, y, w, h;
} mac_node;

typedef struct {
	int pid;
	char name[256];
} mac_app;

int mac_trusted(int prompt);
int mac_capture_allowed(int request);
void mac_init(double timeout);

int mac_windows(mac_window *out, int max);
int mac_window_onscreen(long wid);
int mac_frontmost_pid(void);
long mac_focused_window(int pid);
void *mac_window_element(int pid, long id);
void mac_wake(int pid);
void mac_enhance(int pid);
int mac_read(void *root, mac_node *out, int max, int maxdepth);
void mac_release(void *ref);

int mac_press(void *el);
int mac_set_value(void *el, const char *utf8, int numeric, double number);
int mac_focus(void *el);
int mac_has_focus(void *el);
int mac_text(void *el, char *buf, int n);
int mac_column_headers(void *el, char *buf, int n);
int mac_select_text(void *el, long start, long length);
int mac_bounds(void *el, double *x, double *y, double *w, double *h);
int mac_focused_bounds(double *x, double *y, double *w, double *h);

int mac_activate(int pid, long id);
int mac_window_act(int pid, long id, int what);
int mac_window_frame(int pid, long id, double x, double y, double w, double h);
int mac_visible_frame(double px, double py, double *x, double *y, double *w, double *h);

int mac_move(double x, double y);
int mac_mouse(double x, double y, int kind);
int mac_click(double x, double y, int button, int count, uint64_t flags);
int mac_scroll(double x, double y, int dy, int dx);
int mac_key(int keycode, uint64_t flags);
int mac_type(const uint16_t *chars, int n);
int mac_screen(double *x, double *y, double *w, double *h);

int mac_pasteboard_set(const char *text);
long mac_pasteboard_count(void);

int mac_input_allowed(int request);
int mac_tap_start(void);
void mac_tap_loop(void);
void mac_tap_stop(void);
int mac_element_at(double x, double y, mac_node *out, int max, int *pid, long *window, char *app, int appn);

// macTapped is the Go side's: the event tap hands it each of the person's
// presses (key 0, at x, y with a button) and keys (key 1, by code).
extern void macTapped(int key, double x, double y, int button, int code, uint64_t flags);
int mac_running_apps(mac_app *out, int max);
int mac_bundle_pid(const char *bundle);
int mac_pid_bundle(int pid, char *buf, int size);
