//go:build !headless

#import <Cocoa/Cocoa.h>
#import <objc/runtime.h>

extern void macReady(void);
extern void macReopen(void);

static id<NSObject> activity;

static BOOL reopen(id self, SEL cmd, NSApplication *app, BOOL visible) {
	if (!visible) {
		macReopen();
	}
	return YES;
}

// macTheme sets the look of all windows: 1 is light, 2 is dark, 0 is that of the system.
void macTheme(int theme) {
	dispatch_async(dispatch_get_main_queue(), ^{
		NSApp.appearance = theme == 0 ? nil : [NSAppearance appearanceNamed:theme == 2 ? NSAppearanceNameDarkAqua : NSAppearanceNameAqua];
	});
}

// macSetup does what Wails has no options for. All of it belongs to the main
// thread.
void macSetup(void) {
	dispatch_async(dispatch_get_main_queue(), ^{
		// Networks have to keep working while no window is visible. The computer
		// may still go to sleep.
		activity = [[[NSProcessInfo processInfo] beginActivityWithOptions:NSActivityUserInitiatedAllowingIdleSystemSleep
			reason:@"Networks are connected"] retain];

		id<NSApplicationDelegate> delegate = [NSApp delegate];
		class_addMethod([delegate class], @selector(applicationShouldHandleReopen:hasVisibleWindows:), (IMP)reopen, "c@:@c");
		// NSApp looks at the methods of its delegate only when it gets one.
		[NSApp setDelegate:nil];
		[NSApp setDelegate:delegate];

		macReady();
	});
}
