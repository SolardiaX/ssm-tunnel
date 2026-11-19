import AppKit
import SwiftUI

/// 实例发现确认框（4.3）：只追加勾选的新实例，不改动已有隧道。Name 标签只用作显示名，总是和实例 ID 一起显示。
struct ScanView_: View {
    let scan: ScanView
    @State var selected: Set<String>
    let onApply: (Set<String>) -> Void
    let onCancel: () -> Void
    let onScanAll: () -> Void

    init(scan: ScanView, onApply: @escaping (Set<String>) -> Void, onCancel: @escaping () -> Void, onScanAll: @escaping () -> Void) {
        self.scan = scan
        self.onApply = onApply
        self.onCancel = onCancel
        self.onScanAll = onScanAll
        _selected = State(initialValue: Set((scan.candidates ?? []).filter(\.writable).map(\.instanceId)))
    }

    var candidates: [Candidate] { scan.candidates ?? [] }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(header).font(.headline)
            if let note = scan.regionNote, !note.isEmpty {
                Text(note).font(.callout).foregroundStyle(.orange)
            }
            if let skipped = scan.skipped, !skipped.isEmpty {
                Text("跳过了 \(skipped.count) 个无权访问的 region（\(skipped.joined(separator: "、"))）")
                    .font(.callout).foregroundStyle(.secondary)
            }
            ForEach((scan.failed ?? [:]).sorted(by: { $0.key < $1.key }), id: \.key) { r, e in
                Text("\(r) 扫描失败：\(e)").font(.callout).foregroundStyle(.red)
            }
            Text("勾选的实例会追加到 config.yaml。已有隧道的端口和设置不会改动；Name 标签只用作显示名，连接始终以实例 ID 为准。")
                .font(.callout).foregroundStyle(.secondary)
            if let nr = scan.newRegions, !nr.isEmpty {
                Text("写入时会把 \(nr.joined(separator: "、")) 记进 \(scan.profile) 的 regions，以后刷新只扫配置里写的 region。")
                    .font(.callout).foregroundStyle(.secondary)
            }
            Table(candidates) {
                TableColumn("") { c in
                    Toggle("", isOn: Binding(
                        get: { selected.contains(c.instanceId) },
                        set: { on in if on { selected.insert(c.instanceId) } else { selected.remove(c.instanceId) } }))
                        .disabled(!c.writable).labelsHidden()
                }.width(24)
                TableColumn("显示名") { c in Text(c.name ?? (c.label.isEmpty ? "—" : c.label)) }
                TableColumn("实例 ID") { c in Text(c.instanceId).font(.system(.body, design: .monospaced)) }
                TableColumn("Region") { c in Text(c.region ?? "") }
                TableColumn("平台") { c in Text(c.platform) }
                TableColumn("远程端口 · 用户") { c in
                    Text(c.remotePort.map { p in c.osUser.map { "\(p) · \($0)" } ?? "\(p)" } ?? "—")
                }
                TableColumn("本地端口") { c in Text(c.localPort.map(String.init) ?? "—").font(.system(.body, design: .monospaced)) }
                TableColumn("状态") { c in
                    Text(c.existing.map { "已在 \($0) 中" } ?? (c.writable ? (c.pingStatus ?? "") : (c.note ?? "")))
                        .foregroundStyle(c.writable ? (c.pingStatus == "Online" ? .green : .secondary) : .secondary)
                }
            }
            .frame(minHeight: 220)
            let notes = candidates.compactMap { c in c.writable && c.note != nil && !(c.note!.isEmpty) ? "\(c.name ?? c.instanceId)：\(c.note!)" : nil }
            ForEach(notes, id: \.self) { Text($0).font(.caption).foregroundStyle(.secondary) }
            Text("实例发现是账号级的，列表里可能出现无权连接的实例——连接时才会知道。")
                .font(.caption).foregroundStyle(.secondary)
            HStack {
                if scan.allRegions != true {
                    // 配置里写了 regions 时只扫那几个；新实例开在别的 region 时用这个（4.3）。
                    Button("扫描全部 region", action: onScanAll)
                }
                Spacer()
                Button("取消", action: onCancel).keyboardShortcut(.cancelAction)
                Button("写入 \(selected.count) 台实例") { onApply(selected) }
                    .keyboardShortcut(.defaultAction).disabled(selected.isEmpty)
            }
        }
        .padding(20)
        .frame(minWidth: 940, minHeight: 400)
    }

    var header: String {
        let regions = scan.regions ?? []
        let scope = scan.allRegions == true ? "扫描了账号里所有已启用的 \(regions.count) 个 region" : "扫描了 \(regions.joined(separator: "、"))"
        return "\(scope)，发现 \(candidates.count) 台实例，其中 \(candidates.filter(\.writable).count) 台是新的"
    }
}

final class ScanWindowController: NSWindowController {
    convenience init(scan: ScanView, onApply: @escaping ([String]) -> Void, onScanAll: @escaping () -> Void) {
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 980, height: 480),
                              styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
        window.title = "实例发现 · \(scan.profile)"
        window.isReleasedWhenClosed = false
        self.init(window: window)
        let view = ScanView_(scan: scan,
                             onApply: { [weak self] sel in onApply(Array(sel)); self?.close() },
                             onCancel: { [weak self] in self?.close() },
                             onScanAll: { [weak self] in self?.close(); onScanAll() })
        window.contentViewController = NSHostingController(rootView: view)
        window.center()
    }
}
