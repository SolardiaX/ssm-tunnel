import AppKit
import SwiftUI

/// 隧道"详情"窗口（4.4）：隧道、实例、账号三块信息，加上常用操作。
/// 原生 SwiftUI 渲染，Name 标签只会显示成文字（4.3）。
final class DetailsModel: ObservableObject {
    @Published var view: DetailsView
    @Published var refreshing = false
    @Published var error: String?
    var onRefresh: (() -> Void)?
    var onToggle: (() -> Void)?
    var onCopyInfo: (() -> Void)?
    var onForgetHostKey: (() -> Void)?

    init(_ v: DetailsView) { view = v }
    var id: String { view.tunnel.id }
}

private func parseDate(_ s: String?) -> Date? {
    guard let s, !s.isEmpty else { return nil }
    let f = ISO8601DateFormatter()
    f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    return f.date(from: s) ?? ISO8601DateFormatter().date(from: s)
}

private func relative(_ s: String?) -> String? {
    guard let d = parseDate(s), d.timeIntervalSince1970 > 0 else { return nil }
    let f = RelativeDateTimeFormatter()
    f.unitsStyle = .short
    return f.localizedString(for: d, relativeTo: Date())
}

private func absolute(_ s: String?) -> String? {
    guard let d = parseDate(s), d.timeIntervalSince1970 > 0 else { return nil }
    return DateFormatter.localizedString(from: d, dateStyle: .medium, timeStyle: .short)
}

/// EC2 控制台里这台实例的页面。只是一个固定格式的链接，不经过 core、不带凭证；
/// 能不能看到取决于用户自己在浏览器里的控制台登录状态。
func consoleURL(region: String, instance: String) -> URL? {
    guard region.range(of: "^[a-z]{2}(-[a-z]+)+-[0-9]+$", options: .regularExpression) != nil,
          instance.range(of: "^i-[0-9a-f]{8,17}$", options: .regularExpression) != nil else { return nil }
    let host: String
    if region.hasPrefix("cn-") {
        host = "\(region).console.amazonaws.cn"
    } else if region.hasPrefix("us-gov-") {
        host = "console.amazonaws-us-gov.com"
    } else {
        host = "\(region).console.aws.amazon.com"
    }
    return URL(string: "https://\(host)/ec2/home?region=\(region)#InstanceDetails:instanceId=\(instance)")
}

struct DetailsWindowView: View {
    @ObservedObject var model: DetailsModel

    var v: DetailsView { model.view }
    var t: TunnelStatus { v.tunnel }
    var running: Bool { ["connected", "connecting", "retrying"].contains(t.state) }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            header
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    section("隧道") { tunnelRows }
                    section("实例") { instanceRows }
                    section("账号") { accountRows }
                }
            }
            footer
        }
        .padding(20)
        .frame(width: 460, height: 660)
    }

    var header: some View {
        let shown = UI.display(t)
        return HStack(spacing: 10) {
            if let img = shown.icon { Image(nsImage: img) }
            VStack(alignment: .leading, spacing: 2) {
                Text(t.name).font(.title3.weight(.semibold))
                Text("\(v.kind.uppercased()) · 127.0.0.1:\(String(t.localPort))").font(.callout.monospaced()).foregroundStyle(.secondary)
            }
            Spacer()
            Text(shown.text.isEmpty ? "未连接" : shown.text).foregroundStyle(Color(nsColor: shown.color))
        }
    }

    @ViewBuilder var tunnelRows: some View {
        row("本地地址", "127.0.0.1:\(t.localPort)", mono: true, copy: true)
        row("远程端口", String(v.remotePort), mono: true)
        if let u = v.osUser, !u.isEmpty { row(v.kind == "rdp" ? "RDP 用户" : "登录用户", u, mono: true, copy: true) }
        row("空闲断开", v.idleTimeoutSeconds > 0 ? "\(v.idleTimeoutSeconds) 秒没有连接时断开" : "不自动断开")
        if let k = relative(t.lastKeyPush) { row("最近推送公钥", k) }
        if let r = t.reason, !r.isEmpty { row("结束原因", r) }
        if let e = t.lastError, !e.isEmpty {
            GridRow(alignment: .top) {
                label("最近错误")
                Text(e).font(.caption).foregroundStyle(.orange).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    @ViewBuilder var instanceRows: some View {
        row("实例 ID", v.target, mono: true, copy: true)
        if let d = v.detail {
            // 和隧道名一样时（扫描时默认取 Name 标签当名字）就不重复显示
            if let n = d.name, !n.isEmpty, n != t.name { row("Name 标签", n, note: "只用于显示，连接始终以实例 ID 为准") }
            if let ty = d.instanceType, !ty.isEmpty { row("实例类型", [ty, d.architecture].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")) }
        }
        if let i = v.instance {
            if i.gone == true {
                row("EC2 状态", "实例已不存在", color: .secondary)
            } else if let s = i.state, !s.isEmpty {
                row("EC2 状态", s, color: s == "running" ? .green : .secondary)
            }
            let platform = (i.platform ?? "").trimmingCharacters(in: .whitespaces)
            if !platform.isEmpty || !(v.detail?.platformDetails ?? "").isEmpty { row("平台", platform.isEmpty ? v.detail?.platformDetails ?? "" : platform) }
        }
        if let d = v.detail {
            if let ip = d.privateIp, !ip.isEmpty { row("私有 IP", ip, mono: true, copy: true) }
            if let ip = d.publicIp, !ip.isEmpty { row("公有 IP", ip, mono: true, copy: true) }
            if let az = d.availabilityZone, !az.isEmpty { row("可用区", az, mono: true) }
            if let l = absolute(d.launchTime) { row("启动时间", l) }
            if let r = d.iamInstanceProfile, !r.isEmpty { row("实例配置文件", r, mono: true) }
        }
        if let i = v.instance {
            if i.registered == true {
                let agent = (i.agentVersion ?? "").isEmpty ? "" : " · agent \(i.agentVersion!)"
                row("SSM", (i.pingStatus ?? "?") + agent, color: i.pingStatus == "Online" ? .green : .orange,
                    note: i.oldAgent == true ? "agent 低于 3.0.222，同时只支持一条连接" : nil)
                if let p = relative(v.detail?.lastPing) { row("最后心跳", p) }
            } else if i.gone != true {
                row("SSM", "未注册", color: .red, note: "实例上的 SSM Agent 没有运行，或者实例角色缺少 SSM 权限")
            }
        } else {
            GridRow { label(""); Text("还没有查询过实例信息，点下面的\"刷新\"").font(.caption).foregroundStyle(.secondary) }
        }
    }

    @ViewBuilder var accountRows: some View {
        row("Profile", v.profile, mono: true)
        row("Region", UI.regionLabel(v.region))
        row("账号 ID", v.accountId ?? "登录后显示", mono: v.accountId != nil, copy: v.accountId != nil, color: v.accountId == nil ? .secondary : nil)
    }

    var footer: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                if model.refreshing { ProgressView().controlSize(.small) }
                if let e = model.error {
                    Text(e).font(.caption).foregroundStyle(.orange).lineLimit(2)
                } else {
                    Text(relative(v.checkedAt).map { "实例信息查询于 \($0)" } ?? "实例信息还没有查询过").font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                Button("刷新") { model.onRefresh?() }.disabled(model.refreshing)
            }
            HStack {
                if v.instance?.gone != true || running {
                    Button(running ? "断开" : "连接") { model.onToggle?() }.keyboardShortcut(.defaultAction)
                }
                Button("复制连接信息") { model.onCopyInfo?() }
                if v.kind == "ssh" { Button("清除主机密钥记录") { model.onForgetHostKey?() } }
                Spacer()
                if let url = consoleURL(region: v.region, instance: v.target) {
                    Link(destination: url) { Label("AWS 控制台", systemImage: "arrow.up.forward.square") }
                }
            }
        }
    }

    func section<C: View>(_ title: String, @ViewBuilder _ content: () -> C) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(title).font(.caption.weight(.semibold)).foregroundStyle(.secondary)
            Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 14, verticalSpacing: 6) { content() }
                .padding(12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(RoundedRectangle(cornerRadius: 8).fill(Color.primary.opacity(0.05)))
        }
    }

    func label(_ s: String) -> some View {
        Text(s).foregroundStyle(.secondary).frame(width: 88, alignment: .leading)
    }

    @ViewBuilder
    func row(_ k: String, _ value: String, mono: Bool = false, copy: Bool = false, color: Color? = nil, note: String? = nil) -> some View {
        GridRow {
            label(k)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(value).font(mono ? .callout.monospaced() : .callout).foregroundStyle(color ?? .primary)
                        .textSelection(.enabled).lineLimit(1).truncationMode(.middle)
                    if copy {
                        Button { UI.copy(value) } label: { Image(systemName: "doc.on.doc") }
                            .buttonStyle(.borderless).help("复制")
                    }
                }
                if let note { Text(note).font(.caption).foregroundStyle(.secondary) }
            }
        }
        .font(.callout)
    }
}

final class DetailsWindowController: NSWindowController, NSWindowDelegate {
    let model: DetailsModel
    var onClose: (() -> Void)?

    init(model: DetailsModel) {
        self.model = model
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 460, height: 660), styleMask: [.titled, .closable],
                              backing: .buffered, defer: false)
        window.title = "\(model.view.tunnel.name) · 详情"
        window.isReleasedWhenClosed = false
        super.init(window: window)
        window.delegate = self
        window.contentViewController = NSHostingController(rootView: DetailsWindowView(model: model))
        window.center()
    }

    required init?(coder: NSCoder) { fatalError() }

    func windowWillClose(_ notification: Notification) { onClose?() }
}
