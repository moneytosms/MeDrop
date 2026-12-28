// Closing the window keeps MeDrop running from the menu bar, out of the Dock.
// Wails only offers "hide the whole app" and keeps the Dock icon, so its
// window delegate's close answer is replaced here.
#import <Cocoa/Cocoa.h>
#import <objc/runtime.h>
#include "_cgo_export.h"

static NSStatusItem *statusItem;
static NSWindow *mainWindow;
static BOOL enabled = YES;
static IMP hideApplication; // what Wails does on close

static void reveal(void) {
	if (statusItem == nil) return;
	[[NSStatusBar systemStatusBar] removeStatusItem:statusItem];
	[statusItem release];
	statusItem = nil;
	[NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
	[mainWindow makeKeyAndOrderFront:nil];
	[NSApp activateIgnoringOtherApps:YES];
	menuBarRevealed();
}

@interface MeDropMenuBar : NSObject
@end
@implementation MeDropMenuBar
+ (void)open:(id)sender { reveal(); }
@end

static void conceal(void) {
	[mainWindow orderOut:nil];
	if (statusItem == nil) {
		statusItem = [[[NSStatusBar systemStatusBar] statusItemWithLength:NSSquareStatusItemLength] retain];
		NSImage *image = [NSImage imageWithSystemSymbolName:@"arrow.up.arrow.down.circle" accessibilityDescription:@"MeDrop"];
		[image setTemplate:YES];
		statusItem.button.image = image;
		NSMenu *menu = [[[NSMenu alloc] init] autorelease];
		NSMenuItem *open = [menu addItemWithTitle:@"Open MeDrop" action:@selector(open:) keyEquivalent:@""];
		open.target = [MeDropMenuBar class];
		NSMenuItem *quit = [menu addItemWithTitle:@"Quit MeDrop" action:@selector(terminate:) keyEquivalent:@""];
		quit.target = NSApp;
		statusItem.menu = menu;
	}
	[NSApp setActivationPolicy:NSApplicationActivationPolicyAccessory];
	menuBarConcealed();
}

static BOOL shouldClose(id self, SEL _cmd, NSWindow *sender) {
	if (!enabled) return ((BOOL (*)(id, SEL, NSWindow *))hideApplication)(self, _cmd, sender);
	mainWindow = sender;
	conceal();
	return NO;
}

// Opening MeDrop again (Finder, Spotlight) while it is only in the menu bar.
static BOOL shouldReopen(id self, SEL _cmd, NSApplication *app, BOOL visible) {
	reveal();
	return YES;
}

void installMenuBar(bool background) {
	dispatch_async(dispatch_get_main_queue(), ^{
		Method close = class_getInstanceMethod(NSClassFromString(@"WindowDelegate"), @selector(windowShouldClose:));
		if (close == NULL) return;
		hideApplication = method_setImplementation(close, (IMP)shouldClose);
		class_addMethod(NSClassFromString(@"AppDelegate"), @selector(applicationShouldHandleReopen:hasVisibleWindows:), (IMP)shouldReopen, "c@:@c");
		id delegate = [NSApp delegate];
		[NSApp setDelegate:nil];
		[NSApp setDelegate:delegate];
		if (!background) return;
		for (NSWindow *window in [NSApp windows]) {
			if ([window isKindOfClass:NSClassFromString(@"WailsWindow")]) mainWindow = window;
		}
		if (mainWindow != nil) conceal();
	});
}

void setMenuBarEnabled(bool on) {
	dispatch_async(dispatch_get_main_queue(), ^{ enabled = on; });
}

void revealFromMenuBar(void) {
	dispatch_async(dispatch_get_main_queue(), ^{ reveal(); });
}
