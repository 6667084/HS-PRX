//go:build darwin && desktop

#import <Cocoa/Cocoa.h>
#import <CoreText/CoreText.h>
#import <Network/Network.h>
#import <UserNotifications/UserNotifications.h>
#import <WebKit/WebKit.h>
#include <stdatomic.h>
#include <unistd.h>

extern void hsPrxDarwinSetRoutingMode(char *mode);
extern void hsPrxDarwinToggleCore(int wantRunning);
extern void hsPrxDarwinProbeNow(void);
extern void hsPrxDarwinUpdateDesktop(int popoverMode, int hideDockIcon, int hideMenuBarIcon);
extern void hsPrxDarwinOnNotifyPermChanged(void);
extern void hsPrxDarwinOnSystemSleep(void);
extern void hsPrxDarwinOnSystemWake(void);
extern void hsPrxDarwinOnNetworkPathChanged(int online);
extern void hsPrxDarwinOnQuit(void);
extern void hsPrxDarwinOnRelaunchApp(char *targetKind, char *targetPath, char *version, int serverPID);
extern char *hsPrxDarwinFreshDesktopURL(void);

// Detect whether the host macOS Apple Color Emoji font renders the TW flag emoji in color
// (China mainland macOS devices hide the glyph, rendering blank or monochrome missing boxes).
static BOOL hsPrxSystemSupportsTWFlagEmoji(void) {
    static dispatch_once_t onceToken;
    static BOOL supported = YES;
    dispatch_once(&onceToken, ^{
        const int sz = 20;
        uint8_t pixels[sz * sz * 4];
        memset(pixels, 0, sizeof(pixels));
        CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
        if (!cs) {
            supported = NO;
            return;
        }
        CGContextRef ctx = CGBitmapContextCreate(pixels, sz, sz, 8, sz * 4, cs,
                                                 kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
        CGColorSpaceRelease(cs);
        if (!ctx) {
            supported = NO;
            return;
        }
        NSFont *font = [NSFont fontWithName:@"Apple Color Emoji" size:16.0] ?: [NSFont systemFontOfSize:16.0];
        NSDictionary *attrs = @{ NSFontAttributeName: font };
        NSAttributedString *astr = [[NSAttributedString alloc] initWithString:@"\U0001F1F9\U0001F1FC" attributes:attrs];
        CTLineRef line = CTLineCreateWithAttributedString((__bridge CFAttributedStringRef)astr);
        if (line) {
            CGContextSetTextPosition(ctx, 1.0, 3.0);
            CTLineDraw(line, ctx);
            CFRelease(line);
        }
        CGContextRelease(ctx);

        int coloredPixels = 0;
        for (int i = 0; i < sz * sz; i++) {
            uint8_t r = pixels[i * 4 + 0];
            uint8_t g = pixels[i * 4 + 1];
            uint8_t b = pixels[i * 4 + 2];
            uint8_t a = pixels[i * 4 + 3];
            if (a > 32) {
                int drg = r > g ? r - g : g - r;
                int dgb = g > b ? g - b : b - g;
                int drb = r > b ? r - b : b - r;
                if (drg > 18 || dgb > 18 || drb > 18) {
                    coloredPixels++;
                }
            }
        }
        supported = (coloredPixels >= 12);
    });
    return supported;
}

static NSString *hsPrxSanitizeNativeTrayText(NSString *text) {
    if (text.length == 0) return @"";
    if (!hsPrxSystemSupportsTWFlagEmoji()) {
        return [text stringByReplacingOccurrencesOfString:@"\U0001F1F9\U0001F1FC" withString:@"[TW]"];
    }
    return text;
}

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

@interface HSPrxWeakScriptHandler : NSObject <WKScriptMessageHandler>
@property (weak, nonatomic) id<WKScriptMessageHandler> target;
- (instancetype)initWithTarget:(id<WKScriptMessageHandler>)target;
@end

@implementation HSPrxWeakScriptHandler
- (instancetype)initWithTarget:(id<WKScriptMessageHandler>)target {
    self = [super init];
    if (self) {
        _target = target;
    }
    return self;
}
- (void)userContentController:(WKUserContentController *)userContentController didReceiveScriptMessage:(WKScriptMessage *)message {
    [self.target userContentController:userContentController didReceiveScriptMessage:message];
}
@end

static NSColor *hsPrxThemeBackgroundColor(NSString *themeOverride) {
    NSColor *lightCol = [NSColor colorWithSRGBRed:245.0/255.0 green:245.0/255.0 blue:247.0/255.0 alpha:1.0];
    NSColor *darkCol = [NSColor colorWithSRGBRed:22.0/255.0 green:22.0/255.0 blue:24.0/255.0 alpha:1.0];
    if ([themeOverride isEqualToString:@"dark"]) {
        return darkCol;
    }
    if ([themeOverride isEqualToString:@"light"]) {
        return lightCol;
    }
    if (@available(macOS 10.15, *)) {
        return [NSColor colorWithName:nil dynamicProvider:^NSColor *(NSAppearance *appearance) {
            NSAppearanceName match = [appearance bestMatchFromAppearancesWithNames:@[NSAppearanceNameDarkAqua, NSAppearanceNameAqua]];
            if ([match isEqualToString:NSAppearanceNameDarkAqua]) {
                return darkCol;
            }
            return lightCol;
        }];
    }
    return lightCol;
}

static NSURL *hsPrxBuildURLWithQuery(NSString *baseURL, NSString *key, NSString *val) {
    if (baseURL.length == 0) return nil;
    NSURLComponents *comps = [NSURLComponents componentsWithString:baseURL];
    if (!comps) return [NSURL URLWithString:baseURL];
    NSMutableArray<NSURLQueryItem *> *items = [NSMutableArray array];
    for (NSURLQueryItem *existing in (comps.queryItems ?: @[])) {
        if (![existing.name isEqualToString:key]) {
            [items addObject:existing];
        }
    }
    if (val != nil) {
        [items addObject:[NSURLQueryItem queryItemWithName:key value:val]];
    }
    comps.queryItems = items;
    return comps.URL ?: [NSURL URLWithString:baseURL];
}

static NSString *hsPrxExtractQueryItem(NSURL *u, NSString *name) {
    if (!u || name.length == 0) return @"";
    NSURLComponents *comps = [NSURLComponents componentsWithURL:u resolvingAgainstBaseURL:NO];
    for (NSURLQueryItem *item in comps.queryItems) {
        if ([item.name isEqualToString:name] && item.value.length > 0) {
            return item.value;
        }
    }
    return @"";
}

static NSString *hsPrxSanitizeToken(NSString *raw) {
    if (raw.length == 0) return @"";
    NSCharacterSet *allowed = [NSCharacterSet characterSetWithCharactersInString:@"abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-"];
    if ([[raw stringByTrimmingCharactersInSet:allowed] length] > 0) {
        return @"";
    }
    return raw;
}

static NSURLRequest *hsPrxBuildAuthenticatedRequest(NSURL *url) {
    if (!url) return nil;
    NSMutableURLRequest *req = [NSMutableURLRequest requestWithURL:url
                                                       cachePolicy:NSURLRequestUseProtocolCachePolicy
                                                   timeoutInterval:30.0];
    NSString *dk = hsPrxExtractQueryItem(url, @"dk");
    if (dk.length > 0) {
        [req setValue:dk forHTTPHeaderField:@"X-HS-PRX-Desktop-Key"];
    }
    return req;
}

static void hsPrxPinEdgeToEdge(NSView *child, NSView *parent) {
    if (!child || !parent) return;
    child.translatesAutoresizingMaskIntoConstraints = NO;
    [parent addSubview:child];
    [NSLayoutConstraint activateConstraints:@[
        [child.leadingAnchor constraintEqualToAnchor:parent.leadingAnchor],
        [child.trailingAnchor constraintEqualToAnchor:parent.trailingAnchor],
        [child.topAnchor constraintEqualToAnchor:parent.topAnchor],
        [child.bottomAnchor constraintEqualToAnchor:parent.bottomAnchor],
    ]];
}

@interface HSPrxAppDelegate : NSObject <NSApplicationDelegate, NSWindowDelegate, NSPopoverDelegate, WKNavigationDelegate, WKUIDelegate, WKScriptMessageHandler, UNUserNotificationCenterDelegate>
@property (strong, nonatomic) NSWindow *window;
@property (strong, nonatomic) NSPopover *popover;
@property (strong, nonatomic) NSViewController *popoverVC;
@property (strong, nonatomic) WKProcessPool *sharedProcessPool;
@property (strong, nonatomic) WKWebView *popoverWebView;
@property (strong, nonatomic) WKWebView *windowWebView;
@property (strong, nonatomic) NSStatusItem *statusItem;
@property (strong, nonatomic) id globalMouseMonitor;
@property (strong, nonatomic) id localKeyMonitor;
@property (strong, nonatomic) nw_path_monitor_t pathMonitor;
@property (strong, nonatomic) dispatch_queue_t pathQueue;

@property (copy, nonatomic) NSString *initialURL;
@property (copy, nonatomic) NSString *windowTitle;
@property (copy, nonatomic) NSString *trayBadge;
@property (copy, nonatomic) NSString *trayLines;
@property (copy, nonatomic) NSString *trayRouteMode;
@property (copy, nonatomic) NSString *trayUpdateLatest;
@property (copy, nonatomic) NSString *pendingWindowTab;
@property (copy, nonatomic) NSString *pendingWindowFocus;
@property (copy, nonatomic) NSString *themeMode;

@property (assign, nonatomic) BOOL windowLoaded;
@property (assign, nonatomic) BOOL popoverLoaded;
@property (assign, nonatomic) BOOL windowPositioned;
@property (assign, nonatomic) BOOL startMinimized;
@property (assign, nonatomic) BOOL popoverMode;
@property (assign, nonatomic) BOOL hideDockIcon;
@property (assign, nonatomic) BOOL hideMenuBarIcon;
@property (assign, nonatomic) BOOL trayCoreRunning;
@property (assign, nonatomic) BOOL quitting;
@property (assign, nonatomic) BOOL alertOpen;
@property (assign, nonatomic) NSInteger windowReloadAttempts;
@property (assign, nonatomic) NSInteger popoverReloadAttempts;
@property (assign, nonatomic) CGFloat desiredPopoverHeight;

- (void)showMainUI:(id)sender;
- (void)toggleMainUI:(id)sender;
- (void)showPopover;
- (void)closePopover;
- (void)showStandaloneWindow:(id)sender;
- (void)showStandaloneWindowWithTab:(NSString *)tab;
- (void)showStandaloneWindowWithTab:(NSString *)tab focus:(NSString *)focus;
- (void)applyThemeMode:(NSString *)theme;
- (void)updateTrayWithBadge:(NSString *)badge
                coreRunning:(BOOL)coreRunning
                      lines:(NSString *)lines
                  routeMode:(NSString *)mode
            appUpdateLatest:(NSString *)appUpdateLatest
                popoverMode:(BOOL)popoverMode
               hideDockIcon:(BOOL)hideDockIcon
            hideMenuBarIcon:(BOOL)hideMenuBarIcon;
- (void)showCriticalTitle:(NSString *)title message:(NSString *)message;
@end

static HSPrxAppDelegate *gDelegate = nil;
static const CGFloat kHSPrxPopoverWidth = 356.0;
static const CGFloat kHSPrxPopoverMinWidth = 300.0;
static const CGFloat kHSPrxPopoverDefaultHeight = 560.0;
static const CGFloat kHSPrxPopoverMaxHeight = 620.0;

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

- (WKWebView *)createPinnedWebViewIn:(NSView *)container {
    if (!self.sharedProcessPool) {
        self.sharedProcessPool = [[WKProcessPool alloc] init];
    }
    WKWebViewConfiguration *cfg = [[WKWebViewConfiguration alloc] init];
    cfg.processPool = self.sharedProcessPool;
    cfg.websiteDataStore = [WKWebsiteDataStore defaultDataStore];
    HSPrxWeakScriptHandler *weakHandler = [[HSPrxWeakScriptHandler alloc] initWithTarget:self];
    [cfg.userContentController addScriptMessageHandler:weakHandler name:@"hsprx"];
    WKWebView *wv = [[WKWebView alloc] initWithFrame:container.bounds configuration:cfg];
    wv.navigationDelegate = self;
    wv.UIDelegate = self;
    wv.wantsLayer = YES;
    if (@available(macOS 12.0, *)) {
        wv.underPageBackgroundColor = hsPrxThemeBackgroundColor(self.themeMode);
    }
    hsPrxPinEdgeToEdge(wv, container);
    return wv;
}

- (NSString *)resolveFreshBaseURL {
    char *raw = hsPrxDarwinFreshDesktopURL();
    if (raw != NULL) {
        NSString *fresh = [NSString stringWithUTF8String:raw];
        free(raw);
        if (fresh.length > 0) {
            self.initialURL = fresh;
            return fresh;
        }
    }
    return self.initialURL ?: @"";
}

- (NSURL *)buildDesktopURLForPopover:(BOOL)isPopover tab:(NSString *)tab focus:(NSString *)focus {
    NSString *base = [self resolveFreshBaseURL];
    if (base.length == 0) return nil;
    NSURL *u = hsPrxBuildURLWithQuery(base, @"desktop", @"1");
    if (!u) return nil;
    if (isPopover) {
        u = hsPrxBuildURLWithQuery(u.absoluteString, @"view", @"popover");
    } else {
        u = hsPrxBuildURLWithQuery(u.absoluteString, @"view", nil);
        NSString *safeTab = hsPrxSanitizeToken(tab);
        if (safeTab.length > 0) {
            u = hsPrxBuildURLWithQuery(u.absoluteString, @"tab", safeTab);
        }
        NSString *safeFocus = hsPrxSanitizeToken(focus);
        if (safeFocus.length > 0) {
            u = hsPrxBuildURLWithQuery(u.absoluteString, @"focus", safeFocus);
        }
    }
    return u;
}

- (void)reloadWindowWebViewWithTab:(NSString *)tab focus:(NSString *)focus {
    if (!self.windowWebView) return;
    NSString *safeTab = hsPrxSanitizeToken(tab);
    NSString *safeFocus = hsPrxSanitizeToken(focus);
    self.windowLoaded = NO;
    self.pendingWindowTab = safeTab.length > 0 ? safeTab : nil;
    self.pendingWindowFocus = safeFocus.length > 0 ? safeFocus : nil;
    NSURL *winURL = [self buildDesktopURLForPopover:NO tab:safeTab focus:safeFocus];
    if (winURL) {
        [self.windowWebView loadRequest:hsPrxBuildAuthenticatedRequest(winURL)];
    }
}

- (void)reloadPopoverWebView {
    if (!self.popoverWebView) return;
    self.popoverLoaded = NO;
    NSURL *popURL = [self buildDesktopURLForPopover:YES tab:nil focus:nil];
    if (popURL) {
        [self.popoverWebView loadRequest:hsPrxBuildAuthenticatedRequest(popURL)];
    }
}

- (void)applyThemeMode:(NSString *)theme {
    self.themeMode = theme ?: @"auto";
    NSAppearance *app = nil;
    if ([self.themeMode isEqualToString:@"dark"]) {
        app = [NSAppearance appearanceNamed:NSAppearanceNameDarkAqua];
    } else if ([self.themeMode isEqualToString:@"light"]) {
        app = [NSAppearance appearanceNamed:NSAppearanceNameAqua];
    }
    NSColor *bg = hsPrxThemeBackgroundColor(self.themeMode);
    if (self.window) {
        self.window.appearance = app;
        self.window.backgroundColor = bg;
    }
    if (self.popover) {
        self.popover.appearance = app;
    }
    if (@available(macOS 12.0, *)) {
        if (self.popoverWebView) self.popoverWebView.underPageBackgroundColor = bg;
        if (self.windowWebView) self.windowWebView.underPageBackgroundColor = bg;
    }
    // Sync theme across both WKWebViews (popover <-> standalone window).
    NSString *js = [NSString stringWithFormat:@"if (window.hsprxApplyTheme) window.hsprxApplyTheme('%@');",
                    ([self.themeMode isEqualToString:@"dark"] ? @"dark" : ([self.themeMode isEqualToString:@"light"] ? @"light" : @"auto"))];
    if (self.popoverWebView) [self.popoverWebView evaluateJavaScript:js completionHandler:nil];
    if (self.windowWebView) [self.windowWebView evaluateJavaScript:js completionHandler:nil];
}

- (void)applicationDidFinishLaunching:(NSNotification *)notification {
    [self setupMainMenu];
    [self setupUserNotifications];

    self.trayBadge = @"stopped";
    self.trayLines = @"HS-PRX · 启动中";
    self.trayRouteMode = @"bypass_cn";
    self.themeMode = @"auto";

    // Create full standalone resizable window (opened via popover's "Open in New Window" / "Settings", or when popover mode is disabled).
    NSRect frame = NSMakeRect(0, 0, 1020, 740);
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
    if (@available(macOS 11.0, *)) {
        self.window.titlebarSeparatorStyle = NSTitlebarSeparatorStyleNone;
    }
    self.window.backgroundColor = hsPrxThemeBackgroundColor(self.themeMode);
    self.window.minSize = NSMakeSize(800, 560);
    self.window.collectionBehavior = NSWindowCollectionBehaviorMoveToActiveSpace;
    self.window.delegate = self;
    [self centerWindowOnActiveScreen];

    self.windowWebView = [self createPinnedWebViewIn:self.window.contentView];

    // Create compact Magpie-style anchored menu bar Popover (356pt wide, dynamic height).
    // IMPORTANT: Never overwrite popoverVC.view.frame after NSPopover takes ownership;
    // NSPopover positions popoverVC.view at (13, 13) inside NSPopoverFrame and mutating
    // its origin to (0, 0) causes a 13pt translucent gap on the top and right edges.
    NSSize popSz = NSMakeSize(kHSPrxPopoverWidth, kHSPrxPopoverDefaultHeight);
    self.popoverVC = [[NSViewController alloc] init];
    self.popoverVC.view = [[NSView alloc] initWithFrame:NSMakeRect(0, 0, popSz.width, popSz.height)];

    self.popover = [[NSPopover alloc] init];
    self.popover.contentViewController = self.popoverVC;
    self.popover.contentSize = popSz;
    self.popover.behavior = NSPopoverBehaviorApplicationDefined;
    self.popover.animates = YES;
    self.popover.delegate = self;

    self.popoverWebView = [self createPinnedWebViewIn:self.popoverVC.view];

    if (self.initialURL.length > 0) {
        NSURL *winURL = [self buildDesktopURLForPopover:NO tab:nil focus:nil];
        NSURL *popURL = [self buildDesktopURLForPopover:YES tab:nil focus:nil];
        if (winURL) {
            [self.windowWebView loadRequest:hsPrxBuildAuthenticatedRequest(winURL)];
        }
        if (popURL) {
            [self.popoverWebView loadRequest:hsPrxBuildAuthenticatedRequest(popURL)];
        }
    }

    // Create compact macOS menu bar icon (left-click toggles Magpie-style popover, right-click opens Chinese quick menu).
    self.statusItem = [[NSStatusBar systemStatusBar] statusItemWithLength:NSVariableStatusItemLength];
    if (self.statusItem.button) {
        self.statusItem.button.image = hsPrxCreateStatusBarImage(@"stopped");
        self.statusItem.button.imagePosition = NSImageOnly;
        self.statusItem.button.title = @"";
        self.statusItem.button.toolTip = @"HS-PRX（点击展开状态面板，右键打开快捷菜单）";
        self.statusItem.button.target = self;
        self.statusItem.button.action = @selector(onStatusItemClick:);
        [self.statusItem.button sendActionOn:(NSEventMaskLeftMouseUp | NSEventMaskRightMouseUp)];
    }
    self.statusItem.visible = !self.hideMenuBarIcon;

    [[NSNotificationCenter defaultCenter] addObserver:self
                                             selector:@selector(applicationDidResignActive:)
                                                 name:NSApplicationDidResignActiveNotification
                                               object:nil];

    // Observe macOS lid-close sleep / wake & real-time Wi-Fi/NIC path transitions so offline
    // states and wake recovery windows never trigger false "All Nodes Down" alerts.
    NSNotificationCenter *wsNC = [[NSWorkspace sharedWorkspace] notificationCenter];
    [wsNC addObserver:self
             selector:@selector(onSystemWillSleep:)
                 name:NSWorkspaceWillSleepNotification
               object:nil];
    [wsNC addObserver:self
             selector:@selector(onSystemDidWake:)
                 name:NSWorkspaceDidWakeNotification
               object:nil];
    [self startNetworkPathMonitor];

    [[NSDistributedNotificationCenter defaultCenter] addObserver:self
                                                        selector:@selector(onExternalActivate:)
                                                            name:@"io.hsprx.desktop.activate"
                                                          object:nil];

    if (!self.startMinimized) {
        if (self.popoverMode && !self.hideMenuBarIcon) {
            [self scheduleInitialMainUIShowAttempt:0];
        } else {
            [self showStandaloneWindow:nil];
        }
    }
}

- (void)onExternalActivate:(NSNotification *)notification {
    dispatch_async(dispatch_get_main_queue(), ^{
        if (!self.quitting) {
            [self showMainUI:nil];
        }
    });
}

- (NSScreen *)activeScreenForWindow {
    NSPoint mouse = [NSEvent mouseLocation];
    for (NSScreen *scr in [NSScreen screens]) {
        if (NSPointInRect(mouse, scr.frame)) {
            return scr;
        }
    }
    return [NSScreen mainScreen] ?: [[NSScreen screens] firstObject];
}

- (BOOL)isWindowFrameVisibleOnAnyScreen:(NSRect)wf {
    if (NSIsEmptyRect(wf) || wf.size.width < 200.0 || wf.size.height < 200.0) {
        return NO;
    }
    for (NSScreen *scr in [NSScreen screens]) {
        NSRect vf = scr.visibleFrame;
        NSRect inter = NSIntersectionRect(wf, vf);
        // Require a reasonable visible intersection and that the titlebar is not buried above the notch/menu bar.
        if (inter.size.width >= 200.0 && inter.size.height >= 120.0 && NSMaxY(wf) <= NSMaxY(vf) + 4.0) {
            return YES;
        }
    }
    return NO;
}

- (void)centerWindowOnActiveScreen {
    if (!self.window) return;
    NSScreen *scr = [self activeScreenForWindow];
    if (!scr) {
        [self.window center];
        self.windowPositioned = YES;
        return;
    }
    NSRect vis = scr.visibleFrame;
    NSRect cur = self.window.frame;
    CGFloat maxW = MAX(640.0, vis.size.width - 36.0);
    CGFloat maxH = MAX(480.0, vis.size.height - 36.0);
    CGFloat w = MIN(MAX(cur.size.width, 800.0), maxW);
    CGFloat h = MIN(MAX(cur.size.height, 560.0), maxH);
    if (vis.size.width < 800.0) {
        w = MAX(320.0, vis.size.width - 20.0);
    }
    if (vis.size.height < 560.0) {
        h = MAX(320.0, vis.size.height - 20.0);
    }
    CGFloat x = floor(vis.origin.x + (vis.size.width - w) * 0.5);
    CGFloat y = floor(vis.origin.y + (vis.size.height - h) * 0.5);
    if (x < vis.origin.x) x = vis.origin.x;
    if (y < vis.origin.y) y = vis.origin.y;
    if (x + w > NSMaxX(vis)) x = MAX(vis.origin.x, NSMaxX(vis) - w);
    if (y + h > NSMaxY(vis)) y = MAX(vis.origin.y, NSMaxY(vis) - h);
    [self.window setFrame:NSMakeRect(x, y, w, h) display:NO];
    self.windowPositioned = YES;
}

// Validates that the NSStatusItem button window has been laid out by WindowServer in a real,
// visible menu bar slot (and is NOT stuck at (0, maxY) top-left or hidden behind a MacBook notch).
- (BOOL)isStatusItemAnchorValid {
    if (self.hideMenuBarIcon || !self.statusItem || !self.statusItem.visible) {
        return NO;
    }
    NSStatusBarButton *btn = self.statusItem.button;
    if (!btn || !btn.window) {
        return NO;
    }
    NSWindow *btnWin = btn.window;
    NSScreen *scr = btnWin.screen;
    if (!scr) {
        return NO;
    }
    NSRect wf = btnWin.frame;
    if (wf.size.width < 6.0 || wf.size.height < 6.0) {
        return NO;
    }
    NSRect sf = scr.frame;
    NSRect vf = scr.visibleFrame;
    // Must lie in the top menu bar band of its screen (never at (0,0) or below the menu bar).
    if (NSMaxY(wf) < NSMaxY(vf) - 2.0 || NSMinY(wf) < NSMaxY(vf) - 18.0 || NSMaxY(wf) > NSMaxY(sf) + 4.0) {
        return NO;
    }
    // Never anchor when macOS reports the status bar window at the extreme top-left origin.
    if (NSMinX(wf) <= NSMinX(sf) + 4.0 || NSMaxX(wf) > NSMaxX(sf) + 4.0) {
        return NO;
    }
    // On macOS 12+ MacBooks with a notch, crowded status items get pushed behind or left of the notch.
    // Verify the status item sits inside auxiliaryTopRightArea (to the right of the notch).
    if (@available(macOS 12.0, *)) {
        if (scr.safeAreaInsets.top > 0.0) {
            NSRect auxRight = scr.auxiliaryTopRightArea;
            if (!NSIsEmptyRect(auxRight)) {
                CGFloat midX = NSMidX(wf);
                if (midX < NSMinX(auxRight) + 2.0 || midX > NSMaxX(auxRight) + 2.0) {
                    return NO;
                }
            }
        }
    }
    if ((btnWin.occlusionState & NSWindowOcclusionStateVisible) == 0) {
        return NO;
    }
    return YES;
}

- (void)scheduleInitialMainUIShowAttempt:(int)attempt {
    static const int64_t delaysMs[] = { 160, 220, 280, 340 };
    const int maxAttempts = 4;
    int64_t delayMs = (attempt < maxAttempts) ? delaysMs[attempt] : 300;
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, delayMs * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
        if (self.quitting) return;
        if (!self.popoverMode || self.hideMenuBarIcon) {
            [self showStandaloneWindow:nil];
            return;
        }
        if ([self isStatusItemAnchorValid]) {
            [self showPopover];
            return;
        }
        if (attempt + 1 < maxAttempts) {
            [self scheduleInitialMainUIShowAttempt:(attempt + 1)];
            return;
        }
        // Status item is still occluded (e.g., crowded notch menu bar or auto-hidden menu bar):
        // open the standalone window cleanly centered instead of letting NSPopover jump to top-left!
        [self showStandaloneWindow:nil];
    });
}

- (void)startNetworkPathMonitor {
    [self stopNetworkPathMonitor];
    if (@available(macOS 10.14, *)) {
        nw_path_monitor_t monitor = nw_path_monitor_create();
        if (!monitor) return;
        dispatch_queue_t q = dispatch_queue_create("com.hsprx.netpath", DISPATCH_QUEUE_SERIAL);
        self.pathQueue = q;
        self.pathMonitor = monitor;
        nw_path_monitor_set_queue(monitor, q);
        nw_path_monitor_set_update_handler(monitor, ^(nw_path_t path) {
            nw_path_status_t st = nw_path_get_status(path);
            int online = (st == nw_path_status_satisfied) ? 1 : 0;
            hsPrxDarwinOnNetworkPathChanged(online);
        });
        nw_path_monitor_start(monitor);
    }
}

- (void)stopNetworkPathMonitor {
    if (@available(macOS 10.14, *)) {
        if (self.pathMonitor) {
            nw_path_monitor_cancel(self.pathMonitor);
            self.pathMonitor = nil;
        }
        self.pathQueue = nil;
    }
}

- (void)onSystemWillSleep:(NSNotification *)notification {
    if (!self.quitting) {
        hsPrxDarwinOnSystemSleep();
    }
}

- (void)onSystemDidWake:(NSNotification *)notification {
    if (!self.quitting) {
        hsPrxDarwinOnSystemWake();
    }
}

- (void)dealloc {
    [self stopNetworkPathMonitor];
    [self removePopoverMonitors];
    [self.popoverWebView.configuration.userContentController removeScriptMessageHandlerForName:@"hsprx"];
    [self.windowWebView.configuration.userContentController removeScriptMessageHandlerForName:@"hsprx"];
    [[NSDistributedNotificationCenter defaultCenter] removeObserver:self];
    [[[NSWorkspace sharedWorkspace] notificationCenter] removeObserver:self];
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
            if ((event.modifierFlags & NSEventModifierFlagCommand) &&
                [[event.charactersIgnoringModifiers lowercaseString] isEqualToString:@"w"]) {
                [strongSelf closePopover];
                return nil;
            }
            if (event.keyCode == 53) { // Escape closes popover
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

- (NSSize)computePopoverSize {
    NSScreen *scr = self.statusItem.button.window.screen ?: [NSScreen mainScreen];
    CGFloat maxW = kHSPrxPopoverWidth;
    CGFloat maxH = kHSPrxPopoverMaxHeight;
    if (scr) {
        NSRect vis = scr.visibleFrame;
        if (vis.size.width > 0.0) {
            maxW = MAX(240.0, MIN(kHSPrxPopoverWidth, vis.size.width - 24.0));
        }
        if (vis.size.height > 0.0) {
            maxH = MAX(180.0, MIN(kHSPrxPopoverMaxHeight, vis.size.height - 28.0));
        }
    }
    CGFloat minW = MIN(kHSPrxPopoverMinWidth, maxW);
    CGFloat minH = MIN(180.0, maxH);
    CGFloat w = MAX(minW, MIN(kHSPrxPopoverWidth, maxW));
    CGFloat h = self.desiredPopoverHeight > 0.0 ? self.desiredPopoverHeight : MIN(kHSPrxPopoverDefaultHeight, maxH);
    h = MAX(minH, MIN(h, maxH));
    return NSMakeSize(w, h);
}

- (void)updatePopoverContentHeight:(CGFloat)requestedHeight {
    if (requestedHeight <= 0.0) return;
    self.desiredPopoverHeight = requestedHeight;
    if (!self.popover) return;
    NSSize sz = [self computePopoverSize];
    if (fabs(self.popover.contentSize.height - sz.height) >= 1.5 ||
        fabs(self.popover.contentSize.width - sz.width) >= 1.5) {
        self.popover.contentSize = sz;
    }
}

- (void)showPopover {
    if (![self isStatusItemAnchorValid]) {
        [self showStandaloneWindow:nil];
        return;
    }
    NSSize sz = [self computePopoverSize];
    if (!NSEqualSizes(self.popover.contentSize, sz)) {
        self.popover.contentSize = sz;
    }

    [self activateApp];
    if (!self.popover.isShown) {
        [self.popover showRelativeToRect:self.statusItem.button.bounds
                                  ofView:self.statusItem.button
                           preferredEdge:NSRectEdgeMinY];
    }
    NSWindow *popWin = self.popoverVC.view.window;
    if (popWin) {
        NSScreen *popScr = popWin.screen ?: self.statusItem.button.window.screen ?: [self activeScreenForWindow];
        if (popScr) {
            NSRect pf = popWin.frame;
            NSRect sf = popScr.frame;
            NSRect btnWf = self.statusItem.button.window.frame;
            BOOL btnOnRightSide = NSMidX(btnWf) > (sf.origin.x + sf.size.width * 0.35);
            BOOL popStuckTopLeft = (NSMinX(pf) <= sf.origin.x + 12.0) && btnOnRightSide;
            if (popStuckTopLeft || NSIsEmptyRect(pf)) {
                [self closePopover];
                [self showStandaloneWindow:nil];
                return;
            }
        }
        [popWin makeKeyAndOrderFront:nil];
    }
    if (self.popoverWebView) {
        if (!self.popoverLoaded) {
            if (!self.popoverWebView.isLoading) {
                self.popoverReloadAttempts = 0;
                [self reloadPopoverWebView];
            }
        } else {
            __weak HSPrxAppDelegate *weakSelf = self;
            [self.popoverWebView evaluateJavaScript:@"typeof window.hsprxOnPopoverShow === 'function'"
                                  completionHandler:^(id result, NSError *error) {
                HSPrxAppDelegate *strongSelf = weakSelf;
                if (!strongSelf || strongSelf.quitting) return;
                BOOL healthy = (!error && [result respondsToSelector:@selector(boolValue)] && [result boolValue]);
                if (!healthy) {
                    strongSelf.popoverReloadAttempts = 0;
                    [strongSelf reloadPopoverWebView];
                    return;
                }
                [strongSelf.popoverWebView evaluateJavaScript:@"window.hsprxOnPopoverShow();" completionHandler:nil];
            }];
        }
    }
    [self installPopoverMonitors];
}

- (void)closePopover {
    if (self.popover.isShown) {
        [self.popover performClose:nil];
    }
    [self removePopoverMonitors];
}

- (void)navigateWindowToTab:(NSString *)tab focus:(NSString *)focus {
    NSString *safeTab = hsPrxSanitizeToken(tab);
    NSString *safeFocus = hsPrxSanitizeToken(focus);
    if (safeTab.length == 0 && safeFocus.length == 0) return;
    if (!self.windowLoaded) {
        if (safeTab.length > 0) self.pendingWindowTab = safeTab;
        if (safeFocus.length > 0) self.pendingWindowFocus = safeFocus;
        return;
    }
    NSString *js = [NSString stringWithFormat:@"if (window.hsprxNavigateTab) window.hsprxNavigateTab('%@', '%@');", safeTab, safeFocus];
    [self.windowWebView evaluateJavaScript:js completionHandler:nil];
}

- (void)showStandaloneWindowWithTab:(NSString *)tab focus:(NSString *)focus {
    [self closePopover];
    if (!self.window.isVisible) {
        if (!self.windowPositioned || ![self isWindowFrameVisibleOnAnyScreen:self.window.frame]) {
            [self centerWindowOnActiveScreen];
        }
    }
    [self activateApp];
    [self.window makeKeyAndOrderFront:nil];

    NSString *safeTab = hsPrxSanitizeToken(tab);
    NSString *safeFocus = hsPrxSanitizeToken(focus);

    if (!self.windowLoaded || !self.windowWebView) {
        self.windowReloadAttempts = 0;
        [self reloadWindowWebViewWithTab:safeTab focus:safeFocus];
        return;
    }

    // Verify that windowWebView actually holds the live HS-PRX app (and was NOT stuck on a
    // blank/terminated WebContent process or HTTP error page after long background idle).
    __weak HSPrxAppDelegate *weakSelf = self;
    [self.windowWebView evaluateJavaScript:@"typeof window.hsprxNavigateTab === 'function'"
                         completionHandler:^(id result, NSError *error) {
        HSPrxAppDelegate *strongSelf = weakSelf;
        if (!strongSelf || strongSelf.quitting) return;
        BOOL healthy = (!error && [result respondsToSelector:@selector(boolValue)] && [result boolValue]);
        if (!healthy) {
            strongSelf.windowReloadAttempts = 0;
            [strongSelf reloadWindowWebViewWithTab:safeTab focus:safeFocus];
            return;
        }
        if (safeTab.length > 0 || safeFocus.length > 0) {
            [strongSelf navigateWindowToTab:safeTab focus:safeFocus];
        }
        [strongSelf.windowWebView evaluateJavaScript:@"if (window.hsprxOnWindowShow) window.hsprxOnWindowShow();" completionHandler:nil];
    }];
}

- (void)showStandaloneWindowWithTab:(NSString *)tab {
    [self showStandaloneWindowWithTab:tab focus:nil];
}

- (void)showStandaloneWindow:(id)sender {
    [self showStandaloneWindowWithTab:nil focus:nil];
}

- (void)openAppUpdateWindow:(id)sender {
    [self showStandaloneWindowWithTab:@"system" focus:@"app-update"];
}

- (void)openSettingsWindow:(id)sender {
    [self showStandaloneWindowWithTab:@"system" focus:nil];
}

- (void)openStatsWindow:(id)sender {
    [self showStandaloneWindowWithTab:@"stats" focus:nil];
}

- (void)showMainUI:(id)sender {
    if (self.popoverMode && [self isStatusItemAnchorValid]) {
        [self showPopover];
    } else {
        [self showStandaloneWindow:sender];
    }
}

- (void)toggleMainUI:(id)sender {
    if (self.popoverMode && [self isStatusItemAnchorValid]) {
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

    NSString *safeLines = hsPrxSanitizeNativeTrayText(self.trayLines);
    NSArray<NSString *> *rows = [safeLines componentsSeparatedByString:@"\n"];
    for (NSString *row in rows) {
        if (row.length == 0) continue;
        NSMenuItem *info = [[NSMenuItem alloc] initWithTitle:row action:nil keyEquivalent:@""];
        info.enabled = NO;
        [menu addItem:info];
    }

    [menu addItem:[NSMenuItem separatorItem]];

    if (self.trayUpdateLatest.length > 0) {
        NSString *updTitle = [NSString stringWithFormat:@"发现新版 v%@ · 前往更新…", self.trayUpdateLatest];
        NSMenuItem *updItem = [[NSMenuItem alloc] initWithTitle:updTitle
                                                         action:@selector(openAppUpdateWindow:)
                                                  keyEquivalent:@""];
        updItem.target = self;
        [menu addItem:updItem];
    }

    NSMenuItem *openWinItem = [[NSMenuItem alloc] initWithTitle:@"新窗口打开主界面"
                                                         action:@selector(showStandaloneWindow:)
                                                  keyEquivalent:@""];
    openWinItem.target = self;
    [menu addItem:openWinItem];

    NSMenuItem *statsItem = [[NSMenuItem alloc] initWithTitle:@"流量统计与热力图"
                                                       action:@selector(openStatsWindow:)
                                                keyEquivalent:@""];
    statsItem.target = self;
    [menu addItem:statsItem];

    NSMenuItem *settingsItem = [[NSMenuItem alloc] initWithTitle:@"偏好设置…"
                                                          action:@selector(openSettingsWindow:)
                                                   keyEquivalent:@","];
    settingsItem.target = self;
    [menu addItem:settingsItem];

    [menu addItem:[NSMenuItem separatorItem]];

    NSString *coreTitle = self.trayCoreRunning ? @"停止代理内核" : @"启动代理内核";
    NSMenuItem *coreToggleItem = [[NSMenuItem alloc] initWithTitle:coreTitle
                                                            action:@selector(toggleCoreFromMenu:)
                                                     keyEquivalent:@""];
    coreToggleItem.target = self;
    [menu addItem:coreToggleItem];

    NSMenuItem *probeItem = [[NSMenuItem alloc] initWithTitle:@"立即检测节点（真实延迟）"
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

// Native JS Bridge (window.webkit.messageHandlers.hsprx.postMessage({...}))
- (void)notifyNativeSaveResult:(WKWebView *)targetWebView reqID:(NSString *)reqID status:(NSString *)status detail:(NSString *)detail {
    WKWebView *wv = targetWebView ?: self.windowWebView;
    if (!wv || reqID.length == 0) return;
    NSArray *payload = @[reqID, status ?: @"error", detail ?: @""];
    NSData *jsonData = [NSJSONSerialization dataWithJSONObject:payload options:0 error:nil];
    if (!jsonData) return;
    NSString *jsonStr = [[NSString alloc] initWithData:jsonData encoding:NSUTF8StringEncoding];
    if (!jsonStr) return;
    NSString *js = [NSString stringWithFormat:@"if (window.hsprxOnNativeFileSaved) window.hsprxOnNativeFileSaved.apply(null, %@);", jsonStr];
    [wv evaluateJavaScript:js completionHandler:nil];
}

- (void)handleSaveFileMessage:(NSDictionary *)dict fromWebView:(WKWebView *)sourceWebView {
    NSString *reqID = [dict[@"requestId"] isKindOfClass:[NSString class]] ? dict[@"requestId"] : @"";
    NSString *filename = [dict[@"filename"] isKindOfClass:[NSString class]] ? dict[@"filename"] : @"hs-prx-backup.json";
    NSString *content = [dict[@"content"] isKindOfClass:[NSString class]] ? dict[@"content"] : @"";
    if (filename.length == 0) {
        filename = @"hs-prx-backup.json";
    }

    NSSavePanel *panel = [NSSavePanel savePanel];
    panel.canCreateDirectories = YES;
    panel.nameFieldStringValue = filename;
    panel.title = @"导出 HS-PRX 备份文件";
    panel.prompt = @"导出保存";

    self.alertOpen = YES;
    [self activateApp];

    void (^finish)(NSModalResponse) = ^(NSModalResponse result) {
        self.alertOpen = NO;
        if (result != NSModalResponseOK || !panel.URL) {
            [self notifyNativeSaveResult:sourceWebView reqID:reqID status:@"canceled" detail:@""];
            return;
        }
        NSError *writeErr = nil;
        NSData *data = [content dataUsingEncoding:NSUTF8StringEncoding];
        BOOL ok = [data writeToURL:panel.URL options:NSDataWritingAtomic error:&writeErr];
        if (!ok) {
            NSString *msg = writeErr.localizedDescription ?: @"写入文件失败";
            [self notifyNativeSaveResult:sourceWebView reqID:reqID status:@"error" detail:msg];
            return;
        }
        // Restrict backup file permissions to owner read/write (0600) because it contains node secrets.
        [[NSFileManager defaultManager] setAttributes:@{ NSFilePosixPermissions: @(0600) }
                                         ofItemAtPath:panel.URL.path
                                                error:nil];
        [self notifyNativeSaveResult:sourceWebView reqID:reqID status:@"ok" detail:panel.URL.path ?: filename];
    };

    if (self.window && self.window.isVisible) {
        [panel beginSheetModalForWindow:self.window completionHandler:finish];
    } else {
        [panel beginWithCompletionHandler:finish];
    }
}

- (void)userContentController:(WKUserContentController *)userContentController
      didReceiveScriptMessage:(WKScriptMessage *)message {
    if (![message.name isEqualToString:@"hsprx"]) return;
    if (![message.body isKindOfClass:[NSDictionary class]]) return;
    NSDictionary *dict = (NSDictionary *)message.body;
    NSString *action = [dict[@"action"] isKindOfClass:[NSString class]] ? dict[@"action"] : @"";
    if ([action isEqualToString:@"openWindow"]) {
        NSString *tab = [dict[@"tab"] isKindOfClass:[NSString class]] ? dict[@"tab"] : @"";
        NSString *focus = [dict[@"focus"] isKindOfClass:[NSString class]] ? dict[@"focus"] : @"";
        [self showStandaloneWindowWithTab:tab focus:focus];
    } else if ([action isEqualToString:@"reloadWindow"]) {
        NSString *tab = [dict[@"tab"] isKindOfClass:[NSString class]] ? dict[@"tab"] : @"";
        NSString *focus = [dict[@"focus"] isKindOfClass:[NSString class]] ? dict[@"focus"] : @"";
        self.windowReloadAttempts = 0;
        [self reloadWindowWebViewWithTab:tab focus:focus];
    } else if ([action isEqualToString:@"openPopover"]) {
        [self showPopover];
    } else if ([action isEqualToString:@"closePopover"]) {
        [self closePopover];
    } else if ([action isEqualToString:@"resizePopover"]) {
        if ([dict[@"height"] isKindOfClass:[NSNumber class]]) {
            [self updatePopoverContentHeight:(CGFloat)[dict[@"height"] doubleValue]];
        }
    } else if ([action isEqualToString:@"setTheme"]) {
        NSString *theme = [dict[@"theme"] isKindOfClass:[NSString class]] ? dict[@"theme"] : @"auto";
        [self applyThemeMode:theme];
    } else if ([action isEqualToString:@"copyText"]) {
        NSString *text = [dict[@"text"] isKindOfClass:[NSString class]] ? dict[@"text"] : @"";
        if (text.length > 0) {
            NSPasteboard *pb = [NSPasteboard generalPasteboard];
            [pb clearContents];
            [pb setString:text forType:NSPasteboardTypeString];
        }
    } else if ([action isEqualToString:@"saveFile"]) {
        [self handleSaveFileMessage:dict fromWebView:message.webView];
    } else if ([action isEqualToString:@"relaunchApp"]) {
        NSString *tk = [dict[@"target_kind"] isKindOfClass:[NSString class]] ? dict[@"target_kind"] : @"";
        NSString *tp = [dict[@"target_path"] isKindOfClass:[NSString class]] ? dict[@"target_path"] : @"";
        NSString *ver = [dict[@"version"] isKindOfClass:[NSString class]] ? dict[@"version"] : @"";
        int spid = [dict[@"server_pid"] isKindOfClass:[NSNumber class]] ? [dict[@"server_pid"] intValue] : 0;
        hsPrxDarwinOnRelaunchApp((char *)[tk UTF8String], (char *)[tp UTF8String], (char *)[ver UTF8String], spid);
    } else if ([action isEqualToString:@"quit"]) {
        [self quitApp:nil];
    }
}

// Enable native macOS file picker for <input type="file"> inside WKWebView (config/node import).
- (void)webView:(WKWebView *)webView
runOpenPanelWithParameters:(WKOpenPanelParameters *)parameters
initiatedByFrame:(WKFrameInfo *)frame
completionHandler:(void (^)(NSArray<NSURL *> * _Nullable URLs))completionHandler {
    NSOpenPanel *panel = [NSOpenPanel openPanel];
    panel.canChooseFiles = YES;
    panel.canChooseDirectories = NO;
    panel.allowsMultipleSelection = parameters.allowsMultipleSelection;
    panel.title = @"选择 HS-PRX 备份或节点文件";
    panel.prompt = @"选择导入";

    self.alertOpen = YES;
    [self activateApp];

    void (^finish)(NSModalResponse) = ^(NSModalResponse result) {
        self.alertOpen = NO;
        if (result == NSModalResponseOK && panel.URLs.count > 0) {
            completionHandler(panel.URLs);
        } else {
            completionHandler(nil);
        }
    };

    if (self.window && self.window.isVisible) {
        [panel beginSheetModalForWindow:self.window completionHandler:finish];
    } else {
        [panel beginWithCompletionHandler:finish];
    }
}

- (void)webView:(WKWebView *)webView didFinishNavigation:(WKNavigation *)navigation {
    if (webView == self.windowWebView) {
        self.windowLoaded = YES;
        if (self.pendingWindowTab.length > 0 || self.pendingWindowFocus.length > 0) {
            NSString *tab = self.pendingWindowTab;
            NSString *focus = self.pendingWindowFocus;
            self.pendingWindowTab = nil;
            self.pendingWindowFocus = nil;
            [self navigateWindowToTab:tab focus:focus];
        }
    } else if (webView == self.popoverWebView) {
        self.popoverLoaded = YES;
        if (self.popover.isShown) {
            [self.popoverWebView evaluateJavaScript:@"if (window.hsprxOnPopoverShow) window.hsprxOnPopoverShow();" completionHandler:nil];
        }
    }
}

- (void)webView:(WKWebView *)webView
didFailProvisionalNavigation:(WKNavigation *)navigation
      withError:(NSError *)error {
    if (error.code == NSURLErrorCancelled) return;
    if (webView == self.windowWebView) {
        self.windowLoaded = NO;
    } else if (webView == self.popoverWebView) {
        self.popoverLoaded = NO;
    }
}

- (void)webView:(WKWebView *)webView
didFailNavigation:(WKNavigation *)navigation
        withError:(NSError *)error {
    if (error.code == NSURLErrorCancelled) return;
    if (webView == self.windowWebView) {
        self.windowLoaded = NO;
    } else if (webView == self.popoverWebView) {
        self.popoverLoaded = NO;
    }
}

- (void)webViewWebContentProcessDidTerminate:(WKWebView *)webView {
    if (self.quitting) return;
    if (webView == self.windowWebView) {
        self.windowReloadAttempts = 0;
        [self reloadWindowWebViewWithTab:self.pendingWindowTab focus:self.pendingWindowFocus];
    } else if (webView == self.popoverWebView) {
        self.popoverReloadAttempts = 0;
        [self reloadPopoverWebView];
    }
}

- (void)webView:(WKWebView *)webView
decidePolicyForNavigationResponse:(WKNavigationResponse *)navigationResponse
decisionHandler:(void (^)(WKNavigationResponsePolicy))decisionHandler {
    if (navigationResponse.isForMainFrame && [navigationResponse.response isKindOfClass:[NSHTTPURLResponse class]]) {
        NSHTTPURLResponse *httpResp = (NSHTTPURLResponse *)navigationResponse.response;
        NSInteger code = httpResp.statusCode;
        if (code >= 200 && code < 300) {
            if (webView == self.windowWebView) {
                self.windowReloadAttempts = 0;
            } else if (webView == self.popoverWebView) {
                self.popoverReloadAttempts = 0;
            }
        } else if (code >= 400) {
            if (webView == self.windowWebView && self.windowReloadAttempts < 2) {
                self.windowReloadAttempts += 1;
                self.windowLoaded = NO;
                NSString *tab = self.pendingWindowTab;
                NSString *focus = self.pendingWindowFocus;
                decisionHandler(WKNavigationResponsePolicyCancel);
                dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(150 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
                    if (!self.quitting) {
                        [self reloadWindowWebViewWithTab:tab focus:focus];
                    }
                });
                return;
            }
            if (webView == self.popoverWebView && self.popoverReloadAttempts < 2) {
                self.popoverReloadAttempts += 1;
                decisionHandler(WKNavigationResponsePolicyCancel);
                dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(150 * NSEC_PER_MSEC)), dispatch_get_main_queue(), ^{
                    if (!self.quitting) {
                        [self reloadPopoverWebView];
                    }
                });
                return;
            }
        }
    }
    decisionHandler(WKNavigationResponsePolicyAllow);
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
        [self stopNetworkPathMonitor];
        [self removePopoverMonitors];
        [[NSDistributedNotificationCenter defaultCenter] removeObserver:self];
        hsPrxDarwinOnQuit();
    }
}

- (void)toggleCoreFromMenu:(id)sender {
    hsPrxDarwinToggleCore(self.trayCoreRunning ? 0 : 1);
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
    [self stopNetworkPathMonitor];
    [[NSDistributedNotificationCenter defaultCenter] removeObserver:self];
    if (self.alertOpen) {
        [NSApp abortModal];
    }
    [self removePopoverMonitors];
    [self closePopover];
    if (self.window) {
        [self.window orderOut:nil];
    }
    if (self.statusItem) {
        [[NSStatusBar systemStatusBar] removeStatusItem:self.statusItem];
        self.statusItem = nil;
    }
    dispatch_async(dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
        hsPrxDarwinOnQuit();
        CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopCommonModes, ^{
            [NSApp stop:nil];
            // Post a synthetic no-op event so [NSApp run] immediately returns control to Go.
            NSEvent *ev = [NSEvent otherEventWithType:NSEventTypeApplicationDefined
                                             location:NSZeroPoint
                                        modifierFlags:0
                                            timestamp:0
                                         windowNumber:0
                                              context:nil
                                              subtype:0
                                                data1:0
                                                data2:0];
            if (ev) {
                [NSApp postEvent:ev atStart:YES];
            }
        });
        CFRunLoopWakeUp(CFRunLoopGetMain());
        // Safety fallback: hsPrxDarwinOnQuit() has already shut down the engine and released
        // all locks; if AppKit is stuck in a modal/tracking loop and fails to return from
        // [NSApp run], exit cleanly so the detached relaunch helper is never blocked.
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(2500 * NSEC_PER_MSEC)),
                       dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0), ^{
            _exit(0);
        });
    });
}

- (void)updateTrayWithBadge:(NSString *)badge
                coreRunning:(BOOL)coreRunning
                      lines:(NSString *)lines
                  routeMode:(NSString *)mode
            appUpdateLatest:(NSString *)appUpdateLatest
                popoverMode:(BOOL)popoverMode
               hideDockIcon:(BOOL)hideDockIcon
            hideMenuBarIcon:(BOOL)hideMenuBarIcon {
    // Enforce safety invariant locally as well.
    if (hideMenuBarIcon) {
        hideDockIcon = NO;
        popoverMode = NO;
    }

    self.trayBadge = badge ?: @"stopped";
    self.trayCoreRunning = coreRunning;
    self.trayLines = lines ?: @"HS-PRX";
    self.trayRouteMode = mode ?: @"bypass_cn";
    self.trayUpdateLatest = appUpdateLatest ?: @"";

    if (self.statusItem && self.statusItem.button) {
        self.statusItem.button.image = hsPrxCreateStatusBarImage(self.trayBadge);
        self.statusItem.button.title = @"";
        NSString *safeLines = hsPrxSanitizeNativeTrayText(self.trayLines);
        self.statusItem.button.toolTip = [NSString stringWithFormat:@"%@\n点击展开界面 · 右键打开快捷菜单", safeLines];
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
        } else if (!popoverMode && wasPopoverOpen) {
            [self showStandaloneWindow:nil];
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

void hs_prx_darwin_update_tray(const char *badge, int coreRunning, const char *lines, const char *routeMode, const char *appUpdateLatest, int popoverMode, int hideDockIcon, int hideMenuBarIcon) {
    @autoreleasepool {
        NSString *sBadge = badge ? [NSString stringWithUTF8String:badge] : @"stopped";
        NSString *sLines = lines ? [NSString stringWithUTF8String:lines] : @"HS-PRX";
        NSString *sMode = routeMode ? [NSString stringWithUTF8String:routeMode] : @"bypass_cn";
        NSString *sUpd = appUpdateLatest ? [NSString stringWithUTF8String:appUpdateLatest] : @"";
        CFRunLoopPerformBlock(CFRunLoopGetMain(), kCFRunLoopCommonModes, ^{
            if (gDelegate && !gDelegate.quitting) {
                [gDelegate updateTrayWithBadge:sBadge
                                   coreRunning:(coreRunning != 0)
                                         lines:sLines
                                     routeMode:sMode
                               appUpdateLatest:sUpd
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
            UNUserNotificationCenter *center = [UNUserNotificationCenter currentNotificationCenter];
            [center getNotificationSettingsWithCompletionHandler:^(UNNotificationSettings *settings) {
                atomic_store(&gNotifyAuthStatus, hsPrxMapAuthStatus(settings.authorizationStatus));
                dispatch_semaphore_signal(sem);
            }];
            dispatch_semaphore_wait(sem, dispatch_time(DISPATCH_TIME_NOW, (int64_t)(1500 * NSEC_PER_MSEC)));
            // Read through the atomic: on timeout the callback may still be writing concurrently.
            int result = atomic_load(&gNotifyAuthStatus);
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

void hs_prx_darwin_activate_existing(int pid) {
    @autoreleasepool {
        [[NSDistributedNotificationCenter defaultCenter] postNotificationName:@"io.hsprx.desktop.activate"
                                                                       object:nil
                                                                     userInfo:nil
                                                           deliverImmediately:YES];
        if (pid > 0) {
            NSRunningApplication *existing = [NSRunningApplication runningApplicationWithProcessIdentifier:(pid_t)pid];
            if (existing) {
                if (@available(macOS 14.0, *)) {
                    [existing activateWithOptions:0];
                } else {
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
                    [existing activateWithOptions:NSApplicationActivateIgnoringOtherApps];
#pragma clang diagnostic pop
                }
            }
        }
    }
}
