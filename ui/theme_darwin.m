#import <AppKit/AppKit.h>
#include "theme_darwin.h"

int ssmtSystemColors(double *out) {
    __block int dark = 0;
    NSAppearance *app = NSApp.effectiveAppearance ?: NSAppearance.currentDrawingAppearance;
    [app performAsCurrentDrawingAppearance:^{
        dark = [app bestMatchFromAppearancesWithNames:@[NSAppearanceNameAqua, NSAppearanceNameDarkAqua]] == NSAppearanceNameDarkAqua;
        NSArray<NSColor *> *colors = @[
            NSColor.windowBackgroundColor, NSColor.labelColor, NSColor.secondaryLabelColor, NSColor.tertiaryLabelColor,
            NSColor.separatorColor, NSColor.controlAccentColor, NSColor.linkColor, NSColor.systemGreenColor,
            NSColor.systemOrangeColor, NSColor.systemRedColor, NSColor.controlColor, NSColor.textBackgroundColor,
            NSColor.selectedTextBackgroundColor, NSColor.quaternaryLabelColor,
        ];
        for (NSUInteger i = 0; i < colors.count && i < SSMT_COLORS; i++) {
            NSColor *c = [colors[i] colorUsingColorSpace:NSColorSpace.sRGBColorSpace];
            out[i * 4] = c.redComponent, out[i * 4 + 1] = c.greenComponent, out[i * 4 + 2] = c.blueComponent, out[i * 4 + 3] = c.alphaComponent;
        }
    }];
    return dark;
}

int ssmtAppIcon(unsigned char *out, int size) {
    NSImage *icon = NSApp.applicationIconImage;
    if (!icon) return 0;
    CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
    CGContextRef ctx = CGBitmapContextCreate(out, size, size, 8, size * 4, cs, kCGImageAlphaPremultipliedFirst | kCGBitmapByteOrder32Little);
    CGColorSpaceRelease(cs);
    if (!ctx) return 0;
    NSGraphicsContext *g = [NSGraphicsContext graphicsContextWithCGContext:ctx flipped:NO];
    [NSGraphicsContext saveGraphicsState];
    NSGraphicsContext.currentContext = g;
    [icon drawInRect:NSMakeRect(0, 0, size, size) fromRect:NSZeroRect operation:NSCompositingOperationCopy fraction:1];
    [NSGraphicsContext restoreGraphicsState];
    CGContextRelease(ctx);
    return 1;
}

void ssmtWindowMaterial(const char *title) {
    NSString *t = @(title);
    for (NSWindow *w in NSApp.windows) {
        if (![w.title isEqualToString:t]) continue;
        NSView *content = w.contentView.superview; // the frame view: the material goes below the content view, which Viva draws
        if (!content) continue;
        BOOL done = NO;
        for (NSView *v in content.subviews) done = done || [v.identifier isEqualToString:@"ssmt.material"];
        if (done) continue;
        NSVisualEffectView *fx = [[NSVisualEffectView alloc] initWithFrame:content.bounds];
        fx.identifier = @"ssmt.material";
        fx.autoresizingMask = NSViewWidthSizable | NSViewHeightSizable;
        fx.material = NSVisualEffectMaterialWindowBackground;
        fx.blendingMode = NSVisualEffectBlendingModeBehindWindow;
        fx.state = NSVisualEffectStateFollowsWindowActiveState;
        [content addSubview:fx positioned:NSWindowBelow relativeTo:w.contentView];
        w.opaque = NO;
        w.backgroundColor = NSColor.clearColor;
    }
}

int ssmtAlert(const char *title, const char *body, const char *ok, const char *cancel) {
    [NSApp activateIgnoringOtherApps:YES];
    NSAlert *a = [[NSAlert alloc] init];
    a.messageText = @(title);
    a.informativeText = @(body);
    [a addButtonWithTitle:@(ok)];
    if (cancel) [a addButtonWithTitle:@(cancel)];
    return [a runModal] == NSAlertFirstButtonReturn;
}

int ssmtSymbol(const char *name, double points, double r, double g, double b, double a, unsigned char *out, int px) {
    NSImage *img = [NSImage imageWithSystemSymbolName:@(name) accessibilityDescription:nil];
    if (!img) return 0;
    NSColor *color = [NSColor colorWithSRGBRed:r green:g blue:b alpha:a];
    img = [img imageWithSymbolConfiguration:[[NSImageSymbolConfiguration configurationWithPointSize:points weight:NSFontWeightRegular]
        configurationByApplyingConfiguration:[NSImageSymbolConfiguration configurationWithPaletteColors:@[color]]]];
    CGColorSpaceRef cs = CGColorSpaceCreateDeviceRGB();
    CGContextRef ctx = CGBitmapContextCreate(out, px, px, 8, px * 4, cs, kCGImageAlphaPremultipliedFirst | kCGBitmapByteOrder32Little);
    CGColorSpaceRelease(cs);
    if (!ctx) return 0;
    CGFloat scale = px / (points * 1.3); // the box is 1.3 × the point size; symbols are a little wider than tall
    NSSize s = NSMakeSize(img.size.width * scale, img.size.height * scale);
    NSGraphicsContext *gc = [NSGraphicsContext graphicsContextWithCGContext:ctx flipped:NO];
    [NSGraphicsContext saveGraphicsState];
    NSGraphicsContext.currentContext = gc;
    [img drawInRect:NSMakeRect((px - s.width) / 2, (px - s.height) / 2, s.width, s.height) fromRect:NSZeroRect
          operation:NSCompositingOperationSourceOver fraction:1];
    [NSGraphicsContext restoreGraphicsState];
    CGContextRelease(ctx);
    return 1;
}

