import AppKit
import UniformTypeIdentifiers

/// 带闭包的菜单项。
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
    /// 菜单里的小标题（"账号"、"global · ap-northeast-1"）。
    static func header(_ text: String) -> NSMenuItem {
        let item = NSMenuItem()
        item.attributedTitle = NSAttributedString(string: text, attributes: [
            .font: NSFont.systemFont(ofSize: NSFont.smallSystemFontSize, weight: .semibold),
            .foregroundColor: NSColor.secondaryLabelColor,
        ])
        item.isEnabled = false
        return item
    }

    static func symbol(_ name: String, _ color: NSColor) -> NSImage? {
        let cfg = NSImage.SymbolConfiguration(pointSize: 11, weight: .regular).applying(.init(paletteColors: [color]))
        return NSImage(systemSymbolName: name, accessibilityDescription: nil)?.withSymbolConfiguration(cfg)
    }

    /// 状态图标（4.4）。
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

    static func stateText(_ t: TunnelStatus) -> String {
        switch t.state {
        case "connected": return t.active > 0 ? "\(t.active) 个连接" : "已连接"
        case "connecting": return "连接中…"
        case "retrying": return "重试中…"
        case "idle": return "已空闲断开"
        case "server_idle": return "服务端空闲断开"
        case "error": return "出错"
        case "no_access": return "无权连接"
        default: return ""
        }
    }

    /// 一行带制表位的菜单文字：名字加粗，其余等宽对齐。
    static func row(_ cols: [(String, NSFont, NSColor)], tabs: [CGFloat]) -> NSAttributedString {
        let p = NSMutableParagraphStyle()
        p.tabStops = tabs.map { NSTextTab(textAlignment: .left, location: $0) }
        let s = NSMutableAttributedString()
        for (i, c) in cols.enumerated() {
            if i > 0 { s.append(NSAttributedString(string: "\t")) }
            s.append(NSAttributedString(string: c.0, attributes: [.font: c.1, .foregroundColor: c.2, .paragraphStyle: p]))
        }
        return s
    }

    static let bold = NSFont.menuFont(ofSize: 0).withWeight(.semibold)
    static let mono = NSFont.monospacedSystemFont(ofSize: NSFont.systemFontSize - 1, weight: .regular)
    static let small = NSFont.systemFont(ofSize: NSFont.smallSystemFontSize)

    static func copy(_ s: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(s, forType: .string)
    }

    /// 确认框。会修改实例的操作必须先确认（第 7 节第 12 条）。
    static func confirm(_ title: String, _ body: String, ok: String = "确认") -> Bool {
        NSApp.activate(ignoringOtherApps: true)
        let a = NSAlert()
        a.messageText = title
        a.informativeText = body
        a.addButton(withTitle: ok)
        a.addButton(withTitle: "取消")
        return a.runModal() == .alertFirstButtonReturn
    }

    static func inform(_ title: String, _ body: String = "", style: NSAlert.Style = .informational) {
        NSApp.activate(ignoringOtherApps: true)
        let a = NSAlert()
        a.alertStyle = style
        a.messageText = title
        a.informativeText = body
        a.runModal()
    }

    /// 用默认的纯文本编辑器打开文件（配置文件、ssh_config）。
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
