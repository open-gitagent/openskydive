// The program OpenSkydive.app runs: a window of its own that shows the
// Console's page, with the Console and Comm Head started behind it and
// stopped when it quits.

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

// Ports of its own: 8000 and 8080, the quick start's, are often held by
// another program on a person's Mac, and then nothing here would start.
static NSString *const console = @"127.0.0.1:47800";
static NSString *const commhead = @"127.0.0.1:47880";

// App is the application: its window, the page in it, and the quick
// start's script that runs the Console and Comm Head.
@interface App : NSObject <NSApplicationDelegate, WKUIDelegate>
@property NSWindow *window;
@property WKWebView *page;
@property NSTask *services;
@property NSString *home;
@property NSRect usual;
@end

@implementation App

// applicationDidFinishLaunching opens the window, starts the services and
// shows the page once they answer.
- (void)applicationDidFinishLaunching:(NSNotification *)note {
	[self buildMenu];

	// The talk key starts the microphone with no click in the page, which
	// a page may do only when sound needs no click first.
	WKWebViewConfiguration *with = [WKWebViewConfiguration new];
	with.mediaTypesRequiringUserActionForPlayback = WKAudiovisualMediaTypeNone;
	self.page = [[WKWebView alloc] initWithFrame:NSZeroRect configuration:with];
	self.page.UIDelegate = self;

	self.window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 1100, 760)
	                                          styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable
	                                            backing:NSBackingStoreBuffered
	                                              defer:NO];
	self.window.title = @"OpenSkydive";
	self.window.contentView = self.page;
	[self.window center];
	[self.window makeKeyAndOrderFront:nil];
	[NSApp activateIgnoringOtherApps:YES];

	[self say:@"Starting OpenSkydive…"];
	[self askForGrants];
	[self startServices];
	[self showWhenStarted:0];
}

// say shows words in the window in place of the page.
- (void)say:(NSString *)words {
	NSString *html = [NSString stringWithFormat:@"<body style=\"font: 15px -apple-system; color: #888; background: #1f2022; display: grid; place-items: center; height: 100vh; margin: 0; white-space: pre-wrap; text-align: center\">%@</body>", words];
	[self.page loadHTMLString:html baseURL:nil];
}

// askForGrants has macOS ask the person for Accessibility and Screen
// Recording where the app has not got them, which lists the app, by its
// name, on their pages in System Settings.
//
// The app asks, not Comm Head: Comm Head and the driver are allowed what
// this app is, as it started them, and a request made by Comm Head can
// be listed under its program's name, "commhead", once for each build,
// where a person cannot tell which line to switch on.
//
// What macOS holds about the app is cleared first. An app with no
// Developer ID is known to macOS by its exact build: a grant given to an
// earlier build stays switched on in System Settings and is refused to
// this one.
- (void)askForGrants {
	NSDictionary<NSString *, NSNumber *> *granted = @{
		@"Accessibility": @(AXIsProcessTrusted()),
		@"ScreenCapture": @(CGPreflightScreenCaptureAccess()),
	};
	for (NSString *service in granted) {
		if (!granted[service].boolValue) {
			[[NSTask launchedTaskWithExecutableURL:[NSURL fileURLWithPath:@"/usr/bin/tccutil"] arguments:@[@"reset", service, NSBundle.mainBundle.bundleIdentifier] error:nil terminationHandler:nil] waitUntilExit];
		}
	}
	if (!granted[@"Accessibility"].boolValue) {
		AXIsProcessTrustedWithOptions((__bridge CFDictionaryRef) @{(__bridge NSString *)kAXTrustedCheckOptionPrompt: @YES});
	}
	if (!granted[@"ScreenCapture"].boolValue) {
		CGRequestScreenCaptureAccess();
	}
}

// startServices runs the quick start's script, which runs the Console and
// Comm Head until it is told to stop. A copy of the script left running
// is stopped first, as it would hold the ports: one of an app that
// crashed, or of another copy of the app, such as an older one opened
// from its disk image.
- (void)startServices {
	NSString *script = [NSBundle.mainBundle.resourcePath stringByAppendingPathComponent:@"deploy/quickstart/quickstart.sh"];
	self.home = [NSHomeDirectory() stringByAppendingPathComponent:@"Library/Application Support/OpenSkydive"];
	[NSFileManager.defaultManager createDirectoryAtPath:self.home withIntermediateDirectories:YES attributes:nil error:nil];
	NSTask *left = [NSTask launchedTaskWithExecutableURL:[NSURL fileURLWithPath:@"/usr/bin/pkill"] arguments:@[@"-f", @"OpenSkydive.app/Contents/Resources/deploy/quickstart/quickstart.sh"] error:nil terminationHandler:nil];
	[left waitUntilExit];
	if (left.terminationStatus == 0) {
		[NSThread sleepForTimeInterval:1];
	}

	NSString *log = [self.home stringByAppendingPathComponent:@"start.log"];
	[NSFileManager.defaultManager createFileAtPath:log contents:nil attributes:nil];
	NSMutableDictionary *env = [NSProcessInfo.processInfo.environment mutableCopy];
	env[@"OPENSKYDIVE_HOME"] = self.home;
	env[@"CONSOLE_ADDR"] = console;
	env[@"COMMHEAD_ADDR"] = commhead;
	self.services = [NSTask new];
	self.services.executableURL = [NSURL fileURLWithPath:@"/bin/sh"];
	self.services.arguments = @[script];
	self.services.environment = env;
	self.services.standardOutput = [NSFileHandle fileHandleForWritingAtPath:log];
	self.services.standardError = self.services.standardOutput;
	NSError *err;
	if (![self.services launchAndReturnError:&err]) {
		[self say:[NSString stringWithFormat:@"OpenSkydive did not start: %@", err.localizedDescription]];
	}
}

// showWhenStarted shows the page once the Console holds this computer,
// asking every half second: the Console alone answers a moment before,
// also when Comm Head did not start. After 20 seconds, or when the script
// has ended, it says where the reason is.
- (void)showWhenStarted:(int)asked {
	NSString *base = [@"http://" stringByAppendingString:console];
	if (asked >= 40 || !self.services.running) {
		[self say:[NSString stringWithFormat:@"OpenSkydive did not start.\nThe reason is in %@/start.log", self.home]];
		return;
	}
	NSURL *computers = [NSURL URLWithString:[base stringByAppendingString:@"/api/computers"]];
	[[NSURLSession.sharedSession dataTaskWithURL:computers completionHandler:^(NSData *body, NSURLResponse *answer, NSError *err) {
		BOOL added = body && [[[NSString alloc] initWithData:body encoding:NSUTF8StringEncoding] containsString:@"\"id\""];
		dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (added ? 0 : NSEC_PER_SEC / 2)), dispatch_get_main_queue(), ^{
			if (added) {
				[self.page loadRequest:[NSURLRequest requestWithURL:[NSURL URLWithString:[base stringByAppendingString:@"/#/talk"]]]];
			} else {
				[self showWhenStarted:asked + 1];
			}
		});
	}] resume];
}

// applicationShouldTerminateAfterLastWindowClosed makes closing the
// window quit the app: with no page open nobody could speak to the agent.
- (BOOL)applicationShouldTerminateAfterLastWindowClosed:(NSApplication *)app {
	return YES;
}

// applicationWillTerminate stops the services with the app.
- (void)applicationWillTerminate:(NSNotification *)note {
	if (self.services.running) {
		[self.services terminate];
	}
}

// keepOnTop makes the window small and keeps it above every other
// program's, in full screen too, so the agent is spoken to and seen while
// it works in them; chosen again, it gives the window its size back.
- (void)keepOnTop:(NSMenuItem *)item {
	BOOL on = item.state != NSControlStateValueOn;
	item.state = on ? NSControlStateValueOn : NSControlStateValueOff;
	self.window.level = on ? NSFloatingWindowLevel : NSNormalWindowLevel;
	self.window.collectionBehavior = on ? NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary : NSWindowCollectionBehaviorDefault;
	if (!on) {
		[self.window setFrame:self.usual display:YES animate:YES];
		return;
	}
	self.usual = self.window.frame;
	NSRect screen = self.window.screen.visibleFrame;
	NSSize small = NSMakeSize(460, 400);
	[self.window setFrame:NSMakeRect(NSMidX(screen) - small.width / 2, NSMaxY(screen) - small.height, small.width, small.height) display:YES animate:YES];
}

// reload reads the page again.
- (void)reload:(id)sender {
	[self.page reload];
}

// buildMenu makes the menus. A window made in code has none, and without
// an Edit menu Cmd+V would not paste a key into the page.
- (void)buildMenu {
	NSMenu *bar = [NSMenu new];
	NSMenu *app = [NSMenu new];
	[app addItemWithTitle:@"Hide OpenSkydive" action:@selector(hide:) keyEquivalent:@"h"];
	[app addItemWithTitle:@"Quit OpenSkydive" action:@selector(terminate:) keyEquivalent:@"q"];
	NSMenu *edit = [[NSMenu alloc] initWithTitle:@"Edit"];
	[edit addItemWithTitle:@"Undo" action:@selector(undo:) keyEquivalent:@"z"];
	[edit addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
	[edit addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
	[edit addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
	[edit addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];
	NSMenu *window = [[NSMenu alloc] initWithTitle:@"Window"];
	NSMenuItem *top = [window addItemWithTitle:@"Keep on Top" action:@selector(keepOnTop:) keyEquivalent:@"t"];
	top.target = self;
	NSMenuItem *again = [window addItemWithTitle:@"Reload" action:@selector(reload:) keyEquivalent:@"r"];
	again.target = self;
	[window addItemWithTitle:@"Minimize" action:@selector(performMiniaturize:) keyEquivalent:@"m"];
	[window addItemWithTitle:@"Close" action:@selector(performClose:) keyEquivalent:@"w"];
	for (NSMenu *menu in @[app, edit, window]) {
		NSMenuItem *holder = [bar addItemWithTitle:menu.title action:nil keyEquivalent:@""];
		holder.submenu = menu;
	}
	NSApp.mainMenu = bar;
}

// webView:requestMediaCapturePermissionForOrigin:... lets the app's own
// page use the microphone; macOS still asks the person once for the app.
- (void)webView:(WKWebView *)view requestMediaCapturePermissionForOrigin:(WKSecurityOrigin *)origin initiatedByFrame:(WKFrameInfo *)frame type:(WKMediaCaptureType)type decisionHandler:(void (^)(WKPermissionDecision))decide {
	decide([origin.host isEqualToString:@"127.0.0.1"] ? WKPermissionDecisionGrant : WKPermissionDecisionDeny);
}

// webView:runJavaScriptConfirmPanelWithMessage:... shows the page's
// questions, such as whether to remove a computer: a web view shows none
// by itself, and the page would take the answer as no.
- (void)webView:(WKWebView *)view runJavaScriptConfirmPanelWithMessage:(NSString *)message initiatedByFrame:(WKFrameInfo *)frame completionHandler:(void (^)(BOOL))answer {
	NSAlert *ask = [NSAlert new];
	ask.messageText = message;
	[ask addButtonWithTitle:@"OK"];
	[ask addButtonWithTitle:@"Cancel"];
	answer([ask runModal] == NSAlertFirstButtonReturn);
}

@end

// main runs the application.
int main(void) {
	@autoreleasepool {
		NSApplication *app = [NSApplication sharedApplication];
		App *delegate = [App new];
		app.delegate = delegate;
		[app setActivationPolicy:NSApplicationActivationPolicyRegular];
		[app run];
	}
	return 0;
}
