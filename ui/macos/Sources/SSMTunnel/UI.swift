import AppKit
import UniformTypeIdentifiers

/// A menu item backed by a closure.
final class ActionItem: NSMenuItem {
    private var handler: (() -> Void)?

    convenience init(_ title: String, key: String = "", _ handler: (() -> Void)?) {
        self.init(title: title, action: handler == nil ? nil : #selector(fire), keyEquivalent: key)
        self.handler = handler
        self.target = self
        if handler == nil { isEnabled = false }
    }

    @objc private func fire() { handler?() }
}

enum UI {
    /// A small section title inside a menu ("Key", "ssh_config").
    static func header(_ text: String) -> NSMenuItem {
        let item = NSMenuItem()
        item.attributedTitle = NSAttributedString(string: text, attributes: [
            .font: NSFont.systemFont(ofSize: NSFont.smallSystemFontSize, weight: .semibold),
            .foregroundColor: NSColor.secondaryLabelColor,
        ])
        item.isEnabled = false
        return item
    }

    /// A colored SF Symbol. `.fill` circle and triangle symbols (checkmark.circle.fill etc.) need two palette colors, otherwise the
    /// glyph and its background share one color and the icon looks like a solid dot.
    static func symbol(_ name: String, _ color: NSColor) -> NSImage? {
        let colors: [NSColor] = name.hasSuffix(".fill") && (name.contains(".circle") || name.contains(".triangle")) ? [.white, color] : [color]
        let cfg = NSImage.SymbolConfiguration(pointSize: 11, weight: .regular).applying(.init(paletteColors: colors))
        return NSImage(systemSymbolName: name, accessibilityDescription: nil)?.withSymbolConfiguration(cfg)
    }

    /// State icon (4.4).
    static func stateIcon(_ state: String) -> NSImage? {
        switch state {
        case "connected": return symbol("circle.fill", .systemGreen)
        case "connecting", "retrying": return symbol("arrow.triangle.2.circlepath", .systemBlue)
        case "idle", "server_idle": return symbol("circle.dotted", .systemYellow)
        case "error": return symbol("exclamationmark.triangle.fill", .systemOrange)
        case "no_access": return symbol("nosign", .systemGray)
        default: return symbol("circle", .secondaryLabelColor)
        }
    }

    /// Icon and text for a tunnel row (4.4). A running tunnel shows its own state; otherwise instance problems come
    /// first: gone > stopped > not registered with SSM > offline > the tunnel's own state (no access, idle, error…).
    static func display(_ t: TunnelStatus) -> (icon: NSImage?, text: String, color: NSColor, dim: Bool) {
        let running = ["connected", "connecting", "retrying"].contains(t.state)
        if !running, let i = t.instance {
            if i.gone == true { return (symbol("nosign", .tertiaryLabelColor), L("state.instance_gone"), .tertiaryLabelColor, true) }
            if i.state == "stopped" { return (symbol("slash.circle", .systemGray), L("state.instance_stopped"), .secondaryLabelColor, true) }
            if i.state == "stopping" { return (symbol("slash.circle", .systemGray), L("state.instance_stopping"), .secondaryLabelColor, true) }
            if i.registered == false { return (symbol("exclamationmark.triangle.fill", .systemOrange), L("state.not_registered"), .systemRed, false) }
            if let p = i.pingStatus, p != "Online" { return (symbol("slash.circle", .systemGray), L("state.instance_offline"), .secondaryLabelColor, true) }
        }
        let color: NSColor = t.state == "connected" ? connectedText
            : t.state == "error" ? .systemOrange : (["idle", "server_idle"].contains(t.state) ? idleText : .secondaryLabelColor)
        return (stateIcon(t.state), stateText(t), color, t.state == "no_access")
    }

    /// Warn before connecting to an offline or unregistered instance (PingStatus is cached, so offer "Connect Anyway", 4.5).
    static func offlineReason(_ t: TunnelStatus) -> String? {
        guard let i = t.instance, i.gone != true else { return nil }
        if i.state == "stopped" { return L("offline.stopped") }
        if i.registered == false { return L("offline.not_registered") }
        if let p = i.pingStatus, p != "Online" { return L("offline.ping", ["status": p]) }
        return nil
    }

    /// An AWS sign-in page over https (the same rule as auth.TrustedSSOPage in the core).
    static func trustedSSOPage(_ url: URL) -> Bool {
        guard url.scheme == "https", url.user == nil, let host = url.host?.lowercased() else { return false }
        return [".amazonaws.com", ".amazonaws.com.cn", ".awsapps.com", ".awsapps.cn", ".amazonaws-us-gov.com", ".signin.aws"]
            .contains { host.hasSuffix($0) }
    }

    /// Starting a stopped instance changes an AWS resource, so it is confirmed every time (4.5; section 7, rule 12).
    static func confirmStart(_ t: TunnelStatus) -> Bool {
        confirm(L("start.confirm", ["name": t.name]), L("start.confirm.body"), ok: L("button.start_and_connect"))
    }

    /// "The instance is offline. Connect anyway?" PingStatus is cached by SSM; the instance may be reachable (4.5).
    static func confirmOffline(_ why: String) -> Bool {
        confirm(L("offline.confirm", ["why": why]), L("offline.confirm.body"), ok: L("button.connect_anyway"))
    }

    static func stateText(_ t: TunnelStatus) -> String {
        switch t.state {
        case "connected": return t.active > 0 ? L(t.active == 1 ? "state.connections.one" : "state.connections", ["count": t.active]) : L("state.connected")
        case "connecting": return L(t.starting == true ? "state.starting_instance" : "state.connecting")
        case "retrying": return L("state.retrying")
        case "idle": return L("state.idle")
        case "server_idle": return L("state.server_idle")
        case "error": return L("state.error")
        case "no_access": return L("state.no_access")
        default: return ""
        }
    }

    /// Text color for idle disconnects. The system yellow reads well on dark menus but has about 1.5:1 contrast on light
    /// ones, so light appearances get a darker amber (about 5:1). The icon keeps the system yellow.
    static let idleText = NSColor(name: "SSMTIdleText") { a in
        a.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? .systemYellow : NSColor(srgbRed: 0x8A / 255.0, green: 0x65 / 255.0, blue: 0, alpha: 1)
    }

    /// Connected status text: the system green is as faint as the yellow on light menus (about 2:1), so the same treatment.
    static let connectedText = NSColor(name: "SSMTConnectedText") { a in
        a.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? .systemGreen : NSColor(srgbRed: 0x1F / 255.0, green: 0x7A / 255.0, blue: 0x34 / 255.0, alpha: 1)
    }

    /// A duration for people, in the UI language ("30 minutes", "1 hour, 30 minutes").
    static func duration(_ seconds: Int) -> String {
        let f = DateComponentsFormatter()
        var cal = Calendar.current
        cal.locale = L10n.locale
        f.calendar = cal
        f.unitsStyle = .full
        f.allowedUnits = [.day, .hour, .minute, .second]
        f.maximumUnitCount = 2
        return f.string(from: TimeInterval(seconds)) ?? "\(seconds) s"
    }

    /// A menu row with tab stops: the name in bold, the rest aligned in columns.
    static func row(_ cols: [(String, NSFont, NSColor)], tabs: [CGFloat]) -> NSAttributedString {
        let p = NSMutableParagraphStyle()
        p.tabStops = tabs.map { NSTextTab(textAlignment: .left, location: $0) }
        let s = NSMutableAttributedString()
        for (i, c) in cols.enumerated() {
            if i > 0 { s.append(NSAttributedString(string: "\t")) }
            s.append(NSAttributedString(string: c.0, attributes: [.font: c.1, .foregroundColor: c.2, .paragraphStyle: p]))
        }
        s.addAttribute(.paragraphStyle, value: p, range: NSRange(location: 0, length: s.length))
        return s
    }

    /// Width of the text in a font. Tab stops are computed from the actual content: fixed stops push long names to
    /// the next stop or even wrap the row onto two lines.
    static func width(_ s: String, _ font: NSFont) -> CGFloat {
        ceil((s as NSString).size(withAttributes: [.font: font]).width)
    }

    /// Tab stops per column: the widest content of the column plus a gap.
    static func tabs(_ columns: [[(String, NSFont)]], gap: CGFloat = 16, min: CGFloat = 60) -> [CGFloat] {
        var x: CGFloat = 0
        var out: [CGFloat] = []
        for col in columns {
            x += max(min, col.map { width($0.0, $0.1) }.max() ?? 0) + gap
            out.append(x)
        }
        return out
    }

    static let bold = NSFont.menuFont(ofSize: 0).withWeight(.semibold)
    static let mono = NSFont.monospacedSystemFont(ofSize: NSFont.systemFontSize - 1, weight: .regular)
    static let small = NSFont.systemFont(ofSize: NSFont.smallSystemFontSize)

    /// Terminal-style display width: East Asian wide characters count as two columns (for aligned copied text).
    static func displayWidth(_ s: String) -> Int {
        s.unicodeScalars.reduce(0) { n, u in
            let v = u.value
            let wide = (0x1100...0x115F).contains(v) || (0x2E80...0xA4CF).contains(v) || (0xAC00...0xD7A3).contains(v)
                || (0xF900...0xFAFF).contains(v) || (0xFE30...0xFE4F).contains(v) || (0xFF00...0xFF60).contains(v) || (0xFFE0...0xFFE6).contains(v)
            return n + (wide ? 2 : 1)
        }
    }

    /// "3h left" / "45m left" from an RFC 3339 expiry; nil when unknown.
    static func expiresIn(_ at: String?) -> String? {
        guard let at, let d = ISO8601DateFormatter().date(from: at) else { return nil }
        let s = d.timeIntervalSinceNow
        if s <= 0 { return L("account.expired") }
        if s < 3600 { return L("account.expires_minutes", ["n": max(1, Int(s / 60))]) }
        return L("account.expires_hours", ["n": Int(s / 3600)])
    }

    static func copy(_ s: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(s, forType: .string)
    }

    /// Confirmation dialog. Anything that modifies an instance must be confirmed first (section 7, item 12).
    static func confirm(_ title: String, _ body: String, ok: String = L("button.confirm")) -> Bool {
        NSApp.activate(ignoringOtherApps: true)
        let a = NSAlert()
        a.messageText = title
        a.informativeText = body
        a.addButton(withTitle: ok)
        a.addButton(withTitle: L("button.cancel"))
        return a.runModal() == .alertFirstButtonReturn
    }

    /// A two-button dialog: true for the first button, false for the second.
    static func confirm(_ title: String, _ body: String, ok: String, other: String) -> Bool {
        NSApp.activate(ignoringOtherApps: true)
        let a = NSAlert()
        a.messageText = title
        a.informativeText = body
        a.addButton(withTitle: ok)
        a.addButton(withTitle: other)
        return a.runModal() == .alertFirstButtonReturn
    }

    /// Shortens long text to one menu line (the full text goes into a tooltip or dialog).
    static func short(_ s: String, _ max: Int = 28) -> String {
        let line = s.split(separator: "\n").first.map(String.init) ?? s
        if line.count <= max { return line }
        // Too long: prefer cutting at the first clause break.
        if let cut = line.firstIndex(where: { "，。；：（(;:".contains($0) }), line.distance(from: line.startIndex, to: cut) <= max, line.distance(from: line.startIndex, to: cut) >= 6 {
            return String(line[..<cut]) + "…"
        }
        return line.count > max ? String(line.prefix(max)) + "…" : line
    }

    /// The region's place name as the AWS console calls it ("Tokyo"), or nil for regions we don't know.
    static func regionName(_ region: String) -> String? {
        L10n.lookup("region." + region)
    }

    /// "Tokyo · ap-northeast-1"; unknown regions show only the code.
    static func regionLabel(_ region: String) -> String {
        regionName(region).map { "\($0) · \(region)" } ?? region
    }

    /// SF Symbol icon in front of a menu item (macOS 26 system menus generally have them).
    static func icon(_ name: String) -> NSImage? {
        let img = NSImage(systemSymbolName: name, accessibilityDescription: nil)
        img?.isTemplate = true
        return img
    }

    static func inform(_ title: String, _ body: String = "", style: NSAlert.Style = .informational) {
        NSApp.activate(ignoringOtherApps: true)
        let a = NSAlert()
        a.alertStyle = style
        a.messageText = title
        a.informativeText = body
        a.runModal()
    }

    /// Opens a file (config, ssh_config) in the default plain-text editor.
    static func openInEditor(_ path: String) {
        let url = URL(fileURLWithPath: path)
        if let editor = NSWorkspace.shared.urlForApplication(toOpen: .plainText) {
            NSWorkspace.shared.open([url], withApplicationAt: editor, configuration: NSWorkspace.OpenConfiguration())
        } else {
            NSWorkspace.shared.open(url)
        }
    }
}

extension NSFont {
    func withWeight(_ w: NSFont.Weight) -> NSFont {
        NSFont.systemFont(ofSize: pointSize, weight: w)
    }
}
