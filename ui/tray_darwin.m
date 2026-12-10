// The macOS tray: an NSStatusItem with a native NSMenu.
// The menu's content comes from Go as JSON (menu.go); choosing an item calls back into Go with its
// id. Everything here runs on the main thread.
#import <AppKit/AppKit.h>
#include "tray_darwin.h"
#include "_cgo_export.h"

// MARK: - Styles

static NSFont *fontNamed(NSString *name) {
    if ([name isEqualToString:@"bold"]) return [NSFont systemFontOfSize:[NSFont menuFontOfSize:0].pointSize weight:NSFontWeightSemibold];
    if ([name isEqualToString:@"mono"]) return [NSFont monospacedSystemFontOfSize:[NSFont systemFontSize] - 1 weight:NSFontWeightRegular];
    if ([name isEqualToString:@"small"]) return [NSFont systemFontOfSize:[NSFont smallSystemFontSize]];
    if ([name isEqualToString:@"header"]) return [NSFont systemFontOfSize:[NSFont smallSystemFontSize] weight:NSFontWeightSemibold];
    return [NSFont menuFontOfSize:0];
}

static BOOL isDark(NSAppearance *a) {
    return [[a bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]] isEqualToString:NSAppearanceNameDarkAqua];
}

// Status text colors: the system green and yellow have about 2:1 contrast on light menus, so light appearances get
// darker ones (connectedText and idleText); icons keep the system colors.
static NSColor *connectedText(void) {
    static NSColor *c;
    if (!c) c = [NSColor colorWithName:@"SSMTConnectedText" dynamicProvider:^NSColor *(NSAppearance *a) {
        return isDark(a) ? NSColor.systemGreenColor : [NSColor colorWithSRGBRed:0x1F / 255.0 green:0x7A / 255.0 blue:0x34 / 255.0 alpha:1];
    }];
    return c;
}

static NSColor *idleText(void) {
    static NSColor *c;
    if (!c) c = [NSColor colorWithName:@"SSMTIdleText" dynamicProvider:^NSColor *(NSAppearance *a) {
        return isDark(a) ? NSColor.systemYellowColor : [NSColor colorWithSRGBRed:0x8A / 255.0 green:0x65 / 255.0 blue:0 alpha:1];
    }];
    return c;
}

static NSColor *colorNamed(NSString *name) {
    static NSDictionary<NSString *, NSColor *> *colors;
    if (!colors) colors = @{
        @"label": NSColor.labelColor, @"secondary": NSColor.secondaryLabelColor, @"tertiary": NSColor.tertiaryLabelColor,
        @"green": NSColor.systemGreenColor, @"yellow": NSColor.systemYellowColor, @"orange": NSColor.systemOrangeColor,
        @"red": NSColor.systemRedColor, @"blue": NSColor.systemBlueColor, @"gray": NSColor.systemGrayColor,
        @"connectedText": connectedText(), @"idleText": idleText(),
    };
    return colors[name] ?: NSColor.labelColor;
}

// A colored SF Symbol. Filled circle and triangle symbols need two palette colors, otherwise the glyph and its
// background share one and the icon looks like a solid dot (UI.symbol).
static NSImage *symbol(NSString *name, NSString *color) {
    NSImage *img = [NSImage imageWithSystemSymbolName:name accessibilityDescription:nil];
    if (!img) return nil;
    if (color.length == 0) {
        img.template = YES;
        return img;
    }
    NSColor *c = colorNamed(color);
    NSArray *palette = [name hasSuffix:@".fill"] && ([name containsString:@".circle"] || [name containsString:@".triangle"])
        ? @[NSColor.whiteColor, c] : @[c];
    NSImageSymbolConfiguration *cfg = [[NSImageSymbolConfiguration configurationWithPointSize:11 weight:NSFontWeightRegular]
        configurationByApplyingConfiguration:[NSImageSymbolConfiguration configurationWithPaletteColors:palette]];
    return [img imageWithSymbolConfiguration:cfg];
}

static CGFloat textWidth(NSString *s, NSFont *f) {
    return ceil([s sizeWithAttributes:@{NSFontAttributeName: f}].width);
}

// Tab stops of each tab group in one menu: per column but the last, the widest content plus a gap (UI.tabs). Fixed
// stops would push long names to the next stop or wrap the row.
static NSDictionary<NSString *, NSArray<NSNumber *> *> *tabStops(NSArray<NSDictionary *> *items) {
    NSMutableDictionary<NSString *, NSMutableArray<NSNumber *> *> *widest = [NSMutableDictionary dictionary];
    NSMutableDictionary<NSString *, NSDictionary *> *params = [NSMutableDictionary dictionary];
    for (NSDictionary *d in items) {
        NSString *g = d[@"g"];
        NSArray *cols = d[@"cols"];
        if (g.length == 0 || cols.count < 2) continue;
        NSMutableArray *w = widest[g] ?: (widest[g] = [NSMutableArray array]);
        params[g] = d;
        for (NSUInteger i = 0; i + 1 < cols.count; i++) {
            NSDictionary *col = cols[i];
            NSString *sample = [col[@"m"] length] ? col[@"m"] : (col[@"s"] ?: @"");
            CGFloat cw = textWidth(sample, fontNamed(col[@"f"]));
            if (w.count <= i) [w addObject:@(cw)];
            else if (cw > [w[i] doubleValue]) w[i] = @(cw);
        }
    }
    NSMutableDictionary *out = [NSMutableDictionary dictionary];
    for (NSString *g in widest) {
        CGFloat gap = [params[g][@"gap"] doubleValue] ?: 16, min = [params[g][@"min"] doubleValue] ?: 60, x = 0;
        NSMutableArray *stops = [NSMutableArray array];
        for (NSNumber *w in widest[g]) {
            x += MAX(min, w.doubleValue) + gap;
            [stops addObject:@(x)];
        }
        out[g] = stops;
    }
    return out;
}

static NSAttributedString *columns(NSArray<NSDictionary *> *cols, NSArray<NSNumber *> *tabs) {
    NSMutableParagraphStyle *p = [[NSMutableParagraphStyle alloc] init];
    NSMutableArray *stops = [NSMutableArray array];
    for (NSNumber *t in tabs) [stops addObject:[[NSTextTab alloc] initWithTextAlignment:NSTextAlignmentLeft location:t.doubleValue options:@{}]];
    p.tabStops = stops;
    NSMutableAttributedString *s = [[NSMutableAttributedString alloc] init];
    [cols enumerateObjectsUsingBlock:^(NSDictionary *col, NSUInteger i, BOOL *stop) {
        if (i > 0) [s appendAttributedString:[[NSAttributedString alloc] initWithString:@"\t"]];
        [s appendAttributedString:[[NSAttributedString alloc] initWithString:col[@"s"] ?: @"" attributes:@{
            NSFontAttributeName: fontNamed(col[@"f"]), NSForegroundColorAttributeName: colorNamed(col[@"c"]),
        }]];
    }];
    [s addAttribute:NSParagraphStyleAttributeName value:p range:NSMakeRange(0, s.length)];
    return s;
}

// MARK: - Menu

@interface SSMTTray : NSObject <NSMenuDelegate>
@property(strong) NSStatusItem *item;
@property(strong) NSMenu *menu;
@end

static SSMTTray *tray;

@implementation SSMTTray

- (void)chosen:(NSMenuItem *)sender {
    ssmtGoChosen((long long)sender.tag);
}

- (void)menuWillOpen:(NSMenu *)menu {
    if (menu == self.menu) ssmtGoMenuOpened();
}

- (void)menuDidClose:(NSMenu *)menu {
    if (menu == self.menu) ssmtGoMenuClosed();
}

// configure sets everything about an item from its description, so the same code builds an item and updates one.
// Only what changed is set: an open menu is updated this way, and setting some properties of an open menu's items
// closes the menu.
- (void)configure:(NSMenuItem *)item from:(NSDictionary *)d tabs:(NSDictionary *)tabs {
    NSMutableDictionary *look = [d mutableCopy];
    [look removeObjectsForKeys:@[@"id", @"sub"]];
    NSArray *stops = tabs[d[@"g"] ?: @""];
    if (stops) look[@"tabs"] = stops;
    NSDictionary *old = [item.representedObject isKindOfClass:[NSDictionary class]] ? item.representedObject : nil;
    if (![old isEqualToDictionary:look]) {
        item.representedObject = look;
        [self style:item from:d tabs:stops ?: @[] old:old];
    }
    long long ident = [d[@"id"] longLongValue];
    if (item.tag != (NSInteger)ident) item.tag = (NSInteger)ident;
    if ((item.action != nil) != (ident != 0)) {
        item.target = ident ? self : nil;
        item.action = ident ? @selector(chosen:) : nil;
    }
    BOOL hasSub = [d[@"sub"] isKindOfClass:[NSArray class]];
    BOOL enabled = ![d[@"off"] boolValue] && ![d[@"hdr"] boolValue] && (ident != 0 || hasSub);
    if (item.enabled != enabled) item.enabled = enabled;
}

static BOOL changed(NSDictionary *old, NSDictionary *d, NSArray<NSString *> *keys) {
    if (!old) return YES;
    for (NSString *k in keys) {
        id a = old[k], b = d[k];
        if (a != b && ![a isEqual:b]) return YES;
    }
    return NO;
}

- (void)style:(NSMenuItem *)item from:(NSDictionary *)d tabs:(NSArray *)stops old:(NSDictionary *)old {
    if (changed(old, d, @[@"t", @"c", @"cols", @"hdr", @"g"]) || ![old[@"tabs"] ?: @[] isEqual:stops]) {
        NSString *title = d[@"t"] ?: @"";
        NSArray *cols = d[@"cols"];
        if (cols.count > 0) {
            item.attributedTitle = columns(cols, stops);
        } else if ([d[@"hdr"] boolValue]) {
            item.attributedTitle = [[NSAttributedString alloc] initWithString:title attributes:@{
                NSFontAttributeName: fontNamed(@"header"), NSForegroundColorAttributeName: NSColor.secondaryLabelColor,
            }];
        } else if ([d[@"c"] length]) {
            item.attributedTitle = [[NSAttributedString alloc] initWithString:title attributes:@{
                NSFontAttributeName: fontNamed(nil), NSForegroundColorAttributeName: colorNamed(d[@"c"]),
            }];
        } else {
            if (item.attributedTitle) item.attributedTitle = nil;
            item.title = title;
        }
    }
    if (changed(old, d, @[@"img", @"ic"])) {
        NSString *img = d[@"img"];
        item.image = img.length ? symbol(img, d[@"ic"]) : nil;
    }
    if (changed(old, d, @[@"tip"])) item.toolTip = [d[@"tip"] length] ? d[@"tip"] : nil;
    if (changed(old, d, @[@"on", @"mix"])) item.state = [d[@"mix"] boolValue] ? NSControlStateValueMixed : [d[@"on"] boolValue] ? NSControlStateValueOn : NSControlStateValueOff;
    if (changed(old, d, @[@"ind"])) item.indentationLevel = [d[@"ind"] integerValue];
    if (changed(old, d, @[@"key", @"alt"])) {
        item.keyEquivalent = d[@"key"] ?: @"";
        // An alternate shares the item before it's key equivalent and differs in the modifiers.
        item.keyEquivalentModifierMask = [d[@"alt"] boolValue] ? NSEventModifierFlagOption : NSEventModifierFlagCommand;
        item.alternate = [d[@"alt"] boolValue];
    }
}

- (void)fill:(NSMenu *)menu with:(NSArray<NSDictionary *> *)items {
    [menu removeAllItems];
    menu.autoenablesItems = NO;
    NSDictionary *tabs = tabStops(items);
    for (NSDictionary *d in items) {
        if ([d[@"sep"] boolValue]) {
            [menu addItem:[NSMenuItem separatorItem]];
            continue;
        }
        NSMenuItem *item = [[NSMenuItem alloc] initWithTitle:@"" action:nil keyEquivalent:@""];
        [self configure:item from:d tabs:tabs];
        NSArray *sub = d[@"sub"];
        if ([sub isKindOfClass:[NSArray class]]) {
            NSMenu *m = [[NSMenu alloc] initWithTitle:@""];
            [self fill:m with:sub];
            item.submenu = m;
        }
        [menu addItem:item];
    }
}

// sameShape: the open menu can take these items in place (removing items from an open menu closes it).
- (BOOL)sameShape:(NSMenu *)menu as:(NSArray<NSDictionary *> *)items {
    if (menu.numberOfItems != (NSInteger)items.count) return NO;
    for (NSInteger i = 0; i < menu.numberOfItems; i++) {
        NSMenuItem *item = [menu itemAtIndex:i];
        NSDictionary *d = items[i];
        if (item.separatorItem != [d[@"sep"] boolValue] || item.alternate != [d[@"alt"] boolValue]) return NO;
        NSArray *sub = d[@"sub"];
        BOOL hasSub = [sub isKindOfClass:[NSArray class]];
        if ((item.submenu != nil) != hasSub) return NO;
        if (hasSub && ![self sameShape:item.submenu as:sub]) return NO;
    }
    return YES;
}

- (void)update:(NSMenu *)menu with:(NSArray<NSDictionary *> *)items {
    NSDictionary *tabs = tabStops(items);
    for (NSInteger i = 0; i < menu.numberOfItems; i++) {
        NSMenuItem *item = [menu itemAtIndex:i];
        if (item.separatorItem) continue;
        [self configure:item from:items[i] tabs:tabs];
        if (item.submenu) [self update:item.submenu with:items[i][@"sub"]];
    }
}

@end

// MARK: - Tray icon (the same drawing as icons.go)

static NSImage *trayImage(int state, int phase) {
    if (state == 4) {
        NSImage *img = [NSImage imageWithSystemSymbolName:@"exclamationmark.triangle" accessibilityDescription:@"SSM Tunnel"];
        img.template = YES;
        return img;
    }
    NSImage *img = [NSImage imageWithSize:NSMakeSize(22, 16) flipped:NO drawingHandler:^BOOL(NSRect r) {
        [NSColor.blackColor set];
        // Tunnel mouth: walls and a semicircular arch, open at the bottom, standing on a ground line.
        CGFloat ground = 2.6, cx = 6, rad = 4.4, wall = 3.4;
        NSBezierPath *arch = [NSBezierPath bezierPath];
        [arch moveToPoint:NSMakePoint(cx - rad, ground)];
        [arch lineToPoint:NSMakePoint(cx - rad, ground + wall)];
        [arch appendBezierPathWithArcWithCenter:NSMakePoint(cx, ground + wall) radius:rad startAngle:180 endAngle:0 clockwise:YES];
        [arch lineToPoint:NSMakePoint(cx + rad, ground)];
        arch.lineWidth = 1.6;
        arch.lineJoinStyle = NSLineJoinStyleRound;
        [arch stroke];
        NSBezierPath *floor = [NSBezierPath bezierPath];
        [floor moveToPoint:NSMakePoint(0.6, ground)];
        [floor lineToPoint:NSMakePoint(11.4, ground)];
        floor.lineWidth = 1.2;
        floor.lineCapStyle = NSLineCapStyleRound;
        [floor stroke];
        // The line comes out of the tunnel and continues as dots to the port; while working the dots move.
        CGFloat y = 5.6;
        NSBezierPath *inside = [NSBezierPath bezierPath];
        [inside moveToPoint:NSMakePoint(cx - 1.6, y)];
        [inside lineToPoint:NSMakePoint(cx + rad + 0.6, y)];
        inside.lineWidth = 1.5;
        inside.lineCapStyle = NSLineCapStyleRound;
        [inside stroke];
        CGFloat shift = state == 2 ? (phase % 3) * 0.6 : 0;
        for (int i = 0; i < 2; i++) {
            CGFloat x = 12.0 + i * 2.2 + shift;
            [[NSBezierPath bezierPathWithOvalInRect:NSMakeRect(x - 0.8, y - 0.8, 1.6, 1.6)] fill];
        }
        // The local port on the right.
        NSRect port = NSMakeRect(16.6, y - 2.6, 5.2, 5.2);
        if (state == 1) {
            [[NSBezierPath bezierPathWithOvalInRect:port] fill];
        } else if (state == 3) {
            NSBezierPath *check = [NSBezierPath bezierPath];
            [check moveToPoint:NSMakePoint(NSMinX(port) + 0.4, y)];
            [check lineToPoint:NSMakePoint(NSMidX(port) - 0.3, NSMinY(port) + 0.5)];
            [check lineToPoint:NSMakePoint(NSMaxX(port) - 0.8, NSMaxY(port) + 0.4)];
            check.lineWidth = 1.6;
            check.lineCapStyle = NSLineCapStyleRound;
            check.lineJoinStyle = NSLineJoinStyleRound;
            [check stroke];
        } else {
            NSBezierPath *ring = [NSBezierPath bezierPathWithOvalInRect:NSInsetRect(port, 0.7, 0.7)];
            ring.lineWidth = 1.4;
            [ring stroke];
        }
        return YES;
    }];
    img.template = YES;
    img.accessibilityDescription = @"SSM Tunnel";
    return img;
}

// MARK: - C API

void ssmtTrayStart(void) {
    if (tray) return;
    // A menu bar app: no Dock icon and no app menu. Info.plist says so (LSUIElement), but Viva makes the app a
    // regular one when it starts, so it is set back here, before anything shows.
    NSApp.activationPolicy = NSApplicationActivationPolicyAccessory;
    tray = [[SSMTTray alloc] init];
    tray.item = [NSStatusBar.systemStatusBar statusItemWithLength:NSVariableStatusItemLength];
    tray.item.button.toolTip = @"SSM Tunnel";
    tray.item.button.image = trayImage(0, 0);
    tray.menu = [[NSMenu alloc] initWithTitle:@""];
    tray.menu.autoenablesItems = NO;
    tray.menu.delegate = tray;
    tray.item.menu = tray.menu;
}

int ssmtTraySetMenu(const char *json) {
    if (!tray) return 1;
    NSData *data = [NSData dataWithBytes:json length:strlen(json)];
    NSArray *items = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
    if (![items isKindOfClass:[NSArray class]]) return 1;
    // A menu is open while the main run loop tracks events (paired willOpen / didClose have been seen to go
    // unpaired).
    BOOL open = [[NSRunLoop currentRunLoop].currentMode isEqualToString:NSEventTrackingRunLoopMode];
    if (open) {
        if (![tray sameShape:tray.menu as:items]) return 0;
        [tray update:tray.menu with:items];
        return 1;
    }
    [tray fill:tray.menu with:items];
    return 1;
}

void ssmtTraySetIcon(int state, int phase) {
    if (tray) tray.item.button.image = trayImage(state, phase);
}

void ssmtTrayOpen(void) {
    // From a run loop timer, not from the caller: the caller runs in a main-queue block, and a menu tracking inside it
    // would hold up the main queue (Viva's Post) until it closes.
    if (tray) [tray.item.button performSelector:@selector(performClick:) withObject:nil afterDelay:0];
}


// ssmtTrayIconRect is the status button on the screen (for placing hints under it), or NSZeroRect.
NSRect ssmtTrayIconRect(NSScreen **screen) {
    NSStatusBarButton *b = tray.item.button;
    if (!b.window || !b.window.screen) return NSZeroRect;
    if (screen) *screen = b.window.screen;
    return [b.window convertRectToScreen:[b convertRect:b.bounds toView:nil]];
}

// ssmtTrayShot pops the menu up at the top left of the main screen, captures only the menu's own window (never the
// whole screen) to out, closes it and exits (README screenshots, tools/readme-shots.sh). sub is a path of title
// prefixes ("web-1/Connection Info") to a submenu to pop up instead.
void ssmtTrayShot(const char *out, const char *sub) {
    NSString *path = @(out);
    NSMenu *menu = tray.menu;
    for (NSString *part in [@(sub) componentsSeparatedByString:@"/"]) {
        if (!part.length) continue;
        for (NSMenuItem *it in menu.itemArray) {
            NSString *t = it.attributedTitle.length ? it.attributedTitle.string : it.title;
            if (it.submenu && [t hasPrefix:part]) { menu = it.submenu; break; }
        }
    }
    NSMenu *shown = menu;
    NSTimer *timer = [NSTimer timerWithTimeInterval:1.5 repeats:NO block:^(NSTimer *t) {
        NSWindow *w = nil;
        for (NSWindow *x in NSApp.windows) if (x.isVisible && [NSStringFromClass(x.class) containsString:@"Menu"]) w = x;
        if (w) {
            NSTask *p = [NSTask launchedTaskWithLaunchPath:@"/usr/sbin/screencapture"
                arguments:@[@"-x", @"-o", @"-l", [NSString stringWithFormat:@"%ld", (long)w.windowNumber], path]];
            [p waitUntilExit];
        } else {
            fprintf(stderr, "menu window not found, no screenshot\n");
        }
        [shown cancelTracking];
    }];
    [NSRunLoop.mainRunLoop addTimer:timer forMode:NSEventTrackingRunLoopMode];
    dispatch_async(dispatch_get_main_queue(), ^{
        NSRect screen = NSScreen.mainScreen.visibleFrame;
        [shown popUpMenuPositioningItem:nil atLocation:NSMakePoint(NSMinX(screen) + 20, NSMaxY(screen) - 4) inView:nil];
        exit(0);
    });
}
