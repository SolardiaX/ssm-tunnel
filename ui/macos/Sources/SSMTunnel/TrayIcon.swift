import AppKit

/// The menu bar icon, drawn in code as a template image so it follows the menu bar's appearance. It is the app icon's
/// motif reduced to one color: a tunnel mouth over a ground line, with a dotted line running out of it to a local port.
///
/// - idle: hollow port
/// - connected: filled port (at least one tunnel is up)
/// - working: the dots move along the line (signing in, scanning, connecting, retrying)
/// - copied: a check mark in place of the port, briefly, after something was copied
enum TrayIcon {
    enum State: Equatable { case idle, connected, working(phase: Int), copied }

    static let size = NSSize(width: 22, height: 16)

    static func image(_ state: State) -> NSImage {
        let img = NSImage(size: size, flipped: false) { _ in
            draw(state)
            return true
        }
        img.isTemplate = true
        img.accessibilityDescription = "SSM Tunnel"
        return img
    }

    private static func draw(_ state: State) {
        NSColor.black.set()
        // Tunnel mouth: walls and a semicircular arch, open at the bottom, standing on a ground line.
        let ground: CGFloat = 2.6, cx: CGFloat = 6, r: CGFloat = 4.4, wall: CGFloat = 3.4
        let arch = NSBezierPath()
        arch.move(to: NSPoint(x: cx - r, y: ground))
        arch.line(to: NSPoint(x: cx - r, y: ground + wall))
        arch.appendArc(withCenter: NSPoint(x: cx, y: ground + wall), radius: r, startAngle: 180, endAngle: 0, clockwise: true)
        arch.line(to: NSPoint(x: cx + r, y: ground))
        arch.lineWidth = 1.6
        arch.lineJoinStyle = .round
        arch.stroke()
        let floor = NSBezierPath()
        floor.move(to: NSPoint(x: 0.6, y: ground))
        floor.line(to: NSPoint(x: 11.4, y: ground))
        floor.lineWidth = 1.2
        floor.lineCapStyle = .round
        floor.stroke()

        // The line comes out of the tunnel (solid inside, through the right wall) and continues as dots to the port;
        // while working the dots move toward the port.
        let y: CGFloat = 5.6
        let inside = NSBezierPath()
        inside.move(to: NSPoint(x: cx - 1.6, y: y))
        inside.line(to: NSPoint(x: cx + r + 0.6, y: y))
        inside.lineWidth = 1.5
        inside.lineCapStyle = .round
        inside.stroke()
        let step: CGFloat = 2.2
        var shift: CGFloat = 0
        if case .working(let phase) = state { shift = CGFloat(phase % 3) * 0.6 }
        for i in 0..<2 {
            let x = 12.0 + CGFloat(i) * step + shift
            NSBezierPath(ovalIn: NSRect(x: x - 0.8, y: y - 0.8, width: 1.6, height: 1.6)).fill()
        }

        // The local port on the right.
        let port = NSRect(x: 16.6, y: y - 2.6, width: 5.2, height: 5.2)
        switch state {
        case .connected:
            NSBezierPath(ovalIn: port).fill()
        case .copied:
            let check = NSBezierPath()
            check.move(to: NSPoint(x: port.minX + 0.4, y: y))
            check.line(to: NSPoint(x: port.midX - 0.3, y: port.minY + 0.5))
            check.line(to: NSPoint(x: port.maxX - 0.8, y: port.maxY + 0.4))
            check.lineWidth = 1.6
            check.lineCapStyle = .round
            check.lineJoinStyle = .round
            check.stroke()
        default:
            let ring = NSBezierPath(ovalIn: port.insetBy(dx: 0.7, dy: 0.7))
            ring.lineWidth = 1.4
            ring.stroke()
        }
    }
}
