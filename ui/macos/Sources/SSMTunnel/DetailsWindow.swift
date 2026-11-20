import AppKit
import SwiftUI

/// The tunnel Details window (4.4): tunnel, instance and account sections plus common actions.
/// Native SwiftUI; a Name tag can only ever render as text (4.3).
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
    f.locale = L10n.locale
    f.unitsStyle = .short
    return f.localizedString(for: d, relativeTo: Date())
}

private func absolute(_ s: String?) -> String? {
    guard let d = parseDate(s), d.timeIntervalSince1970 > 0 else { return nil }
    let f = DateFormatter()
    f.locale = L10n.locale
    f.dateStyle = .medium
    f.timeStyle = .short
    return f.string(from: d)
}

/// The instance's page in the EC2 console. Just a fixed-format link: it doesn't go through the core and carries no
/// credentials; whether it opens depends on the user's own console sign-in in the browser.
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
    @ObservedObject private var lang = LanguageObserver.shared

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            header
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    section(L("details.section.tunnel")) { tunnelRows }
                    section(L("details.section.instance")) { instanceRows }
                    section(L("details.section.account")) { accountRows }
                }
            }
            footer
        }
        .padding(20)
        .frame(width: 480, height: 660)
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
            Text(shown.text.isEmpty ? L("state.disconnected") : shown.text).foregroundStyle(Color(nsColor: shown.color))
        }
    }

    @ViewBuilder var tunnelRows: some View {
        row(L("details.local_address"), "127.0.0.1:\(t.localPort)", mono: true, copy: true)
        row(L("details.remote_port"), String(v.remotePort), mono: true)
        if let u = v.osUser, !u.isEmpty { row(L(v.kind == "rdp" ? "details.rdp_user" : "details.os_user"), u, mono: true, copy: true) }
        row(L("details.idle"), v.idleTimeoutSeconds > 0 ? L("details.idle.after", ["duration": UI.duration(v.idleTimeoutSeconds)]) : L("details.idle.never"))
        if let k = relative(t.lastKeyPush) { row(L("details.last_key_push"), k) }
        if let r = t.reason, !r.isEmpty { row(L("details.end_reason"), L("msg.reason." + r)) }
        if let e = t.lastError {
            GridRow(alignment: .top) {
                label(L("details.last_error"))
                Text(e.full).font(.caption).foregroundStyle(.orange).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    @ViewBuilder var instanceRows: some View {
        row(L("details.instance_id"), v.target, mono: true, copy: true)
        if let d = v.detail {
            // Skip it when it equals the tunnel name (discovery names tunnels after the Name tag by default).
            if let n = d.name, !n.isEmpty, n != t.name { row(L("details.name_tag"), n, note: L("details.name_tag.note")) }
            if let ty = d.instanceType, !ty.isEmpty { row(L("details.instance_type"), [ty, d.architecture].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")) }
        }
        if let i = v.instance {
            if i.gone == true {
                row(L("details.ec2_state"), L("state.instance_gone"), color: .secondary)
            } else if let s = i.state, !s.isEmpty {
                row(L("details.ec2_state"), s, color: s == "running" ? .green : .secondary)
            }
            let platform = (i.platform ?? "").trimmingCharacters(in: .whitespaces)
            if !platform.isEmpty || !(v.detail?.platformDetails ?? "").isEmpty { row(L("details.platform"), platform.isEmpty ? v.detail?.platformDetails ?? "" : platform) }
        }
        if let d = v.detail {
            if let ip = d.privateIp, !ip.isEmpty { row(L("details.private_ip"), ip, mono: true, copy: true) }
            if let ip = d.publicIp, !ip.isEmpty { row(L("details.public_ip"), ip, mono: true, copy: true) }
            if let az = d.availabilityZone, !az.isEmpty { row(L("details.az"), az, mono: true) }
            if let l = absolute(d.launchTime) { row(L("details.launch_time"), l) }
            if let r = d.iamInstanceProfile, !r.isEmpty { row(L("details.instance_profile"), r, mono: true) }
        }
        if let i = v.instance {
            if i.registered == true {
                let agent = (i.agentVersion ?? "").isEmpty ? "" : " · agent \(i.agentVersion!)"
                row("SSM", (i.pingStatus ?? "?") + agent, color: i.pingStatus == "Online" ? .green : .orange,
                    note: i.oldAgent == true ? L("tunnel.old_agent") : nil)
                if let p = relative(v.detail?.lastPing) { row(L("details.last_ping"), p) }
            } else if i.gone != true {
                row("SSM", L("details.ssm.not_registered"), color: .red, note: L("details.ssm.not_registered.note"))
            }
        } else {
            GridRow { label(""); Text(L("details.not_queried")).font(.caption).foregroundStyle(.secondary) }
        }
    }

    @ViewBuilder var accountRows: some View {
        row(L("details.profile"), v.profile, mono: true)
        row(L("details.region"), UI.regionLabel(v.region))
        row(L("details.account_id"), v.accountId ?? L("details.account_id.after_sign_in"), mono: v.accountId != nil, copy: v.accountId != nil, color: v.accountId == nil ? .secondary : nil)
    }

    var footer: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                if model.refreshing { ProgressView().controlSize(.small) }
                if let e = model.error {
                    Text(e).font(.caption).foregroundStyle(.orange).lineLimit(2)
                } else {
                    Text(relative(v.checkedAt).map { L("details.checked_at", ["when": $0]) } ?? L("details.never_checked")).font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                Button(L("button.refresh")) { model.onRefresh?() }.disabled(model.refreshing)
            }
            HStack {
                if v.instance?.gone != true || running {
                    Button(L(running ? "tunnel.disconnect" : "tunnel.connect")) { model.onToggle?() }.keyboardShortcut(.defaultAction)
                }
                Button(L("details.copy_info")) { model.onCopyInfo?() }
                if v.kind == "ssh" { Button(L("details.forget_host_key")) { model.onForgetHostKey?() } }
                Spacer()
                if let url = consoleURL(region: v.region, instance: v.target) {
                    Link(destination: url) { Label(L("details.console"), systemImage: "arrow.up.forward.square") }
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
        Text(s).foregroundStyle(.secondary).frame(width: 110, alignment: .leading)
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
                            .buttonStyle(.borderless).help(L("button.copy"))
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
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 480, height: 660), styleMask: [.titled, .closable],
                              backing: .buffered, defer: false)
        window.title = L("details.title", ["name": model.view.tunnel.name])
        window.isReleasedWhenClosed = false
        super.init(window: window)
        window.delegate = self
        NotificationCenter.default.addObserver(forName: L10n.changed, object: nil, queue: .main) { [weak window, weak model] _ in
            guard let model else { return }
            window?.title = L("details.title", ["name": model.view.tunnel.name])
        }
        window.contentViewController = NSHostingController(rootView: DetailsWindowView(model: model))
        window.center()
    }

    required init?(coder: NSCoder) { fatalError() }

    func windowWillClose(_ notification: Notification) { onClose?() }
}
