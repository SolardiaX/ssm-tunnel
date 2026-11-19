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
    /// 菜单里的小标题（"密钥"、"ssh_config"）。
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

    /// 菜单行的图标和文字（4.4）。隧道在运行时显示隧道状态；没在运行时，实例层面的问题优先：
    /// 已不存在 > 已停止 > 未注册到 SSM > 离线 > 隧道自己的状态（无权连接、空闲断开、出错……）。
    static func display(_ t: TunnelStatus) -> (icon: NSImage?, text: String, color: NSColor, dim: Bool) {
        let running = ["connected", "connecting", "retrying"].contains(t.state)
        if !running, let i = t.instance {
            if i.gone == true { return (symbol("nosign", .tertiaryLabelColor), "实例已不存在", .tertiaryLabelColor, true) }
            if i.state == "stopped" { return (symbol("slash.circle", .systemGray), "实例已停止", .secondaryLabelColor, true) }
            if i.registered == false { return (symbol("exclamationmark.triangle.fill", .systemOrange), "未注册到 SSM", .systemRed, false) }
            if let p = i.pingStatus, p != "Online" { return (symbol("slash.circle", .systemGray), "实例离线", .secondaryLabelColor, true) }
        }
        let color: NSColor = t.state == "error" ? .systemOrange : (["idle", "server_idle"].contains(t.state) ? .systemYellow : .secondaryLabelColor)
        return (stateIcon(t.state), stateText(t), color, t.state == "no_access")
    }

    /// 实例离线或未注册时，连接前要提醒（PingStatus 是缓存值，提供"仍然尝试连接"，4.5）。
    static func offlineReason(_ t: TunnelStatus) -> String? {
        guard let i = t.instance, i.gone != true else { return nil }
        if i.state == "stopped" { return "实例已停止" }
        if i.registered == false { return "实例没有注册到 SSM" }
        if let p = i.pingStatus, p != "Online" { return "实例的 SSM Agent 状态是 \(p)" }
        return nil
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
        s.addAttribute(.paragraphStyle, value: p, range: NSRange(location: 0, length: s.length))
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

    /// 两个按钮的弹窗：点第一个返回 true，第二个返回 false。
    static func confirm(_ title: String, _ body: String, ok: String, other: String) -> Bool {
        NSApp.activate(ignoringOtherApps: true)
        let a = NSAlert()
        a.messageText = title
        a.informativeText = body
        a.addButton(withTitle: ok)
        a.addButton(withTitle: other)
        return a.runModal() == .alertFirstButtonReturn
    }

    /// 菜单里的长文字截短到一行（完整内容放 tooltip 或弹窗）。
    static func short(_ s: String, _ max: Int = 28) -> String {
        let line = s.split(separator: "\n").first.map(String.init) ?? s
        // 优先在第一个句读处断开
        if let cut = line.firstIndex(where: { "，。；：（(".contains($0) }), line.distance(from: line.startIndex, to: cut) <= max, line.distance(from: line.startIndex, to: cut) >= 6 {
            return String(line[..<cut]) + "…"
        }
        return line.count > max ? String(line.prefix(max)) + "…" : line
    }

    /// region 的缩写，和 AZ ID 的前缀一致：ap-northeast-1 → apne1、us-east-2 → use2、eu-central-1 → euc1。
    static func regionCode(_ region: String) -> String {
        let dirs = ["northeast": "ne", "northwest": "nw", "southeast": "se", "southwest": "sw",
                    "north": "n", "south": "s", "east": "e", "west": "w", "central": "c"]
        let parts = region.split(separator: "-").map(String.init)
        guard parts.count == 3, let d = dirs[parts[1]] else { return region }
        return parts[0] + d + parts[2]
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
