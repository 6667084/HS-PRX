//go:build darwin && desktop

#import <Cocoa/Cocoa.h>
#import <UserNotifications/UserNotifications.h>
#import <WebKit/WebKit.h>
#include <stdatomic.h>

extern void hsPrxDarwinSetRoutingMode(char *mode);
extern void hsPrxDarwinProbeNow(void);
extern void hsPrxDarwinUpdateDesktop(int popoverMode, int hideDockIcon, int hideMenuBarIcon);
extern void hsPrxDarwinOnNotifyPermChanged(void);
extern void hsPrxDarwinOnQuit(void);

// Notification authorization status shared with Go:
// -1 = unsupported (non-.app bare binary)
//  0 = not_determined
//  1 = denied
//  2 = authorized (or provisional)
static _Atomic int gNotifyAuthStatus = -1;

static BOOL hsPrxCanUseUserNotifications(void) {
    NSBundle *bundle = [NSBundle mainBundle];
    if (!bundle) return NO;
    NSString *bid = bundle.bundleIdentifier;
    NSString *path = bundle.bundlePath.lowercaseString;
    if (bid.length == 0) return NO;
    if (![path hasSuffix:@".app"]) return NO;
    return YES;
}

static int hsPrxMapAuthStatus(UNAuthorizationStatus st) {
    switch (st) {
        case UNAuthorizationStatusAuthorized:
            return 2;
        case UNAuthorizationStatusProvisional:
            return 2;
        case UNAuthorizationStatusDenied:
            return 1;
        case UNAuthorizationStatusNotDetermined:
        default:
            return 0;
    }
}

static void hsPrxRefreshNotificationStatusAsync(BOOL notifyGoOnChange) {
    if (!hsPrxCanUseUserNotifications()) {
        atomic_store(&gNotifyAuthStatus, -1);
        return;
    }
    @try {
        UNUserNotificationCenter *center = [UNUserNotificationCenter currentNotificationCenter];
        [center getNotificationSettingsWithCompletionHandler:^(UNNotificationSettings *settings) {
            int mapped = hsPrxMapAuthStatus(settings.authorizationStatus);
            int prev = atomic_exchange(&gNotifyAuthStatus, mapped);
            if (notifyGoOnChange && prev != mapped) {
                hsPrxDarwinOnNotifyPermChanged();
            }
        }];
    } @catch (NSException *ex) {
        atomic_store(&gNotifyAuthStatus, -1);
    }
}

@interface HSPrxAppDelegate : NSObject <NSApplicationDelegate, NSWindowDelegate, NSPopoverDelegate, WKNavigationDelegate, UNUserNotificationCenterDelegate>
@property (strong, nonatomic) NSWindow *window;
@property (strong, nonatomic) NSPopover *popover;
@property (strong, nonatomic) NSViewController *popoverVC;
@property (strong, nonatomic) WKWebView *webView;
@property (strong, nonatomic) NSStatusItem *statusItem;
@property (strong, nonatomic) id globalMouseMonitor;
@property (strong, nonatomic) id localKeyMonitor;

@property (copy, nonatomic) NSString *initialURL;
@property (copy, nonatomic) NSString *windowTitle;
@property (copy, nonatomic) NSString *trayBadge;
@property (copy, nonatomic) NSString *trayLines;
@property (copy, nonatomic) NSString *trayRouteMode;

@property (assign, nonatomic) BOOL startMinimized;
@property (assign, nonatomic) BOOL popoverMode;
@property (assign, nonatomic) BOOL hideDockIcon;
@property (assign, nonatomic) BOOL hideMenuBarIcon;
@property (assign, nonatomic) BOOL quitting;
@property (assign, nonatomic) BOOL alertOpen;

- (void)showMainUI:(id)sender;
- (void)toggleMainUI:(id)sender;
- (void)showPopover;
- (void)closePopover;
- (void)showStandaloneWindow:(id)sender;
- (void)updateTrayWithBadge:(NSString *)badge
                      lines:(NSString *)lines
                  routeMode:(NSString *)mode
                popoverMode:(BOOL)popoverMode
               hideDockIcon:(BOOL)hideDockIcon
            hideMenuBarIcon:(BOOL)hideMenuBarIcon;
- (void)showCriticalTitle:(NSString *)title message:(NSString *)message;
@end

static HSPrxAppDelegate *gDelegate = nil;

static NSImage *hsPrxCreateStatusBarImage(NSString *badge) {
    BOOL isDown = [badge isEqualToString:@"down"];
    BOOL isStopped = [badge isEqualToString:@"stopped"];
    NSSize size = NSMakeSize(18, 18);

    NSImage *img = [NSImage imageWithSize:size flipped:NO drawingHandler:^BOOL(NSRect dstRect) {
        NSColor *inkColor = isDown ? [NSColor labelColor] : [NSColor blackColor];
        if (isStopped) {
            inkColor = [[NSColor blackColor] colorWithAlphaComponent:0.55];
        }

        // Crisp rounded square outline frame (Magpie-inspired minimalist monochrome mark)
        NSRect outer = NSMakeRect(1.5, 1.5, 15.0, 15.0);
        NSBezierPath *frame = [NSBezierPath bezierPathWithRoundedRect:outer xRadius:4.0 yRadius:4.0];
        frame.lineWidth = 1.5;
        [inkColor setStroke];
        [frame stroke];

        // Forward routing chevron mark inside the frame
        NSBezierPath *chevron = [NSBezierPath bezierPath];
        [chevron moveToPoint:NSMakePoint(5.2, 5.4)];
        [chevron lineToPoint:NSMakePoint(8.6, 5.4)];
        [chevron lineToPoint:NSMakePoint(10.6, 9.0)];
        [chevron lineToPoint:NSMakePoint(8.6, 12.6)];
        [chevron lineToPoint:NSMakePoint(5.2, 12.6)];
        [chevron lineToPoint:NSMakePoint(7.2, 9.0)];
        [chevron closePath];
        [inkColor setFill];
        [chevron fill];

        // Right node status dot
        NSRect dotRect = NSMakeRect(11.3, 7.2, 3.6, 3.6);
        NSBezierPath *dot = [NSBezierPath bezierPathWithOvalInRect:dotRect];
        if (isDown) {
            [[NSColor systemRedColor] setFill];
            [dot fill];
        } else if (isStopped) {
            dot.lineWidth = 1.2;
            [inkColor setStroke];
            [dot stroke];
        } else {
            [inkColor setFill];
            [dot fill];
        }
        return YES;
    }];

    // Template images automatically adapt to light/dark macOS menu bar & translucent wallpapers.
    img.template = !isDown;
    return img;
}

@implementation HSPrxAppDelegate

- (void)setupMainMenu {
    NSMenu *menubar = [[NSMenu alloc] init];
    NSMenuItem *appMenuItem = [[NSMenuItem alloc] init];
    [menubar addItem:appMenuItem];

    NSMenu *appMenu = [[NSMenu alloc] initWithTitle:@"HS-PRX"];
    NSMenuItem *quitMenuItem = [[NSMenuItem alloc] initWithTitle:@"退出 HS-PRX"
                                                          action:@selector(quitApp:)
                                                   keyEquivalent:@"q"];
    quitMenuItem.target = self;
    [appMenu addItem:quitMenuItem];
    [appMenuItem setSubmenu:appMenu];

    // Standard Edit menu so Cmd+C / Cmd+V / Cmd+A / Cmd+Z work inside WKWebView (including inside NSPopover!).
    NSMenuItem *editMenuItem = [[NSMenuItem alloc] init];
    [menubar addItem:editMenuItem];
    NSMenu *editMenu = [[NSMenu alloc] initWithTitle:@"编辑"];
    [editMenu addItemWithTitle:@"撤销" action:@selector(undo:) keyEquivalent:@"z"];
    [editMenu addItemWithTitle:@"重做" action:@selector(redo:) keyEquivalent:@"Z"];
    [editMenu addItem:[NSMenuItem separatorItem]];
    [editMenu addItemWithTitle:@"剪切" action:@selector(cut:) keyEquivalent:@"x"];
    [editMenu addItemWithTitle:@"拷贝" action:@selector(copy:) keyEquivalent:@"c"];
    [editMenu addItemWithTitle:@"粘贴" action:@selector(paste:) keyEquivalent:@"v"];
    [editMenu addItemWithTitle:@"全选" action:@selector(selectAll:) keyEquivalent:@"a"];
    [editMenuItem setSubmenu:editMenu];

    NSMenuItem *winMenuItem = [[NSMenuItem alloc] init];
    [menubar addItem:winMenuItem];
    NSMenu *winMenu = [[NSMenu alloc] initWithTitle:@"窗口"];
    [winMenu addItemWithTitle:@"关闭" action:@selector(closeCurrentUI:) keyEquivalent:@"w"];
    [winMenuItem setSubmenu:winMenu];

    [NSApp setMainMenu:menubar];
}

- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    [self setupMainMenu];
    [self setupUserNotifications];

    self.trayBadge = @"stopped";
    self.trayLines = @"HS-PRX · 启动中";
    self.trayRouteMode = @"bypass_cn";

    // Create standalone resizable window (used when detached from menu bar or when menu bar icon is hidden).
    NSRect frame = NSMakeRect(0, 0, 1020, 700);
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
    self.window.collectionBehavior = NSWindowCollectionBehaviorMoveToActiveSpace;
    self.window.delegate = self;
    [self.window center];

    // Create anchored Magpie-style menu bar Popover.
    self.popoverVC = [[NSViewController alloc] init];
    self.popoverVC.view = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, 880, 640)];
    self.popoverVC.view.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;

    self.popover = [[NSPopover alloc] init];
    self.popover.contentViewController = self.popoverVC;
    self.popover.contentSize = NSMakeSize(880, 640);
    // ApplicationDefined + outside-click monitor avoids macOS WKWebView <select> dismiss bugs and keeps popover stable during dialogs.
    self.popover.behavior = NSPopoverBehaviorApplicationDefined;
    self.popover.animates = YES;
    self.popover.delegate = self;

    // Single shared WKWebView seamlessly reparented between NSPopover and standalone NSWindow.
    WKWebViewConfiguration *cfg = [[WKWebViewConfiguration alloc] init];
    self.webView = [[WKWebView alloc] initWithFrame:self.popoverVC.view.bounds configuration:cfg];
    self.webView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
    self.webView.navigationDelegate = self;
    if (self.popoverMode && !self.hideMenuBarIcon) {
        [self.popoverVC.view addSubview:self.webView];
    } else {
        self.webView.frame = self.window.contentView.bounds;
        [self.window.contentView addSubview:self.webView];
    }

    if (self.initialURL.length > 0) {
        NSURL *u = [NSURL URLWithString:self.initialURL];
        if (u) {
            [self.webView loadRequest:[NSURLRequest requestWithURL:u]];
        }
    }

    // Create compact macOS menu bar icon (left-click toggles full UI popover, right-click opens Chinese quick menu).
    self.statusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
    if (self.statusItem.button) {
        self.statusItem.button.image = hsPrxCreateStatusBarImage(@"stopped");
        self.statusItem.button.imagePosition = NSImageOnly;
        self.statusItem.button.title = @"";
        self.statusItem.button.toolTip = @"HS-PRX（点击展开界面，右键打开快捷菜单）";
        self.statusItem.button.target = self;
        self.statusItem.button.action = @selector(onStatusItemClick:);
        [self.statusItem.button sendActionOn:(NSEventMaskLeftMouseUp | NSEventMaskRightMouseUp)];
    }
    self.statusItem.visible = !self.hideMenuBarIcon;

    [[NSNotificationCenter defaultCenter] addObserver:self
                                             selector:@selector(applicationDidResignActive:)
                                                 name:NSApplicationDidResignActiveNotification
                                               object:nil];

    if (!self.startMinimized) {
        if (self.popoverMode && !self.hideMenuBarIcon) {
            // Brief delay allows macOS to finish laying out the menu bar status item button frame.
            dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(180 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
                if (!self.quitting) {
                    [self showMainUI:nil];
                }
            });
        } else {
            [self showStandaloneWindow:nil];
        }
    }
}

- (void)dealloc {
    [self removePopoverMonitors];
    [[NSNotificationCenter defaultCenter] removeObserver:self];
}

- (void)activateApp {
    if (@available(macOS 14.0, *)) {
        [NSApp activate];
    } else {
        [NSApp activateIgnoringOtherApps:YES];
    }
}

- (void)installPopoverMonitors {
    [self removePopoverMonitors];
    __weak HSPrxAppDelegate *weakSelf = self;
    self.globalMouseMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:(NSEventMaskLeftMouseDown | NSEventMaskRightMouseDown)
                                                                     handler:^(NSEvent *event) {
        HSPrxAppDelegate *strongSelf = weakSelf;
        if (!strongSelf || strongSelf.alertOpen) return;
        if (strongSelf.popover.isShown) {
            [strongSelf closePopover];
        }
    }];
    self.localKeyMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskKeyDown
                                                                 handler:^NSEvent *(NSEvent *event) {
        HSPrxAppDelegate *strongSelf = weakSelf;
        if (strongSelf && !strongSelf.alertOpen && strongSelf.popover.isShown) {
            // Cmd+W closes popover cleanly.
            if ((event.modifierFlags & NSEventModifierFlagCommand) &&
                [[event.charactersIgnoringModifiers lowercaseString] isEqualToString:@"w"]) {
                [strongSelf closePopover];
                return nil;
            }
        }
        return event;
    }];
}

- (void)removePopoverMonitors {
    if (self.globalMouseMonitor) {
        [NSEvent removeMonitor:self.globalMouseMonitor];
        self.globalMouseMonitor = nil;
    }
    if (self.localKeyMonitor) {
        [NSEvent removeMonitor:self.localKeyMonitor];
        self.localKeyMonitor = nil;
    }
}

- (void)applicationDidResignActive:(NSNotification *)notification {
    if (!self.alertOpen && self.popover.isShown) {
        [self closePopover];
    }
}

- (void)popoverDidClose:(NSNotification *)notification {
    [self removePopoverMonitors];
}

- (void)attachWebViewToView:(NSView *)container {
    if (!container || !self.webView) return;
    if (self.webView.superview != container) {
        [self.webView removeFromSuperview];
        self.webView.frame = container.bounds;
        self.webView.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
        [container addSubview:self.webView];
    } else {
        self.webView.frame = container.bounds;
    }
}

- (NSSize)computePopoverSize {
    NSScreen *scr = self.statusItem.button.window.screen ?: [NSScreen mainScreen];
    CGFloat maxW = 880.0;
    CGFloat maxH = 650.0;
    if (scr) {
        NSRect vis = scr.visibleFrame;
        if (vis.size.width > 320.0) {
            maxW = MIN(maxW, vis.size.width - 24.0);
        }
        if (vis.size.height > 320.0) {
            maxH = MIN(maxH, vis.size.height - 28.0);
        }
    }
    return NSMakeSize(MAX(maxW, 420.0), MAX(maxH, 420.0));
}

- (void)showPopover {
    if (self.hideMenuBarIcon || !self.statusItem || !self.statusItem.visible || !self.statusItem.button || !self.statusItem.button.window) {
        [self showStandaloneWindow:nil];
        return;
    }
    if (self.window.isVisible) {
        [self.window orderOut:nil];
    }
    NSSize sz = [self computePopoverSize];
    self.popover.contentSize = sz;
    self.popoverVC.view.frame = NSMakeRect(0, 0, sz.width, sz.height);
    [self attachWebViewToView:self.popoverVC.view];

    [self activateApp];
    if (!self.popover.isShown) {
        [self.popover showRelativeToRect:self.statusItem.button.bounds
                                  ofView:self.statusItem.button
                           preferredEdge:NSRectEdgeMinY];
    }
    NSWindow *popWin = self.popoverVC.view.window;
    if (popWin) {
        [popWin makeKeyAndOrderFront:nil];
    }
    [self installPopoverMonitors];
}

- (void)closePopover {
    if (self.popover.isShown) {
        [self.popover performClose:nil];
    }
    [self removePopoverMonitors];
}

- (void)showStandaloneWindow:(id)sender {
    [self closePopover];
    [self attachWebViewToView:self.window.contentView];
    [self activateApp];
    [self.window makeKeyAndOrderFront:nil];
}

- (void)showMainUI:(id)sender {
    if (self.popoverMode && !self.hideMenuBarIcon && self.statusItem.visible && self.statusItem.button.window != nil) {
        [self showPopover];
    } else {
        [self showStandaloneWindow:sender];
    }
}

- (void)toggleMainUI:(id)sender {
    if (self.popoverMode && !self.hideMenuBarIcon && self.statusItem.visible && self.statusItem.button.window != nil) {
        if (self.popover.isShown) {
            [self closePopover];
        } else {
            [self showPopover];
        }
        return;
    }
    if (self.window.isVisible && self.window.isKeyWindow) {
        [self.window orderOut:nil];
    } else {
        [self showStandaloneWindow:sender];
    }
}

- (void)closeCurrentUI:(id)sender {
    if (self.popover.isShown) {
        [self closePopover];
    } else if (self.window.isVisible) {
        [self.window orderOut:nil];
    }
}

- (void)onStatusItemClick:(id)sender {
    NSEvent *event = [NSApp currentEvent];
    BOOL isRightClick = (event.type == NSEventTypeRightMouseUp) ||
                        ((event.modifierFlags & NSEventModifierFlagControl) != 0);
    if (isRightClick) {
        [self showContextMenu];
        return;
    }
    [self toggleMainUI:sender];
}

- (void)showContextMenu {
    if (!self.statusItem.button) return;
    NSMenu *menu = [[NSMenu alloc] init];

    NSArray<NSString *> *rows = [self.trayLines componentsSeparatedByString:@"\n"];
    for (NSString *row in rows) {
        if (row.length == 0) continue;
        NSMenuItem *info = [[NSMenuItem alloc] initWithTitle:row action:nil keyEquivalent:@""];
        info.enabled = NO;
        [menu addItem:info];
    }

    [menu addItem:[NSMenuItem separatorItem]];

    BOOL uiVisible = self.popover.isShown || self.window.isVisible;
    NSMenuItem *toggleItem = [[NSMenuItem alloc] initWithTitle:(uiVisible ? @"收起主界面" : @"展开主界面")
                                                        action:@selector(toggleMainUI:)
                                                 keyEquivalent:@""];
    toggleItem.target = self;
    [menu addItem:toggleItem];

    NSMenuItem *modeSwitchItem = [[NSMenuItem alloc] initWithTitle:(self.popoverMode ? @"切换为独立窗口" : @"吸附到顶部菜单栏")
                                                            action:@selector(togglePopoverModeFromMenu:)
                                                     keyEquivalent:@""];
    modeSwitchItem.target = self;
    [menu addItem:modeSwitchItem];

    NSMenuItem *probeItem = [[NSMenuItem alloc] initWithTitle:@"立即检测节点（真实延迟 + TCP）"
                                                       action:@selector(probeNow:)
                                                keyEquivalent:@""];
    probeItem.target = self;
    [menu addItem:probeItem];

    NSMenuItem *routeRoot = [[NSMenuItem alloc] initWithTitle:@"分流模式"
                                                       action:nil
                                                keyEquivalent:@""];
    NSMenu *routeSub = [[NSMenu alloc] init];
    NSArray<NSArray<NSString *> *> *modes = @[
        @[@"bypass_cn", @"绕过中国大陆"],
        @[@"whitelist", @"白名单模式"],
        @[@"blacklist", @"黑名单模式"],
    ];
    for (NSArray<NSString *> *entry in modes) {
        NSMenuItem *mi = [[NSMenuItem alloc] initWithTitle:entry[1]
                                                    action:@selector(selectRouteMode:)
                                             keyEquivalent:@""];
        mi.target = self;
        mi.representedObject = entry[0];
        if ([self.trayRouteMode isEqualToString:entry[0]]) {
            mi.state = NSControlStateValueOn;
        }
        [routeSub addItem:mi];
    }
    routeRoot.submenu = routeSub;
    [menu addItem:routeRoot];

    [menu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *dockItem = [[NSMenuItem alloc] initWithTitle:@"隐藏程序坞图标"
                                                      action:@selector(toggleHideDockFromMenu:)
                                               keyEquivalent:@""];
    dockItem.target = self;
    dockItem.state = self.hideDockIcon ? NSControlStateValueOn : NSControlStateValueOff;
    [menu addItem:dockItem];

    NSMenuItem *hideTrayItem = [[NSMenuItem alloc] initWithTitle:@"隐藏顶部菜单栏图标（切回独立窗口）"
                                                          action:@selector(hideMenuBarFromMenu:)
                                                   keyEquivalent:@""];
    hideTrayItem.target = self;
    [menu addItem:hideTrayItem];

    [menu addItem:[NSMenuItem separatorItem]];

    NSMenuItem *quitItem = [[NSMenuItem alloc] initWithTitle:@"退出 HS-PRX"
                                                      action:@selector(quitApp:)
                                               keyEquivalent:@"q"];
    quitItem.target = self;
    [menu addItem:quitItem];

    [menu popUpMenuPositioningItem:nil
                        atLocation:NSMakePoint(0, self.statusItem.button.bounds.size.height + 4)
                            inView:self.statusItem.button];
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
    if (!flag && !self.popover.isShown) {
        [self showMainUI:nil];
    }
    return YES;
}

- (void)applicationWillTerminate:(NSNotification *)notification {
    if (!self.quitting) {
        self.quitting = YES;
        [self removePopoverMonitors];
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

- (void)togglePopoverModeFromMenu:(id)sender {
    BOOL nextPopover = !self.popoverMode;
    hsPrxDarwinUpdateDesktop(nextPopover ? 1 : 0, self.hideDockIcon ? 1 : 0, 0);
}

- (void)toggleHideDockFromMenu:(id)sender {
    BOOL nextHideDock = !self.hideDockIcon;
    hsPrxDarwinUpdateDesktop(self.popoverMode ? 1 : 0, nextHideDock ? 1 : 0, self.hideMenuBarIcon ? 1 : 0);
}

- (void)hideMenuBarFromMenu:(id)sender {
    // Safety invariant: hiding menu bar icon automatically restores Dock icon & standalone window.
    hsPrxDarwinUpdateDesktop(0, 0, 1);
}

- (void)quitApp:(id)sender {
    if (self.quitting) return;
    self.quitting = YES;
    if (self.alertOpen) {
        [NSApp abortModal];
    }
    [self removePopoverMonitors];
    [self closePopover];
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        hsPrxDarwinOnQuit();
        CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopCommonModes, ^{
            [NSApp terminate:nil];
        });
        CFRunLoopWakeUp(CFRunLoopGetMain());
    });
}

- (void)updateTrayWithBadge:(NSString *)badge
                      lines:(NSString *)lines
                  routeMode:(NSString *)mode
                popoverMode:(BOOL)popoverMode
               hideDockIcon:(BOOL)hideDockIcon
            hideMenuBarIcon:(BOOL)hideMenuBarIcon {
    // Enforce safety invariant locally as well.
    if (hideMenuBarIcon) {
        hideDockIcon = NO;
        popoverMode = NO;
    }

    self.trayBadge = badge ?: @"stopped";
    self.trayLines = lines ?: @"HS-PRX";
    self.trayRouteMode = mode ?: @"bypass_cn";

    if (self.statusItem && self.statusItem.button) {
        self.statusItem.button.image = hsPrxCreateStatusBarImage(self.trayBadge);
        self.statusItem.button.title = @"";
        self.statusItem.button.toolTip = [NSString stringWithFormat:@"%@\n点击展开界面 · 右键打开快捷菜单", self.trayLines];
    }

    BOOL wasPopoverOpen = self.popover.isShown;
    BOOL wasWindowOpen = self.window.isVisible;
    BOOL wasVisible = wasPopoverOpen || wasWindowOpen;

    BOOL prevPopover = self.popoverMode;
    BOOL prevHideDock = self.hideDockIcon;
    BOOL prevHideMenuBar = self.hideMenuBarIcon;

    self.popoverMode = popoverMode;
    self.hideDockIcon = hideDockIcon;
    self.hideMenuBarIcon = hideMenuBarIcon;

    if (self.statusItem) {
        self.statusItem.visible = !hideMenuBarIcon;
    }

    if (prevHideDock != hideDockIcon) {
        [NSApp setActivationPolicy:(hideDockIcon ? NSApplicationActivationPolicyAccessory : NSApplicationActivationPolicyRegular)];
        if (wasVisible) {
            [self activateApp];
        }
    }

    if (prevPopover != popoverMode || prevHideMenuBar != hideMenuBarIcon) {
        if (hideMenuBarIcon) {
            [self showStandaloneWindow:nil];
        } else if (wasVisible) {
            if (popoverMode) {
                dispatch_async(dispatch_get_main_queue(), ^{
                    [self showPopover];
                });
            } else {
                [self showStandaloneWindow:nil];
            }
        }
    }
}

- (void)showCriticalTitle:(NSString *)title message:(NSString *)message {
    if (self.alertOpen || self.quitting) return;
    self.alertOpen = YES;
    [self activateApp];
    NSAlert *alert = [[NSAlert alloc] init];
    alert.alertStyle = NSAlertStyleCritical;
    alert.messageText = title ?: @"HS-PRX 严重告警";
    alert.informativeText = message ?: @"";
    [alert addButtonWithTitle:@"确定"];
    [alert runModal];
    self.alertOpen = NO;
}

- (void)setupUserNotifications {
    if (!hsPrxCanUseUserNotifications()) {
        atomic_store(&gNotifyAuthStatus, -1);
        return;
    }
    @try {
        UNUserNotificationCenter *center = [UNUserNotificationCenter currentNotificationCenter];
        center.delegate = self;
        [center getNotificationSettingsWithCompletionHandler:^(UNNotificationSettings *settings) {
            int mapped = hsPrxMapAuthStatus(settings.authorizationStatus);
            atomic_store(&gNotifyAuthStatus, mapped);
            if (settings.authorizationStatus == UNAuthorizationStatusNotDetermined) {
                UNAuthorizationOptions opts = UNAuthorizationOptionAlert | UNAuthorizationOptionSound | UNAuthorizationOptionBadge;
                [center requestAuthorizationWithOptions:opts completionHandler:^(BOOL granted, NSError * _Nullable error) {
                    if (granted) {
                        atomic_store(&gNotifyAuthStatus, 2);
                    }
                    hsPrxRefreshNotificationStatusAsync(YES);
                    hsPrxDarwinOnNotifyPermChanged();
                }];
            } else {
                hsPrxDarwinOnNotifyPermChanged();
            }
        }];
    } @catch (NSException *ex) {
        atomic_store(&gNotifyAuthStatus, -1);
    }
}

- (void)userNotificationCenter:(UNUserNotificationCenter *)center
       willPresentNotification:(UNNotification *)notification
         withCompletionHandler:(void (^)(UNNotificationPresentationOptions options))completionHandler {
    UNNotificationPresentationOptions opts = UNNotificationPresentationOptionSound;
    if (@available(macOS 11.0, *)) {
        opts |= (UNNotificationPresentationOptionBanner | UNNotificationPresentationOptionList);
    } else {
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
        opts |= UNNotificationPresentationOptionAlert;
#pragma clang diagnostic pop
    }
    completionHandler(opts);
}

- (void)userNotificationCenter:(UNUserNotificationCenter *)center
didReceiveNotificationResponse:(UNNotificationResponse *)response
         withCompletionHandler:(void (^)(void))completionHandler {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!self.quitting) {
            [self showMainUI:nil];
        }
    });
    completionHandler();
}

@end

int hs_prx_darwin_is_main_thread(void) {
    return [NSThread isMainThread] ? 1 : 0;
}

int hs_prx_darwin_run(const char *url, const char *title, int minimized, int popoverMode, int hideDockIcon, int hideMenuBarIcon) {
    if (![NSThread isMainThread]) {
        return -1;
    }
    if (hideMenuBarIcon != 0) {
        hideDockIcon = 0;
        popoverMode = 0;
    }
    @autoreleasepool {
        [NSApplication sharedApplication];
        [NSApp setActivationPolicy:(hideDockIcon != 0 ? NSApplicationActivationPolicyAccessory : NSApplicationActivationPolicyRegular)];
        gDelegate = [[HSPrxAppDelegate alloc] init];
        gDelegate.initialURL = url ? [NSString stringWithUTF8String:url] : @"";
        gDelegate.windowTitle = title ? [NSString stringWithUTF8String:title] : @"HS-PRX";
        gDelegate.startMinimized = (minimized != 0);
        gDelegate.popoverMode = (popoverMode != 0);
        gDelegate.hideDockIcon = (hideDockIcon != 0);
        gDelegate.hideMenuBarIcon = (hideMenuBarIcon != 0);
        [NSApp setDelegate:gDelegate];
        [NSApp run];
    }
    return 0;
}

void hs_prx_darwin_update_tray(const char *badge, const char *lines, const char *routeMode, int popoverMode, int hideDockIcon, int hideMenuBarIcon) {
    @autoreleasepool {
        NSString *sBadge = badge ? [NSString stringWithUTF8String:badge] : @"stopped";
        NSString *sLines = lines ? [NSString stringWithUTF8String:lines] : @"HS-PRX";
        NSString *sMode = routeMode ? [NSString stringWithUTF8String:routeMode] : @"bypass_cn";
        CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopCommonModes, ^{
            if (gDelegate && !gDelegate.quitting) {
                [gDelegate updateTrayWithBadge:sBadge
                                         lines:sLines
                                     routeMode:sMode
                                   popoverMode:(popoverMode != 0)
                                  hideDockIcon:(hideDockIcon != 0)
                               hideMenuBarIcon:(hideMenuBarIcon != 0)];
            }
        });
        CFRunLoopWakeUp(CFRunLoopGetMain());
    }
}

void hs_prx_darwin_show_critical(const char *title, const char *message) {
    @autoreleasepool {
        NSString *sTitle = title ? [NSString stringWithUTF8String:title] : @"HS-PRX 严重告警";
        NSString *sMsg = message ? [NSString stringWithUTF8String:message] : @"";
        dispatch_async(dispatch_get_main_queue(), ^{
            if (gDelegate && !gDelegate.quitting) {
                [gDelegate showCriticalTitle:sTitle message:sMsg];
            }
        });
    }
}

int hs_prx_darwin_send_notification(const char *title, const char *message, int urgent) {
    if (!hsPrxCanUseUserNotifications()) {
        return 0;
    }
    @autoreleasepool {
        NSString *sTitle = title ? [NSString stringWithUTF8String:title] : @"HS-PRX";
        NSString *sMsg = message ? [NSString stringWithUTF8String:message] : @"";
        BOOL isUrgent = (urgent != 0);
        @try {
            UNUserNotificationCenter *center = [UNUserNotificationCenter currentNotificationCenter];
            void (^deliver)(void) = ^{
                UNMutableNotificationContent *content = [[UNMutableNotificationContent alloc] init];
                content.title = sTitle;
                content.body = sMsg;
                content.sound = [UNNotificationSound defaultSound];
                if (isUrgent) {
                    if (@available(macOS 12.0, *)) {
                        content.interruptionLevel = UNNotificationInterruptionLevelTimeSensitive;
                    }
                }
                NSString *reqID = [[NSUUID UUID] UUIDString];
                UNNotificationRequest *req = [UNNotificationRequest requestWithIdentifier:reqID
                                                                                  content:content
                                                                                  trigger:nil];
                [center addNotificationRequest:req withCompletionHandler:^(NSError * _Nullable error) {}];
            };

            [center getNotificationSettingsWithCompletionHandler:^(UNNotificationSettings *settings) {
                int mapped = hsPrxMapAuthStatus(settings.authorizationStatus);
                int prev = atomic_exchange(&gNotifyAuthStatus, mapped);
                if (prev != mapped) {
                    hsPrxDarwinOnNotifyPermChanged();
                }
                if (settings.authorizationStatus == UNAuthorizationStatusNotDetermined) {
                    UNAuthorizationOptions opts = UNAuthorizationOptionAlert | UNAuthorizationOptionSound | UNAuthorizationOptionBadge;
                    [center requestAuthorizationWithOptions:opts completionHandler:^(BOOL granted, NSError * _Nullable error) {
                        if (granted) {
                            atomic_store(&gNotifyAuthStatus, 2);
                        }
                        hsPrxRefreshNotificationStatusAsync(YES);
                        hsPrxDarwinOnNotifyPermChanged();
                        if (granted) {
                            deliver();
                        }
                    }];
                } else if (settings.authorizationStatus == UNAuthorizationStatusAuthorized ||
                           settings.authorizationStatus == UNAuthorizationStatusProvisional) {
                    deliver();
                }
            }];
            return 1;
        } @catch (NSException *ex) {
            return 0;
        }
    }
}

int hs_prx_darwin_notification_status(int refresh) {
    if (!hsPrxCanUseUserNotifications()) {
        atomic_store(&gNotifyAuthStatus, -1);
        return -1;
    }
    if (!refresh || [NSThread isMainThread]) {
        int cur = atomic_load(&gNotifyAuthStatus);
        hsPrxRefreshNotificationStatusAsync(YES);
        return cur < 0 ? 0 : cur;
    }
    @autoreleasepool {
        @try {
            dispatch_semaphore_t sem = dispatch_semaphore_create(0);
            __block int result = atomic_load(&gNotifyAuthStatus);
            UNUserNotificationCenter *center = [UNUserNotificationCenter currentNotificationCenter];
            [center getNotificationSettingsWithCompletionHandler:^(UNNotificationSettings *settings) {
                result = hsPrxMapAuthStatus(settings.authorizationStatus);
                atomic_store(&gNotifyAuthStatus, result);
                dispatch_semaphore_signal(sem);
            }];
            dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, (int64_t)(1500 * NSEC_PER_MSEC)));
            return result < 0 ? 0 : result;
        } @catch (NSException *ex) {
            return -1;
        }
    }
}

int hs_prx_darwin_request_notification_permission(int openSettingsIfDenied) {
    if (!hsPrxCanUseUserNotifications()) {
        atomic_store(&gNotifyAuthStatus, -1);
        return -1;
    }
    int cur = hs_prx_darwin_notification_status(1);
    if (cur == 2) {
        return 2;
    }
    if (cur == 1) {
        if (openSettingsIfDenied != 0) {
            dispatch_async(dispatch_get_main_queue(), ^{
                NSURL *u = [NSURL URLWithString:@"x-apple.systempreferences:com.apple.Notifications-Settings.extension"];
                if (u) {
                    [[NSWorkspace sharedWorkspace] openURL:u];
                }
            });
        }
        return 1;
    }
    @autoreleasepool {
        @try {
            dispatch_semaphore_t sem = dispatch_semaphore_create(0);
            UNUserNotificationCenter *center = [UNUserNotificationCenter currentNotificationCenter];
            UNAuthorizationOptions opts = UNAuthorizationOptionAlert | UNAuthorizationOptionSound | UNAuthorizationOptionBadge;
            [center requestAuthorizationWithOptions:opts completionHandler:^(BOOL granted, NSError * _Nullable error) {
                if (granted) {
                    atomic_store(&gNotifyAuthStatus, 2);
                }
                hsPrxRefreshNotificationStatusAsync(YES);
                hsPrxDarwinOnNotifyPermChanged();
                dispatch_semaphore_signal(sem);
            }];
            dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, (int64_t)(400 * NSEC_PER_MSEC)));
            int updated = atomic_load(&gNotifyAuthStatus);
            return updated < 0 ? 0 : updated;
        } @catch (NSException *ex) {
            return -1;
        }
    }
}

void hs_prx_darwin_quit(void) {
    @autoreleasepool {
        CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopCommonModes, ^{
            if (gDelegate) {
                [gDelegate quitApp:nil];
            } else {
                [NSApp terminate:nil];
            }
        });
        CFRunLoopWakeUp(CFRunLoopGetMain());
    }
}
