//go:build darwin && desktop

#import <Cocoa/Cocoa.h>
#import <WebKit/WebKit.h>

extern void hsPrxDarwinSetRoutingMode(char *mode);
extern void hsPrxDarwinProbeNow(void);
extern void hsPrxDarwinOnQuit(void);

@interface HSPrxAppDelegate : NSObject <NSApplicationDelegate, NSWindowDelegate, WKNavigationDelegate>
@property (strong, nonatomic) NSWindow *window;
@property (strong, nonatomic) WKWebView *webView;
@property (strong, nonatomic) NSStatusItem *statusItem;
@property (copy, nonatomic) NSString *initialURL;
@property (copy, nonatomic) NSString *windowTitle;
@property (assign, nonatomic) BOOL startMinimized;
@property (assign, nonatomic) BOOL quitting;
@property (assign, nonatomic) BOOL alertOpen;
- (void)showMainWindow:(id)sender;
- (void)updateTrayWithBadge:(NSString *)badge lines:(NSString *)lines routeMode:(NSString *)mode lang:(NSString *)lang;
- (void)showCriticalTitle:(NSString *)title message:(NSString *)message;
@end

static HSPrxAppDelegate *gDelegate = nil;

@implementation HSPrxAppDelegate

- (void)setupMainMenu {
    NSMenu *menubar = [[NSMenu alloc] init];
    NSMenuItem *appMenuItem = [[NSMenuItem alloc] init];
    [menubar addItem:appMenuItem];

    NSMenu *appMenu = [[NSMenu alloc] init];
    NSMenuItem *quitMenuItem = [[NSMenuItem alloc] initWithTitle:@"Quit HS-PRX"
                                                          action:@selector(quitApp:)
                                                   keyEquivalent:@"q"];
    quitMenuItem.target = self;
    [appMenu addItem:quitMenuItem];
    [appMenuItem setSubmenu:appMenu];

    // Standard Edit menu so Cmd+C / Cmd+V / Cmd+A / Cmd+Z work inside WKWebView.
    NSMenuItem *editMenuItem = [[NSMenuItem alloc] init];
    [menubar addItem:editMenuItem];
    NSMenu *editMenu = [[NSMenu alloc] initWithTitle:@"Edit"];
    [editMenu addItemWithTitle:@"Undo" action:@selector(undo:) keyEquivalent:@"z"];
    [editMenu addItemWithTitle:@"Redo" action:@selector(redo:) keyEquivalent:@"Z"];
    [editMenu addItem:[NSMenuItem separatorItem]];
    [editMenu addItemWithTitle:@"Cut" action:@selector(cut:) keyEquivalent:@"x"];
    [editMenu addItemWithTitle:@"Copy" action:@selector(copy:) keyEquivalent:@"c"];
    [editMenu addItemWithTitle:@"Paste" action:@selector(paste:) keyEquivalent:@"v"];
    [editMenu addItemWithTitle:@"Select All" action:@selector(selectAll:) keyEquivalent:@"a"];
    [editMenuItem setSubmenu:editMenu];

    NSMenuItem *winMenuItem = [[NSMenuItem alloc] init];
    [menubar addItem:winMenuItem];
    NSMenu *winMenu = [[NSMenu alloc] initWithTitle:@"Window"];
    [winMenu addItemWithTitle:@"Close" action:@selector(performClose:) keyEquivalent:@"w"];
    [winMenuItem setSubmenu:winMenu];

    [NSApp setMainMenu:menubar];
}

- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    [self setupMainMenu];

    NSRect frame = NSMakeRect(0, 0, 1060, 720);
    NSWindowStyleMask style = NSWindowStyleMaskTitled |
                              NSWindowStyleMaskClosable |
                              NSWindowStyleMaskMiniaturizable |
                              NSWindowStyleMaskResizable;

    self.window = [[NSWindow alloc] initWithContentRect:frame
                                              styleMask:style
                                                backing:NSBackingStoreBuffered
                                                  defer:NO];
    self.window.title = self.windowTitle ?: @"HS-PRX";
    self.window.titleVisibility = NSWindowTitleHidden;
    self.window.titlebarAppearsTransparent = YES;
    self.window.minSize = NSMakeSize(780, 540);
    self.window.delegate = self;
    [self.window center];

    WKWebViewConfiguration *cfg = [[WKWebViewConfiguration alloc] init];
    self.webView = [[WKWebView alloc] initWithFrame:self.window.contentView.bounds configuration:cfg];
    self.webView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    self.webView.navigationDelegate = self;
    [self.window.contentView addSubview:self.webView];

    if (self.initialURL.length > 0) {
        NSURL *u = [NSURL URLWithString:self.initialURL];
        if (u) {
            [self.webView loadRequest:[NSURLRequest requestWithURL:u]];
        }
    }

    self.statusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
    [self updateTrayWithBadge:@"stopped" lines:@"HS-PRX" routeMode:@"bypass_cn" lang:@"zh"];

    if (!self.startMinimized) {
        [self showMainWindow:nil];
    }
}

// Restrict WKWebView navigation strictly to localhost/loopback UI origin.
- (void)webView:(WKWebView *)webView
decidePolicyForNavigationAction:(WKNavigationAction *)navigationAction
decisionHandler:(void (^)(WKNavigationActionPolicy))decisionHandler {
    NSURL *u = navigationAction.request.URL;
    NSString *host = u.host.lowercaseString;
    if ([host isEqualToString:@"127.0.0.1"] || [host isEqualToString:@"localhost"] || [host isEqualToString:@"::1"]) {
        decisionHandler(WKNavigationActionPolicyAllow);
        return;
    }
    decisionHandler(WKNavigationActionPolicyCancel);
}

- (BOOL)windowShouldClose:(NSWindow *)sender {
    if (self.quitting) {
        return YES;
    }
    [self.window orderOut:nil];
    return NO;
}

- (BOOL)applicationShouldHandleReopen:(NSApplication *)sender hasVisibleWindows:(BOOL)flag {
    if (!flag) {
        [self showMainWindow:nil];
    }
    return YES;
}

- (void)showMainWindow:(id)sender {
    if (@available(macOS 14.0, *)) {
        [NSApp activate];
    } else {
        [NSApp activateIgnoringOtherApps:YES];
    }
    [self.window makeKeyAndOrderFront:nil];
}

- (void)applicationWillTerminate:(NSNotification *)notification {
    if (!self.quitting) {
        self.quitting = YES;
        hsPrxDarwinOnQuit();
    }
}

- (void)probeNow:(id)sender {
    hsPrxDarwinProbeNow();
}

- (void)selectRouteMode:(NSMenuItem *)sender {
    NSString *mode = sender.representedObject;
    if (mode.length > 0) {
        hsPrxDarwinSetRoutingMode((char *)[mode UTF8String]);
    }
}

- (void)quitApp:(id)sender {
    if (self.quitting) return;
    self.quitting = YES;
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        hsPrxDarwinOnQuit();
        dispatch_async(dispatch_get_main_queue(), ^{
            [NSApp terminate:nil];
        });
    });
}

- (void)updateTrayWithBadge:(NSString *)badge lines:(NSString *)lines routeMode:(NSString *)mode lang:(NSString *)lang {
    if (!self.statusItem) return;
    BOOL en = [lang isEqualToString:@"en"];

    NSString *dot = @"○";
    if ([badge isEqualToString:@"ok"]) {
        dot = @"●";
    } else if ([badge isEqualToString:@"down"]) {
        dot = @"▲";
    }
    self.statusItem.button.title = [NSString stringWithFormat:@"%@ PRX", dot];

    NSMenu *menu = [[NSMenu alloc] init];
    NSArray<NSString *> *rows = [lines componentsSeparatedByString:@"\n"];
    for (NSString *row in rows) {
        if (row.length == 0) continue;
        NSMenuItem *info = [[NSMenuItem alloc] initWithTitle:row action:nil keyEquivalent:@""];
        info.enabled = NO;
        [menu addItem:info];
    }

    [menu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *openItem = [[NSMenuItem alloc] initWithTitle:(en ? @"Open HS-PRX" : @"打开 HS-PRX")
                                                      action:@selector(showMainWindow:)
                                               keyEquivalent:@""];
    openItem.target = self;
    [menu addItem:openItem];

    NSMenuItem *probeItem = [[NSMenuItem alloc] initWithTitle:(en ? @"Probe Nodes Now" : @"立即检测节点")
                                                       action:@selector(probeNow:)
                                                keyEquivalent:@""];
    probeItem.target = self;
    [menu addItem:probeItem];

    NSMenuItem *routeRoot = [[NSMenuItem alloc] initWithTitle:(en ? @"Routing Mode" : @"路由模式")
                                                       action:nil
                                                keyEquivalent:@""];
    NSMenu *routeSub = [[NSMenu alloc] init];
    NSArray<NSArray<NSString *> *> *modes = @[
        @[@"bypass_cn", en ? @"Bypass CN" : @"绕过中国大陆"],
        @[@"whitelist", en ? @"Whitelist" : @"白名单"],
        @[@"blacklist", en ? @"Blacklist" : @"黑名单"],
    ];
    for (NSArray<NSString *> *entry in modes) {
        NSMenuItem *mi = [[NSMenuItem alloc] initWithTitle:entry[1]
                                                    action:@selector(selectRouteMode:)
                                             keyEquivalent:@""];
        mi.target = self;
        mi.representedObject = entry[0];
        if ([mode isEqualToString:entry[0]]) {
            mi.state = NSControlStateValueOn;
        }
        [routeSub addItem:mi];
    }
    routeRoot.submenu = routeSub;
    [menu addItem:routeRoot];

    [menu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *quitItem = [[NSMenuItem alloc] initWithTitle:(en ? @"Quit HS-PRX" : @"退出 HS-PRX")
                                                      action:@selector(quitApp:)
                                               keyEquivalent:@"q"];
    quitItem.target = self;
    [menu addItem:quitItem];

    self.statusItem.menu = menu;
}

- (void)showCriticalTitle:(NSString *)title message:(NSString *)message {
    if (self.alertOpen) return;
    self.alertOpen = YES;
    if (@available(macOS 14.0, *)) {
        [NSApp activate];
    } else {
        [NSApp activateIgnoringOtherApps:YES];
    }
    NSAlert *alert = [[NSAlert alloc] init];
    alert.alertStyle = NSAlertStyleCritical;
    alert.messageText = title ?: @"HS-PRX Alert";
    alert.informativeText = message ?: @"";
    [alert addButtonWithTitle:@"OK"];
    [alert runModal];
    self.alertOpen = NO;
}

@end

int hs_prx_darwin_is_main_thread(void) {
    return [NSThread isMainThread] ? 1 : 0;
}

int hs_prx_darwin_run(const char *url, const char *title, int minimized) {
    if (![NSThread isMainThread]) {
        return -1;
    }
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:NSApplicationActivationPolicyRegular];
        gDelegate = [[HSPrxAppDelegate alloc] init];
        gDelegate.initialURL = url ? [NSString stringWithUTF8String:url] : @"";
        gDelegate.windowTitle = title ? [NSString stringWithUTF8String:title] : @"HS-PRX";
        gDelegate.startMinimized = (minimized != 0);
        [NSApp setDelegate:gDelegate];
        [NSApp run];
    }
    return 0;
}

void hs_prx_darwin_update_tray(const char *badge, const char *lines, const char *routeMode, const char *lang) {
    @autoreleasepool {
        NSString *sBadge = badge ? [NSString stringWithUTF8String:badge] : @"stopped";
        NSString *sLines = lines ? [NSString stringWithUTF8String:lines] : @"HS-PRX";
        NSString *sMode = routeMode ? [NSString stringWithUTF8String:routeMode] : @"bypass_cn";
        NSString *sLang = lang ? [NSString stringWithUTF8String:lang] : @"zh";
        dispatch_async(dispatch_get_main_queue(), ^{
            if (gDelegate) {
                [gDelegate updateTrayWithBadge:sBadge lines:sLines routeMode:sMode lang:sLang];
            }
        });
    }
}

void hs_prx_darwin_show_critical(const char *title, const char *message) {
    @autoreleasepool {
        NSString *sTitle = title ? [NSString stringWithUTF8String:title] : @"HS-PRX";
        NSString *sMsg = message ? [NSString stringWithUTF8String:message] : @"";
        dispatch_async(dispatch_get_main_queue(), ^{
            if (gDelegate) {
                [gDelegate showCriticalTitle:sTitle message:sMsg];
            }
        });
    }
}

void hs_prx_darwin_quit(void) {
    @autoreleasepool {
        dispatch_async(dispatch_get_main_queue(), ^{
            if (gDelegate) {
                [gDelegate quitApp:nil];
            } else {
                [NSApp terminate:nil];
            }
        });
    }
}
