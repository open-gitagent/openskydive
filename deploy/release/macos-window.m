// The program OpenSkydive.app runs: a window of its own that shows the
// Console's page, with the Console and Comm Head started behind it and
// stopped when it quits. The page also fits the island, a small pill at
// the bottom of the screen that stays above the other programs while the
// agent works in them. The app also watches the Fn key: two taps start
// listening and one more stops it.

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

// Ports of its own: 8000 and 8080, the quick start's, are often held by
// another program on a person's Mac, and then nothing here would start.
static NSString *const console = @"127.0.0.1:47800";
static NSString *const commhead = @"127.0.0.1:47880";

// Island is the island's panel. A panel with no title bar takes no keys
// unless it says it can, and the page's line to type on needs them.
@interface Island : NSPanel
@end

@implementation Island

// canBecomeKeyWindow lets the person type into the island.
- (BOOL)canBecomeKeyWindow {
	return YES;
}

@end

// App is the application: its window, its island, the page that is in
// one of the two, and the quick start's script that runs the Console and
// Comm Head.
@interface App : NSObject <NSApplicationDelegate, WKUIDelegate, WKScriptMessageHandler>
@property NSWindow *window;
@property Island *island;
@property WKWebView *page;
@property NSTask *services;
@property NSString *home;
@property id<NSObject> atWork;
@property BOOL fnDown;          // Fn is held at the last change
@property BOOL fnAlone;         // no other key was pressed since Fn went down
@property NSTimeInterval fnAt;  // when Fn went down
@property NSTimeInterval tapAt; // when the last tap of Fn alone ended; 0 for none
@property BOOL listening;       // two taps started listening, and no press stopped it yet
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
	// The page asks for the island or the window by a message named osd.
	[with.userContentController addScriptMessageHandler:self name:@"osd"];
	self.page = [[WKWebView alloc] initWithFrame:NSZeroRect configuration:with];
	self.page.UIDelegate = self;
	self.page.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;

	self.window = [[NSWindow alloc] initWithContentRect:NSMakeRect(0, 0, 1100, 760)
	                                          styleMask:NSWindowStyleMaskTitled | NSWindowStyleMaskClosable | NSWindowStyleMaskMiniaturizable | NSWindowStyleMaskResizable
	                                            backing:NSBackingStoreBuffered
	                                              defer:NO];
	self.window.title = @"OpenSkydive";
	[self.window center];
	// The yellow button puts the page in the island, not in the Dock.
	NSButton *yellow = [self.window standardWindowButton:NSWindowMiniaturizeButton];
	yellow.target = self;
	yellow.action = @selector(showIsland:);
	[self buildIsland];
	[self put:self.page in:self.window.contentView];
	[self.window makeKeyAndOrderFront:nil];
	[NSApp activateIgnoringOtherApps:YES];

	[self say:@"Starting OpenSkydive…"];
	// The page reads the microphone on a timer, which macOS slows for an
	// app that is not in front, as this one is while its island shows:
	// what a person said was then heard late, or not at all.
	self.atWork = [NSProcessInfo.processInfo beginActivityWithOptions:NSActivityUserInitiatedAllowingIdleSystemSleep | NSActivityLatencyCritical
	                                                           reason:@"listening for what the person says"];
	[self askForGrants];
	[self watchTalkKey];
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
// On the first start of a new build, what macOS holds about the app is
// cleared first. An app with no Developer ID is known to macOS by its
// exact build: a grant given to an earlier build stays switched on in
// System Settings and is refused to this one. Only then: a grant cleared
// at every start was gone again each time the person reopened the app,
// as macOS asks them to after granting Screen Recording, and a grant
// macOS has not taken up yet looks the same as none.
//
// The build is told by its program file's time, kept in the app's folder.
- (void)askForGrants {
	NSDictionary<NSString *, NSNumber *> *granted = @{
		@"Accessibility": @(AXIsProcessTrusted()),
		@"ScreenCapture": @(CGPreflightScreenCaptureAccess()),
	};
	NSString *folder = [NSHomeDirectory() stringByAppendingPathComponent:@"Library/Application Support/OpenSkydive"];
	NSString *mark = [folder stringByAppendingPathComponent:@"build"];
	NSDate *made = [NSFileManager.defaultManager attributesOfItemAtPath:NSBundle.mainBundle.executablePath error:nil].fileModificationDate;
	NSString *build = [NSString stringWithFormat:@"%.0f", made.timeIntervalSince1970];
	BOOL fresh = ![[NSString stringWithContentsOfFile:mark encoding:NSUTF8StringEncoding error:nil] isEqualToString:build];
	[NSFileManager.defaultManager createDirectoryAtPath:folder withIntermediateDirectories:YES attributes:nil error:nil];
	[build writeToFile:mark atomically:YES encoding:NSUTF8StringEncoding error:nil];
	for (NSString *service in granted) {
		if (fresh && !granted[service].boolValue) {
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
// The window hidden while the island shows is not closed.
- (BOOL)applicationShouldTerminateAfterLastWindowClosed:(NSApplication *)app {
	return !self.island.visible;
}

// applicationWillTerminate stops the services with the app.
- (void)applicationWillTerminate:(NSNotification *)note {
	if (self.services.running) {
		[self.services terminate];
	}
}

// islandWidth and the two heights of the island: a pill, and a taller
// panel while an approval is asked.
static const CGFloat islandWidth = 440, islandShort = 52, islandTall = 150;

// islandFrame is where the island is at height: at the bottom of the
// screen in the middle, above the Dock.
static NSRect islandFrame(CGFloat height) {
	NSRect screen = NSScreen.mainScreen.visibleFrame;
	return NSMakeRect(NSMidX(screen) - islandWidth / 2, NSMinY(screen) + 14, islandWidth, height);
}

// buildIsland makes the island: a small pill with no title bar, at the
// bottom of the screen in the middle, above every other program's
// windows, in full screen and on every desktop too. A click on it does
// not take the keyboard from the program the agent works in.
- (void)buildIsland {
	self.island = [[Island alloc] initWithContentRect:islandFrame(islandShort) styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel backing:NSBackingStoreBuffered defer:NO];
	self.island.level = NSStatusWindowLevel;
	self.island.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorFullScreenAuxiliary;
	self.island.hidesOnDeactivate = NO;
	self.island.becomesKeyOnlyIfNeeded = YES;
	self.island.opaque = NO;
	self.island.backgroundColor = NSColor.clearColor;
	self.island.hasShadow = YES;
	self.island.contentView.wantsLayer = YES;
	self.island.contentView.layer.cornerRadius = islandShort / 2;
	self.island.contentView.layer.masksToBounds = YES;
	self.island.contentView.layer.backgroundColor = [NSColor colorWithRed:0.122 green:0.125 blue:0.133 alpha:1].CGColor;
}

// put moves the page into holder and has it fill it.
- (void)put:(NSView *)page in:(NSView *)holder {
	[page removeFromSuperview];
	page.frame = holder.bounds;
	[holder addSubview:page];
}

// showIsland moves the page into the island and hides the window, and
// tells the page, which goes to its Talk screen and shows only the orb,
// what the agent says and the line to type on. The page is one and the same, so what it hears
// and shows goes on without a break.
- (void)showIsland:(id)sender {
	if (self.island.visible) {
		[self giveUpKeyboard];
		return;
	}
	[self put:self.page in:self.island.contentView];
	[self.page evaluateJavaScript:@"if (!location.hash.startsWith('#/talk')) { location.hash = '#/talk'; } document.documentElement.dataset.island = 'on'" completionHandler:nil];
	[self.island orderFrontRegardless];
	[self.window orderOut:nil];
	// The app gives up the front: macOS lets no other program bring a
	// window forward past the app in front, so while this app held it
	// the agent could not bring forward the window it works in.
	[NSApp deactivate];
}

// giveUpKeyboard hands the keyboard back to the program the agent works
// in. A click on the island, on its orb or on Approve, makes the island
// the window that takes keys, and the system then says this app holds the
// keyboard: the driver, which waits until the agent's window holds it,
// waited five seconds at every step and gave up. Taking the island off
// the screen and putting it back lets go of the keys.
- (void)giveUpKeyboard {
	if (!self.island.visible) {
		return;
	}
	if (self.island.keyWindow) {
		[self.island orderOut:nil];
		[self.island orderFrontRegardless];
	}
	[NSApp deactivate];
}

// showWindow moves the page back into the window and hides the island.
- (void)showWindow:(id)sender {
	BOOL small = self.island.visible;
	if (small) {
		[self put:self.page in:self.window.contentView];
		[self.page evaluateJavaScript:@"delete document.documentElement.dataset.island" completionHandler:nil];
	}
	[self.window makeKeyAndOrderFront:nil];
	[NSApp activateIgnoringOtherApps:YES];
	if (small) {
		[self.island orderOut:nil];
	}
}

// watchTalkKey watches the Fn key in every program: two taps of it alone
// start listening, and the next press stops it. A press held longer than
// a tap, or with another key, is Fn's own use and starts nothing. The page
// is told as Comm Head tells it in a chat, so it works before any chat.
- (void)watchTalkKey {
	void (^seen)(NSEvent *) = ^(NSEvent *e) {
		if (e.type == NSEventTypeKeyDown) {
			self.fnAlone = NO;
			return;
		}
		if (e.keyCode != 63) {
			return; // another modifier
		}
		BOOL down = (e.modifierFlags & NSEventModifierFlagFunction) != 0;
		NSTimeInterval now = NSDate.timeIntervalSinceReferenceDate;
		if (down && !self.fnDown) {
			self.fnDown = YES;
			self.fnAlone = YES;
			self.fnAt = now;
			if (self.listening) {
				// This press stops listening, and is no tap.
				self.listening = NO;
				self.tapAt = 0;
				self.fnAlone = NO;
				[self tellTalkKey:@"stop"];
			}
		} else if (!down && self.fnDown) {
			self.fnDown = NO;
			if (!self.fnAlone || now - self.fnAt > 0.35) {
				self.tapAt = 0;
			} else if (self.tapAt > 0 && self.fnAt - self.tapAt <= 0.45) {
				self.tapAt = 0;
				self.listening = YES;
				[self tellTalkKey:@"start"];
			} else {
				self.tapAt = now;
			}
		}
	};
	NSEventMask mask = NSEventMaskFlagsChanged | NSEventMaskKeyDown;
	[NSEvent addGlobalMonitorForEventsMatchingMask:mask handler:seen];
	[NSEvent addLocalMonitorForEventsMatchingMask:mask handler:^NSEvent *(NSEvent *e) {
		seen(e);
		return e;
	}];
}

// tellTalkKey tells the page the talk key asked to start or stop
// listening, and shows the island when it starts and the window is not
// open, where the person sees it listen.
- (void)tellTalkKey:(NSString *)what {
	if ([what isEqual:@"start"] && !self.window.visible) {
		[self showIsland:nil];
	}
	NSString *js = [NSString stringWithFormat:@"window.dispatchEvent(new CustomEvent('osd-talk-key', {detail: '%@'}))", what];
	[self.page evaluateJavaScript:js completionHandler:nil];
}

// userContentController:didReceiveScriptMessage: does what the page asks
// for: "island" when the agent starts to work, so the window is out of
// its way, "window" when the person asks for it, and "yield" as each of
// the agent's steps begins, so the island does not hold the keyboard the
// step needs. A message that
// begins "mic: " is what the page's microphone did, kept in page.log in
// the app's folder with its time: it says when the microphone listened,
// heard and sent, never what was said.
// "tall" and "short" set the island's height, taller while an approval
// is asked.
- (void)userContentController:(WKUserContentController *)controller didReceiveScriptMessage:(WKScriptMessage *)message {
	if ([message.body isEqual:@"island"]) {
		[self showIsland:nil];
	} else if ([message.body isEqual:@"window"]) {
		[self showWindow:nil];
	} else if ([message.body isEqual:@"yield"]) {
		[self giveUpKeyboard];
	} else if ([message.body isEqual:@"tall"] || [message.body isEqual:@"short"]) {
		CGFloat height = [message.body isEqual:@"tall"] ? islandTall : islandShort;
		[self.island setFrame:islandFrame(height) display:YES animate:self.island.visible];
		self.island.contentView.layer.cornerRadius = height == islandShort ? islandShort / 2 : 18;
	} else if ([message.body isKindOfClass:NSString.class] && [message.body hasPrefix:@"mic: "]) {
		FILE *log = fopen([self.home stringByAppendingPathComponent:@"page.log"].fileSystemRepresentation, "a");
		if (log) {
			fprintf(log, "%s %s\n", [[NSISO8601DateFormatter new] stringFromDate:NSDate.date].UTF8String, [message.body UTF8String]);
			fclose(log);
		}
	}
}

// applicationShouldHandleReopen brings the window back at a click on the
// app in the Dock, where a person looks for a window they cannot see.
- (BOOL)applicationShouldHandleReopen:(NSApplication *)app hasVisibleWindows:(BOOL)visible {
	[self showWindow:nil];
	return NO;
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
	NSMenuItem *small = [window addItemWithTitle:@"Show as Island" action:@selector(showIsland:) keyEquivalent:@"m"];
	small.target = self;
	NSMenuItem *whole = [window addItemWithTitle:@"Show Window" action:@selector(showWindow:) keyEquivalent:@"0"];
	whole.target = self;
	NSMenuItem *again = [window addItemWithTitle:@"Reload" action:@selector(reload:) keyEquivalent:@"r"];
	again.target = self;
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
