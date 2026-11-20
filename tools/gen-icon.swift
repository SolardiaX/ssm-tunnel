// Generates the macOS app icon ui/macos/Resources/AppIcon.icns.
// Usage: swift tools/gen-icon.swift ui/macos/Resources/AppIcon.icns   (PREVIEW=/tmp/icon.png also saves a 1024 preview)
// The artwork is drawn with CoreGraphics (the SF Symbols license does not allow use in app icons):
// a tunnel mouth in a dark blue rounded square, with a line running through the tunnel to a local port on the right.
import AppKit

func draw(_ px: Int) -> Data {
    let s = CGFloat(px)
    let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: px, pixelsHigh: px, bitsPerSample: 8,
                               samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB,
                               bytesPerRow: 0, bitsPerPixel: 0)!
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
    let g = NSGraphicsContext.current!.cgContext
    let u = s / 1024 // designed on a 1024 grid

    // macOS icon grid: 824x824 body, 100 margin on each side, corner radius about 185.
    let body = CGRect(x: 100 * u, y: 100 * u, width: 824 * u, height: 824 * u)
    let shape = CGPath(roundedRect: body, cornerWidth: 185 * u, cornerHeight: 185 * u, transform: nil)
    g.saveGState()
    g.setShadow(offset: CGSize(width: 0, height: -10 * u), blur: 28 * u, color: NSColor.black.withAlphaComponent(0.35).cgColor)
    g.addPath(shape); g.setFillColor(NSColor.black.cgColor); g.fillPath()
    g.restoreGState()
    g.saveGState()
    g.addPath(shape); g.clip()
    let bg = CGGradient(colorsSpace: CGColorSpaceCreateDeviceRGB(),
                        colors: [NSColor(srgbRed: 0.16, green: 0.36, blue: 0.62, alpha: 1).cgColor,
                                 NSColor(srgbRed: 0.05, green: 0.13, blue: 0.27, alpha: 1).cgColor] as CFArray,
                        locations: [0, 1])!
    g.drawLinearGradient(bg, start: CGPoint(x: 0, y: body.maxY), end: CGPoint(x: 0, y: body.minY), options: [])

    // Tunnel mouth: two straight walls with a semicircular arch and a ground line below.
    let cx = 430 * u, ground = 300 * u, wall = 200 * u, r = 200 * u
    let arch = CGMutablePath()
    arch.move(to: CGPoint(x: cx - r, y: ground))
    arch.addLine(to: CGPoint(x: cx - r, y: ground + wall))
    arch.addArc(center: CGPoint(x: cx, y: ground + wall), radius: r, startAngle: .pi, endAngle: 0, clockwise: true)
    arch.addLine(to: CGPoint(x: cx + r, y: ground))
    g.addPath(arch); g.setFillColor(NSColor(srgbRed: 0.02, green: 0.06, blue: 0.14, alpha: 0.9).cgColor); g.fillPath()
    let light = NSColor(srgbRed: 0.86, green: 0.92, blue: 1, alpha: 1).cgColor
    g.addPath(arch); g.setStrokeColor(light)
    g.setLineWidth(44 * u); g.setLineCap(.butt); g.setLineJoin(.round); g.strokePath()
    g.setLineCap(.round)
    g.move(to: CGPoint(x: 190 * u, y: ground)); g.addLine(to: CGPoint(x: 834 * u, y: ground))
    g.setLineWidth(30 * u); g.strokePath()

    // The line coming out of the tunnel, ending in the local port on the right.
    let y = 470 * u
    let amber = NSColor(srgbRed: 1, green: 0.74, blue: 0.24, alpha: 1).cgColor
    g.setStrokeColor(amber); g.setLineWidth(36 * u); g.setLineCap(.round)
    g.setLineDash(phase: 0, lengths: [0.1 * u, 66 * u])
    g.move(to: CGPoint(x: 330 * u, y: y)); g.addLine(to: CGPoint(x: 690 * u, y: y)); g.strokePath()
    g.setLineDash(phase: 0, lengths: [])
    g.setFillColor(amber)
    g.fillEllipse(in: CGRect(x: 704 * u, y: y - 70 * u, width: 140 * u, height: 140 * u))
    g.setFillColor(NSColor(srgbRed: 0.05, green: 0.13, blue: 0.27, alpha: 1).cgColor)
    g.fillEllipse(in: CGRect(x: 744 * u, y: y - 30 * u, width: 60 * u, height: 60 * u))
    g.restoreGState()

    NSGraphicsContext.restoreGraphicsState()
    return rep.representation(using: .png, properties: [:])!
}

let out = URL(fileURLWithPath: CommandLine.arguments.count > 1 ? CommandLine.arguments[1] : "AppIcon.icns")
let set = FileManager.default.temporaryDirectory.appendingPathComponent("AppIcon-\(getpid()).iconset")
try? FileManager.default.removeItem(at: set)
try FileManager.default.createDirectory(at: set, withIntermediateDirectories: true)
for base in [16, 32, 128, 256, 512] {
    try draw(base).write(to: set.appendingPathComponent("icon_\(base)x\(base).png"))
    try draw(base * 2).write(to: set.appendingPathComponent("icon_\(base)x\(base)@2x.png"))
}
let p = Process()
p.executableURL = URL(fileURLWithPath: "/usr/bin/iconutil")
p.arguments = ["-c", "icns", set.path, "-o", out.path]
try p.run(); p.waitUntilExit()
if let preview = ProcessInfo.processInfo.environment["PREVIEW"] { try? draw(1024).write(to: URL(fileURLWithPath: preview)) }
try? FileManager.default.removeItem(at: set)
exit(p.terminationStatus)
