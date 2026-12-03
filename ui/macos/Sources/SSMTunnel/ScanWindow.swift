import AppKit
import SwiftUI

/// Discovery confirmation (4.3): only appends the selected new instances and never changes existing tunnels.
/// Name tags are only display names and always appear next to the instance ID.
struct ScanView_: View {
    let scan: ScanView
    @State var selected: Set<String>
    /// Tunnels to remove: never preselected, removing is an explicit choice (4.3).
    @State var remove: Set<String> = []
    let onApply: (Set<String>, Set<String>) -> Void
    let onCancel: () -> Void
    let onScanAll: () -> Void

    init(scan: ScanView, onApply: @escaping (Set<String>, Set<String>) -> Void, onCancel: @escaping () -> Void, onScanAll: @escaping () -> Void) {
        self.scan = scan
        self.onApply = onApply
        self.onCancel = onCancel
        self.onScanAll = onScanAll
        _selected = State(initialValue: Set((scan.candidates ?? []).filter(\.writable).map(\.instanceId)))
    }

    var candidates: [Candidate] { scan.candidates ?? [] }
    @ObservedObject private var lang = LanguageObserver.shared

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(header).font(.headline)
            if let note = scan.regionNote {
                Text(note.full).font(.callout).foregroundStyle(.orange)
            }
            if let skipped = scan.skipped, !skipped.isEmpty {
                Text(L("scan.skipped", ["count": skipped.count, "regions": skipped]))
                    .font(.callout).foregroundStyle(.secondary)
            }
            ForEach((scan.failed ?? [:]).sorted(by: { $0.key < $1.key }), id: \.key) { r, e in
                Text(L("scan.region_failed", ["region": r, "error": e.full])).font(.callout).foregroundStyle(.red)
            }
            Text(L("scan.explain"))
                .font(.callout).foregroundStyle(.secondary)
            if let nr = scan.newRegions, !nr.isEmpty {
                Text(L("scan.new_regions", ["regions": nr, "profile": scan.profile]))
                    .font(.callout).foregroundStyle(.secondary)
            }
            Table(candidates) {
                TableColumn("") { c in
                    Toggle("", isOn: Binding(
                        get: { selected.contains(c.instanceId) },
                        set: { on in if on { selected.insert(c.instanceId) } else { selected.remove(c.instanceId) } }))
                        .disabled(!c.writable).labelsHidden()
                }.width(24)
                TableColumn(L("scan.col.name")) { c in Text(c.name ?? (c.label.isEmpty ? "—" : c.label)) }
                TableColumn(L("scan.col.instance_id")) { c in Text(c.instanceId).font(.system(.body, design: .monospaced)) }
                TableColumn(L("scan.col.region")) { c in Text(c.region ?? "") }
                TableColumn(L("scan.col.platform")) { c in Text(c.platform) }
                TableColumn(L("scan.col.port_user")) { c in
                    Text(c.remotePort.map { p in c.osUser.map { "\(p) · \($0)" } ?? "\(p)" } ?? "—")
                }
                TableColumn(L("scan.col.local_port")) { c in Text(c.localPort.map(String.init) ?? "—").font(.system(.body, design: .monospaced)) }
                TableColumn(L("scan.col.status")) { (c: Candidate) in
                    Text(statusText(c)).foregroundStyle(statusColor(c))
                }
            }
            .frame(minHeight: 220)
            let notes = candidates.flatMap { c in c.writable ? (c.notes ?? []).map { (c.name ?? c.instanceId) + L("detail.separator") + $0.full } : [] }
            ForEach(notes, id: \.self) { Text($0).font(.caption).foregroundStyle(.secondary) }
            if let gone = scan.goneTunnels, !gone.isEmpty {
                Divider()
                Text(L("scan.gone.header", ["count": gone.count])).font(.callout)
                ForEach(gone) { g in
                    Toggle(isOn: Binding(
                        get: { remove.contains(g.id) },
                        set: { on in if on { remove.insert(g.id) } else { remove.remove(g.id) } })) {
                        Text("\(g.name)  ").bold() + Text("\(g.target) · \(g.region) · :\(g.localPort)").font(.system(.body, design: .monospaced))
                    }
                }
            }
            Text(L("scan.account_level"))
                .font(.caption).foregroundStyle(.secondary)
            HStack {
                if scan.allRegions != true {
                    // With regions in the config only those are scanned; this finds instances in other regions (4.3).
                    Button(L("scan.scan_all"), action: onScanAll)
                }
                Spacer()
                Button(L("button.cancel"), action: onCancel).keyboardShortcut(.cancelAction)
                Button(applyLabel) { onApply(selected, remove) }
                    .keyboardShortcut(.defaultAction).disabled(selected.isEmpty && remove.isEmpty)
            }
        }
        .padding(20)
        .frame(minWidth: 940, minHeight: 400)
    }

    var applyLabel: String {
        if remove.isEmpty { return L(selected.count == 1 ? "scan.add.one" : "scan.add", ["count": selected.count]) }
        if selected.isEmpty { return L("scan.remove", ["count": remove.count]) }
        return L("scan.apply_both", ["add": selected.count, "remove": remove.count])
    }

    func statusText(_ c: Candidate) -> String {
        if let e = c.existing { return L("scan.existing", ["where": e]) }
        // A stopped instance has no PingStatus: show its note ("Stopped: ...") instead.
        return c.writable ? (c.pingStatus ?? c.notes?.first?.text ?? "") : (c.notes?.first?.text ?? "")
    }

    func statusColor(_ c: Candidate) -> Color {
        if c.existing != nil { return .secondary }
        if !c.writable { return .red }
        return c.pingStatus == "Online" ? .green : .secondary
    }

    var header: String {
        let regions = scan.regions ?? []
        let args: [String: Any] = ["regions": regions, "count": regions.count, "found": candidates.count, "new": candidates.filter(\.writable).count]
        return L(scan.allRegions == true ? "scan.header.all" : "scan.header", args)
    }
}

/// The scan window: opens right away with progress on "Refresh Instances", then shows the results (4.3).
final class ScanModel: ObservableObject {
    /// The progress text is a key plus args so it re-renders in a newly selected language.
    enum Phase { case scanning(String, [String: Any]), done(ScanView), failed(String) }
    @Published var phase: Phase = .scanning("scan.progress.auth", [:])
    let profile: String
    init(profile: String) { self.profile = profile }

    /// scan.progress from the core.
    func progress(_ p: ScanProgress) {
        guard case .scanning = phase else { return }
        switch p.stage {
        case "auth": phase = .scanning("scan.progress.auth", [:])
        case "regions": phase = .scanning("scan.progress.regions", [:])
        default:
            if p.total == 0 {
                phase = .scanning("scan.progress.scanning", [:])
            } else if let r = p.region {
                phase = .scanning("scan.progress.region_done", ["done": p.done, "total": p.total, "region": r])
            } else {
                phase = .scanning("scan.progress.count", ["done": p.done, "total": p.total])
            }
        }
    }
}

struct ScanWindowView: View {
    @ObservedObject var model: ScanModel
    let onApply: (ScanView, Set<String>, Set<String>) -> Void
    let onCancel: () -> Void
    let onScanAll: () -> Void
    @ObservedObject private var lang = LanguageObserver.shared

    var body: some View {
        switch model.phase {
        case .scanning(let key, let args):
            VStack(spacing: 14) {
                ProgressView()
                Text(L(key, args)).foregroundStyle(.secondary)
                Button(L("button.cancel"), action: onCancel).keyboardShortcut(.cancelAction)
            }
            .frame(minWidth: 940, minHeight: 400)
        case .failed(let msg):
            VStack(spacing: 14) {
                Image(systemName: "exclamationmark.triangle.fill").font(.largeTitle).foregroundStyle(.orange)
                Text(L("scan.failed")).font(.headline)
                Text(msg).foregroundStyle(.secondary).multilineTextAlignment(.center).textSelection(.enabled)
                Button(L("button.close"), action: onCancel).keyboardShortcut(.defaultAction)
            }
            .padding(40)
            .frame(minWidth: 940, minHeight: 400)
        case .done(let scan):
            ScanView_(scan: scan, onApply: { onApply(scan, $0, $1) }, onCancel: onCancel, onScanAll: onScanAll)
                .id(scan.scanId) // recompute the default selection for a new result
        }
    }
}

final class ScanWindowController: NSWindowController, NSWindowDelegate {
    let model: ScanModel
    /// The window was closed (canceled): results that arrive later are dropped.
    private(set) var closed = false

    init(profile: String, onApply: @escaping (ScanView, [String], [String]) -> Void, onScanAll: @escaping () -> Void) {
        model = ScanModel(profile: profile)
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 980, height: 480),
                              styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
        window.title = L("scan.title", ["profile": profile])
        window.isReleasedWhenClosed = false
        super.init(window: window)
        window.delegate = self
        NotificationCenter.default.addObserver(forName: L10n.changed, object: nil, queue: .main) { [weak window] _ in
            window?.title = L("scan.title", ["profile": profile])
        }
        let view = ScanWindowView(model: model,
                                  onApply: { [weak self] scan, sel, rm in self?.close(); onApply(scan, Array(sel), Array(rm)) },
                                  onCancel: { [weak self] in self?.close() },
                                  onScanAll: { [weak self] in
                                      self?.model.phase = .scanning("scan.progress.regions", [:])
                                      onScanAll()
                                  })
        window.contentViewController = NSHostingController(rootView: view)
        window.center()
    }

    required init?(coder: NSCoder) { fatalError() }

    func windowWillClose(_ notification: Notification) { closed = true }
}
