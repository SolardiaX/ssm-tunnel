// Operation hints and system notifications on macOS. What
// to show and when is decided in Go (hints.go); this draws it. Everything here runs on the main thread.
#import <AppKit/AppKit.h>
#import <UserNotifications/UserNotifications.h>
#include "hint_darwin.h"
#include "_cgo_export.h"

extern NSRect ssmtTrayIconRect(NSScreen **screen);

// MARK: - Hint panel

static const CGFloat hintWidth = 320;

// The hint's content view: reports the pointer entering and leaving (the timer pauses while it is over the hint).
@interface SSMTHintView : NSView
@property BOOL clickable;
@end

@implementation SSMTHintView
- (void)updateTrackingAreas {
    [super updateTrackingAreas];
    for (NSTrackingArea *a in self.trackingAreas) [self removeTrackingArea:a];
    [self addTrackingArea:[[NSTrackingArea alloc] initWithRect:self.bounds
                                                      options:NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways | NSTrackingInVisibleRect
                                                        owner:self userInfo:nil]];
}
- (void)mouseEntered:(NSEvent *)e { ssmtGoHintHover(1); }
- (void)mouseExited:(NSEvent *)e { ssmtGoHintHover(0); }
- (BOOL)acceptsFirstMouse:(NSEvent *)e { return YES; }
- (void)mouseUp:(NSEvent *)e { if (self.clickable) ssmtGoHintAction(-2); }
@end

@interface SSMTHints : NSObject
@property(strong) NSPanel *panel;
@end

static SSMTHints *hints;

@implementation SSMTHints
- (void)button:(NSButton *)b { ssmtGoHintAction((int)b.tag); }
@end

// label wraps at exactly width: a wrapping label sizes itself from preferredMaxLayoutWidth, and a width that differs
// from the one it gets makes the panel's fitting height wrong (the last line runs into the bottom padding).
static NSTextField *label(NSString *s, NSFont *f, NSColor *c, CGFloat width) {
    NSTextField *t = [NSTextField wrappingLabelWithString:s ?: @""];
    t.font = f;
    t.textColor = c;
    t.selectable = NO;
    t.preferredMaxLayoutWidth = width;
    [t.widthAnchor constraintEqualToConstant:width].active = YES;
    return t;
}

static NSView *hintIcon(NSString *style, BOOL progress) {
    if (progress) {
        NSProgressIndicator *p = [[NSProgressIndicator alloc] init];
        p.style = NSProgressIndicatorStyleSpinning;
        p.controlSize = NSControlSizeSmall;
        [p startAnimation:nil];
        return p;
    }
    NSString *name = @"exclamationmark.triangle.fill";
    NSColor *color = NSColor.systemOrangeColor;
    if ([style isEqualToString:@"success"]) name = @"checkmark.circle.fill", color = NSColor.systemGreenColor;
    if ([style isEqualToString:@"info"]) name = @"info.circle.fill", color = NSColor.systemBlueColor;
    NSImage *img = [NSImage imageWithSystemSymbolName:name accessibilityDescription:nil];
    img = [img imageWithSymbolConfiguration:[[NSImageSymbolConfiguration configurationWithPointSize:15 weight:NSFontWeightRegular]
        configurationByApplyingConfiguration:[NSImageSymbolConfiguration configurationWithPaletteColors:@[NSColor.whiteColor, color]]]];
    return [NSImageView imageViewWithImage:img];
}

static NSView *hintContent(NSDictionary *h) {
    // The text takes the width the icon and the close button leave, so the close button sits at the right edge.
    BOOL closable = [h[@"closable"] boolValue];
    CGFloat textWidth = hintWidth - 12 * 2 - 18 - 10 - (closable ? 16 + 10 : 0);
    NSStackView *text = [NSStackView stackViewWithViews:@[]];
    text.orientation = NSUserInterfaceLayoutOrientationVertical;
    text.alignment = NSLayoutAttributeLeading;
    text.spacing = 4;
    [text addArrangedSubview:label(h[@"title"], [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold], NSColor.labelColor, textWidth)];
    if ([h[@"detail"] length]) [text addArrangedSubview:label(h[@"detail"], [NSFont systemFontOfSize:12], NSColor.secondaryLabelColor, textWidth)];
    NSArray *actions = [h[@"actions"] isKindOfClass:[NSArray class]] ? h[@"actions"] : @[];
    if (actions.count) {
        NSStackView *row = [NSStackView stackViewWithViews:@[]];
        row.spacing = 8;
        [actions enumerateObjectsUsingBlock:^(NSString *title, NSUInteger i, BOOL *stop) {
            NSButton *b = [NSButton buttonWithTitle:title target:hints action:@selector(button:)];
            b.controlSize = NSControlSizeSmall;
            b.font = [NSFont systemFontOfSize:[NSFont smallSystemFontSize]];
            b.tag = (NSInteger)i;
            [row addArrangedSubview:b];
        }];
        [text addArrangedSubview:row];
        [text setCustomSpacing:6 afterView:text.arrangedSubviews[text.arrangedSubviews.count - 2]];
    }
    if ([h[@"more"] length]) [text addArrangedSubview:label(h[@"more"], [NSFont systemFontOfSize:11], NSColor.tertiaryLabelColor, textWidth)];

    NSView *icon = hintIcon(h[@"style"], [h[@"progress"] boolValue]);
    [icon.widthAnchor constraintEqualToConstant:18].active = YES;
    [icon.heightAnchor constraintEqualToConstant:18].active = YES;
    NSStackView *row = [NSStackView stackViewWithViews:@[icon, text]];
    row.alignment = NSLayoutAttributeTop;
    row.spacing = 10;
    [text.widthAnchor constraintEqualToConstant:textWidth].active = YES;
    if (closable) {
        NSButton *x = [NSButton buttonWithImage:[NSImage imageWithSystemSymbolName:@"xmark" accessibilityDescription:h[@"closeLabel"]]
                                         target:hints action:@selector(button:)];
        x.bordered = NO;
        x.tag = -1;
        x.contentTintColor = NSColor.secondaryLabelColor;
        x.imageScaling = NSImageScaleProportionallyDown;
        [x.widthAnchor constraintEqualToConstant:16].active = YES;
        [x.heightAnchor constraintEqualToConstant:16].active = YES;
        [row addArrangedSubview:x];
    }
    row.translatesAutoresizingMaskIntoConstraints = NO;
    // A top-aligned stack holds its views at the bottom only weakly, so its fitting height can leave out the tallest
    // view's bottom (and the bottom inset with it): make it at least as tall as each of them.
    for (NSView *v in row.arrangedSubviews) [row.heightAnchor constraintGreaterThanOrEqualToAnchor:v.heightAnchor].active = YES;

    // A regular material, rounded, with a hairline border: under-window background blended within the window, so
    // it shows the material's own tint rather than the desktop.
    NSVisualEffectView *fx = [[NSVisualEffectView alloc] init];
    fx.material = NSVisualEffectMaterialUnderWindowBackground;
    fx.blendingMode = NSVisualEffectBlendingModeWithinWindow;
    fx.state = NSVisualEffectStateActive;
    fx.wantsLayer = YES;
    fx.layer.cornerRadius = 10;
    fx.layer.masksToBounds = YES;
    fx.layer.borderWidth = 0.5;
    fx.layer.borderColor = NSColor.separatorColor.CGColor;
    fx.translatesAutoresizingMaskIntoConstraints = NO;
    [fx addSubview:row];

    SSMTHintView *root = [[SSMTHintView alloc] init];
    root.clickable = [h[@"clickable"] boolValue];
    root.translatesAutoresizingMaskIntoConstraints = NO;
    [root addSubview:fx];
    [NSLayoutConstraint activateConstraints:@[
        [root.widthAnchor constraintEqualToConstant:hintWidth],
        [fx.leadingAnchor constraintEqualToAnchor:root.leadingAnchor], [fx.trailingAnchor constraintEqualToAnchor:root.trailingAnchor],
        [fx.topAnchor constraintEqualToAnchor:root.topAnchor], [fx.bottomAnchor constraintEqualToAnchor:root.bottomAnchor],
        [row.leadingAnchor constraintEqualToAnchor:fx.leadingAnchor constant:12], [row.trailingAnchor constraintEqualToAnchor:fx.trailingAnchor constant:-12],
        [row.topAnchor constraintEqualToAnchor:fx.topAnchor constant:12], [row.bottomAnchor constraintEqualToAnchor:fx.bottomAnchor constant:-12],
    ]];
    return root;
}

// place centers the panel under the tray icon, inside the screen.
static void place(NSPanel *p) {
    NSSize size = p.frame.size;
    NSScreen *screen = nil;
    NSRect icon = ssmtTrayIconRect(&screen);
    if (!screen) icon = NSZeroRect; // not placed yet (just after launch)
    if (!screen) screen = NSScreen.mainScreen;
    if (getenv("SSMT_UI_HINT_AT_MAIN")) icon = NSZeroRect, screen = NSScreen.screens.firstObject; // test hook: a screen screenshots can capture
    NSRect vis = screen.visibleFrame;
    if (NSIsEmptyRect(icon)) {
        [p setFrameOrigin:NSMakePoint(NSMaxX(vis) - size.width - 12, NSMaxY(vis) - size.height - 8)];
        return;
    }
    CGFloat x = MIN(MAX(NSMidX(icon) - size.width / 2, NSMinX(vis) + 8), NSMaxX(vis) - size.width - 8);
    [p setFrameOrigin:NSMakePoint(x, NSMinY(icon) - size.height - 6)];
}

void ssmtHintShow(const char *json) {
    NSDictionary *raw = [NSJSONSerialization JSONObjectWithData:[NSData dataWithBytes:json length:strlen(json)] options:0 error:nil];
    if (![raw isKindOfClass:[NSDictionary class]]) return;
    // JSON null arrives as NSNull, which answers no string or array method: drop such values.
    NSMutableDictionary *h = [NSMutableDictionary dictionary];
    [raw enumerateKeysAndObjectsUsingBlock:^(id k, id v, BOOL *stop) { if (v != NSNull.null) h[k] = v; }];
    if (!hints) hints = [[SSMTHints alloc] init];
    NSPanel *p = hints.panel;
    if (!p) {
        // Never takes focus, stays where the menu bar is, on every space.
        p = [[NSPanel alloc] initWithContentRect:NSZeroRect styleMask:NSWindowStyleMaskBorderless | NSWindowStyleMaskNonactivatingPanel
                                         backing:NSBackingStoreBuffered defer:YES];
        p.level = NSStatusWindowLevel;
        p.opaque = NO;
        p.backgroundColor = NSColor.clearColor;
        p.hasShadow = YES;
        p.hidesOnDeactivate = NO;
        p.releasedWhenClosed = NO;
        p.collectionBehavior = NSWindowCollectionBehaviorCanJoinAllSpaces | NSWindowCollectionBehaviorStationary |
                               NSWindowCollectionBehaviorIgnoresCycle | NSWindowCollectionBehaviorFullScreenAuxiliary;
        hints.panel = p;
    }
    NSView *content = hintContent(h);
    p.contentView = content;
    [content layoutSubtreeIfNeeded];
    [p setContentSize:content.fittingSize];
    place(p);
    [p invalidateShadow];
    // Just after launch the tray icon may not be in the menu bar yet: place the hint again once it is.
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)(0.5 * NSEC_PER_SEC)), dispatch_get_main_queue(), ^{
        if (p.visible) place(p);
    });
    if (!p.visible) {
        BOOL still = NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion;
        p.alphaValue = still ? 1 : 0;
        [p orderFrontRegardless];
        if (!still) [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) { ctx.duration = 0.15; p.animator.alphaValue = 1; }];
    }
    // VoiceOver reads it out: the panel itself never gets focus.
    NSString *spoken = [h[@"detail"] length] ? [NSString stringWithFormat:@"%@. %@", h[@"title"], h[@"detail"]] : h[@"title"];
    NSAccessibilityPostNotificationWithUserInfo(NSApp, NSAccessibilityAnnouncementRequestedNotification, @{
        NSAccessibilityAnnouncementKey: spoken ?: @"", NSAccessibilityPriorityKey: @(NSAccessibilityPriorityHigh),
    });
}

void ssmtHintHide(void) {
    NSPanel *p = hints.panel;
    if (!p.visible) return;
    if (NSWorkspace.sharedWorkspace.accessibilityDisplayShouldReduceMotion) {
        [p orderOut:nil];
        return;
    }
    [NSAnimationContext runAnimationGroup:^(NSAnimationContext *ctx) { ctx.duration = 0.2; p.animator.alphaValue = 0; }
                        completionHandler:^{ if (p.alphaValue == 0) [p orderOut:nil]; }];
}

// MARK: - Notifications

@interface SSMTNotifier : NSObject <UNUserNotificationCenterDelegate>
@end

static SSMTNotifier *notifier;
static UNUserNotificationCenter *center;

@implementation SSMTNotifier
- (void)userNotificationCenter:(UNUserNotificationCenter *)c willPresentNotification:(UNNotification *)n
         withCompletionHandler:(void (^)(UNNotificationPresentationOptions))done {
    done(UNNotificationPresentationOptionBanner | UNNotificationPresentationOptionList);
}

- (void)userNotificationCenter:(UNUserNotificationCenter *)c didReceiveNotificationResponse:(UNNotificationResponse *)r
         withCompletionHandler:(void (^)(void))done {
    NSDictionary *info = r.notification.request.content.userInfo;
    NSString *action = r.actionIdentifier;
    if ([@[@"login", @"force-connect", @"start-connect", @"edit-config"] containsObject:action]) {
        NSString *tunnel = info[@"tunnel"] ?: @"", *profile = info[@"profile"] ?: @"";
        dispatch_async(dispatch_get_main_queue(), ^{
            ssmtGoNotifyAction((char *)action.UTF8String, (char *)tunnel.UTF8String, (char *)profile.UTF8String);
        });
    }
    done();
}
@end

// The action buttons are part of a category; their titles follow the UI language.
static void registerCategories(NSDictionary *titles) {
    NSMutableSet *cats = [NSMutableSet set];
    for (NSString *action in titles) {
        // Buttons that open a dialog or the browser bring the app forward.
        UNNotificationActionOptions opts = [action isEqualToString:@"force-connect"] ? 0 : UNNotificationActionOptionForeground;
        UNNotificationAction *a = [UNNotificationAction actionWithIdentifier:action title:titles[action] options:opts];
        [cats addObject:[UNNotificationCategory categoryWithIdentifier:action actions:@[a] intentIdentifiers:@[] options:0]];
    }
    [center setNotificationCategories:cats];
}

void ssmtNotifySetup(const char *json) {
    // UNUserNotificationCenter needs an app bundle (it crashes in a bare binary): without one there are none.
    if (NSBundle.mainBundle.bundleIdentifier == nil || ![NSBundle.mainBundle.bundlePath hasSuffix:@".app"]) return;
    NSDictionary *titles = [NSJSONSerialization JSONObjectWithData:[NSData dataWithBytes:json length:strlen(json)] options:0 error:nil];
    if (!center) {
        center = UNUserNotificationCenter.currentNotificationCenter;
        notifier = [[SSMTNotifier alloc] init];
        center.delegate = notifier;
        [center requestAuthorizationWithOptions:UNAuthorizationOptionAlert | UNAuthorizationOptionSound
                              completionHandler:^(BOOL granted, NSError *err) { ssmtNotifyCheck(); }];
    }
    if ([titles isKindOfClass:[NSDictionary class]]) registerCategories(titles);
}

// available: permission granted and alerts not turned off in System Settings.
static void checkAvailable(void (^done)(BOOL ok)) {
    if (!center) {
        dispatch_async(dispatch_get_main_queue(), ^{ done(NO); });
        return;
    }
    [center getNotificationSettingsWithCompletionHandler:^(UNNotificationSettings *s) {
        BOOL ok = (s.authorizationStatus == UNAuthorizationStatusAuthorized || s.authorizationStatus == UNAuthorizationStatusProvisional) &&
                  s.alertSetting != UNNotificationSettingDisabled;
        dispatch_async(dispatch_get_main_queue(), ^{ done(ok); });
    }];
}

void ssmtNotifyCheck(void) {
    checkAvailable(^(BOOL ok) { ssmtGoNotifyAvailable(ok); });
}

void ssmtNotifyPost(long long token, const char *title, const char *body, const char *action, const char *tunnel, const char *profile) {
    NSString *t = @(title), *b = @(body), *a = @(action), *tu = @(tunnel), *pr = @(profile);
    checkAvailable(^(BOOL ok) {
        ssmtGoNotifyAvailable(ok);
        if (ok) {
            // Title: the translated message and the tunnel; body: the untranslated detail (AWS error etc.), if any.
            UNMutableNotificationContent *c = [[UNMutableNotificationContent alloc] init];
            c.title = t;
            c.body = b;
            if (a.length) c.categoryIdentifier = a;
            c.userInfo = @{@"tunnel": tu, @"profile": pr, @"action": a};
            [center addNotificationRequest:[UNNotificationRequest requestWithIdentifier:NSUUID.UUID.UUIDString content:c trigger:nil]
                     withCompletionHandler:nil];
        }
        ssmtGoNotifyPosted(token, ok);
    });
}
