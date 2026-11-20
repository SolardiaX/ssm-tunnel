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

    /// 带颜色的 SF Symbol。fill 版的符号（checkmark.circle.fill 等）要给两种颜色，否则里面的对勾和底色同色，看起来就是一个实心圆点。
    static func symbol(_ name: String, _ color: NSColor) -> NSImage? {
        let colors: [NSColor] = name.hasSuffix(".fill") && name.contains(".circle") ? [.white, color] : [color]
        let cfg = NSImage.SymbolConfiguration(pointSize: 11, weight: .regular).applying(.init(paletteColors: colors))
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
        let color: NSColor = t.state == "connected" ? .systemGreen
            : t.state == "error" ? .systemOrange : (["idle", "server_idle"].contains(t.state) ? .systemYellow : .secondaryLabelColor)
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

    /// 文字在给定字体下的宽度，用来按实际内容算制表位：写死的制表位遇到长名字会被挤到下一个制表位甚至折成两行。
    static func width(_ s: String, _ font: NSFont) -> CGFloat {
        ceil((s as NSString).size(withAttributes: [.font: font]).width)
    }

    /// 各列的制表位：每列取这一列最宽的内容再加间距。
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

    /// region 的中文地名（AWS 控制台的叫法，去掉"亚太地区"之类的前缀）。不认识的返回 nil。
    static func regionName(_ region: String) -> String? {
        [
            "us-east-1": "弗吉尼亚北部", "us-east-2": "俄亥俄", "us-west-1": "加利福尼亚北部", "us-west-2": "俄勒冈",
            "ca-central-1": "加拿大中部", "ca-west-1": "卡尔加里", "mx-central-1": "墨西哥", "sa-east-1": "圣保罗",
            "eu-central-1": "法兰克福", "eu-central-2": "苏黎世", "eu-west-1": "爱尔兰", "eu-west-2": "伦敦",
            "eu-west-3": "巴黎", "eu-south-1": "米兰", "eu-south-2": "西班牙", "eu-north-1": "斯德哥尔摩",
            "ap-east-1": "香港", "ap-east-2": "台北", "ap-south-1": "孟买", "ap-south-2": "海得拉巴",
            "ap-northeast-1": "东京", "ap-northeast-2": "首尔", "ap-northeast-3": "大阪",
            "ap-southeast-1": "新加坡", "ap-southeast-2": "悉尼", "ap-southeast-3": "雅加达", "ap-southeast-4": "墨尔本",
            "ap-southeast-5": "马来西亚", "ap-southeast-7": "泰国", "me-south-1": "巴林", "me-central-1": "阿联酋",
            "il-central-1": "特拉维夫", "af-south-1": "开普敦", "cn-north-1": "北京", "cn-northwest-1": "宁夏",
            "us-gov-west-1": "GovCloud 美国西部", "us-gov-east-1": "GovCloud 美国东部",
        ][region]
    }

    /// "东京 · ap-northeast-1"；不认识的 region 只显示代码。
    static func regionLabel(_ region: String) -> String {
        regionName(region).map { "\($0) · \(region)" } ?? region
    }

    /// 菜单项前面的 SF Symbol 图标（macOS 26 的系统菜单普遍带图标）。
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
