#import "shell_darwin.h"
#import <Cocoa/Cocoa.h>
#import <ServiceManagement/ServiceManagement.h>
#import <UserNotifications/UserNotifications.h>

// Implemented in Go (shell_darwin.go).
extern void zygosShellOpen(void);
extern void zygosShellQuit(void);

@interface ZygosShell : NSObject <UNUserNotificationCenterDelegate>
@property(strong) NSStatusItem *item;
@property(strong) NSMenuItem *statusLine;
@end

@implementation ZygosShell
- (void)open:(id)sender { zygosShellOpen(); }
- (void)quit:(id)sender { zygosShellQuit(); }

// Show the banner even while the app is in front, and open the window on a click.
- (void)userNotificationCenter:(UNUserNotificationCenter *)center
       willPresentNotification:(UNNotification *)notification
         withCompletionHandler:(void (^)(UNNotificationPresentationOptions))handler {
	// While the user looks at the app, its own toasts are enough.
	if ([NSApp isActive]) { handler(UNNotificationPresentationOptionNone); return; }
	handler(UNNotificationPresentationOptionBanner | UNNotificationPresentationOptionSound);
}
- (void)userNotificationCenter:(UNUserNotificationCenter *)center
didReceiveNotificationResponse:(UNNotificationResponse *)response
         withCompletionHandler:(void (^)(void))handler {
	zygosShellOpen();
	handler();
}
@end

static ZygosShell *shell(void) {
	static ZygosShell *s;
	static dispatch_once_t once;
	dispatch_once(&once, ^{ s = [ZygosShell new]; });
	return s;
}

static void onMain(void (^block)(void)) {
	if ([NSThread isMainThread]) block(); else dispatch_async(dispatch_get_main_queue(), block);
}

void zygos_tray_start(const char *openLabel, const char *quitLabel) {
	NSString *open = [NSString stringWithUTF8String:openLabel];
	NSString *quit = [NSString stringWithUTF8String:quitLabel];
	onMain(^{
		ZygosShell *s = shell();
		if (s.item) return;
		s.item = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
		NSStatusBarButton *button = s.item.button;
		NSImage *icon = [NSImage imageWithSystemSymbolName:@"scalemass" accessibilityDescription:@"Zygos"];
		if (icon) { icon.template = YES; button.image = icon; } else { button.title = @"Zygos"; }
		NSMenu *menu = [NSMenu new];
		s.statusLine = [[NSMenuItem alloc] initWithTitle:@"" action:nil keyEquivalent:@""];
		s.statusLine.enabled = NO;
		s.statusLine.hidden = YES;
		[menu addItem:s.statusLine];
		NSMenuItem *o = [[NSMenuItem alloc] initWithTitle:open action:@selector(open:) keyEquivalent:@""];
		o.target = s;
		[menu addItem:o];
		[menu addItem:[NSMenuItem separatorItem]];
		NSMenuItem *q = [[NSMenuItem alloc] initWithTitle:quit action:@selector(quit:) keyEquivalent:@""];
		q.target = s;
		[menu addItem:q];
		s.item.menu = menu;
	});
}

void zygos_tray_set_status(const char *status) {
	NSString *text = [NSString stringWithUTF8String:status];
	onMain(^{
		ZygosShell *s = shell();
		s.statusLine.title = text;
		s.statusLine.hidden = text.length == 0;
	});
}

void zygos_tray_stop(void) {
	onMain(^{
		ZygosShell *s = shell();
		if (s.item) { [[NSStatusBar systemStatusBar] removeStatusItem:s.item]; s.item = nil; }
	});
}

void zygos_notify(const char *title, const char *body) {
	NSString *t = [NSString stringWithUTF8String:title];
	NSString *b = [NSString stringWithUTF8String:body];
	UNUserNotificationCenter *center = [UNUserNotificationCenter currentNotificationCenter];
	center.delegate = shell();
	[center requestAuthorizationWithOptions:(UNAuthorizationOptionAlert | UNAuthorizationOptionSound)
	                      completionHandler:^(BOOL granted, NSError *error) {
		if (!granted) return;
		UNMutableNotificationContent *content = [UNMutableNotificationContent new];
		content.title = t;
		content.body = b;
		content.sound = [UNNotificationSound defaultSound];
		UNNotificationRequest *req = [UNNotificationRequest requestWithIdentifier:[[NSUUID UUID] UUIDString] content:content trigger:nil];
		[center addNotificationRequest:req withCompletionHandler:nil];
	}];
}

int zygos_login_item_get(void) {
	if (@available(macOS 13.0, *)) {
		SMAppServiceStatus st = SMAppService.mainAppService.status;
		return (st == SMAppServiceStatusEnabled || st == SMAppServiceStatusRequiresApproval) ? 1 : 0;
	}
	return -1;
}

int zygos_login_item_set(int on, char **outErr) {
	if (@available(macOS 13.0, *)) {
		NSError *err = nil;
		BOOL ok = on ? [SMAppService.mainAppService registerAndReturnError:&err]
		             : [SMAppService.mainAppService unregisterAndReturnError:&err];
		if (!ok) {
			*outErr = strdup(err.localizedDescription.UTF8String ?: "unknown error");
			return 0;
		}
		return 1;
	}
	*outErr = strdup("login items need macOS 13 or newer");
	return 0;
}
