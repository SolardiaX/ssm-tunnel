import AppKit
import SwiftUI

/// One entry in the license viewer: a component, its SPDX license and the full texts.
struct LicenseComponent: Decodable, Identifiable, Hashable {
    var name: String
    var license: String
    var modules: [String]?
    var text: String
    var notice: String?
    var id: String { name }
}

/// The licenses shipped in the app: our own (Resources/Licenses/LICENSE, NOTICE), session-manager-plugin's
/// (Resources/session-manager-plugin), and the Go modules linked into the core (Resources/Licenses/components.json,
/// written by tools/gen-notices.py at build time). License texts are legal documents and are never translated.
enum Licenses {
    static let ourName = "SSM Tunnel"

    static var resources: URL? {
        let fm = FileManager.default
        let main = Bundle.main.bundleURL.appendingPathComponent("Contents/Resources")
        if fm.fileExists(atPath: main.appendingPathComponent("Licenses").path) { return main }
        #if DEBUG
        // swift run / self-tests: use the last packaged app in build/.
        let built = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
            .appendingPathComponent("../../../../build/SSM Tunnel.app/Contents/Resources").standardizedFileURL
        if fm.fileExists(atPath: built.appendingPathComponent("Licenses").path) { return built }
        #endif
        return nil
    }

    static func load() -> [LicenseComponent] {
        guard let res = resources else { return [] }
        let read = { (p: String) in try? String(contentsOf: res.appendingPathComponent(p), encoding: .utf8) }
        var out: [LicenseComponent] = []
        if let lic = read("Licenses/LICENSE") {
            out.append(LicenseComponent(name: ourName, license: "Apache-2.0", text: lic, notice: read("Licenses/NOTICE")))
        }
        if let lic = read("session-manager-plugin/LICENSE") {
            let notice = [read("session-manager-plugin/NOTICE"), read("session-manager-plugin/THIRD-PARTY")]
                .compactMap { $0 }.joined(separator: "\n\n")
            out.append(LicenseComponent(name: "session-manager-plugin", license: "Apache-2.0", text: lic, notice: notice))
        }
        if let data = read("Licenses/components.json")?.data(using: .utf8),
           let go = try? JSONDecoder().decode([LicenseComponent].self, from: data) {
            out += go
        }
        return out
    }
}

struct LicensesView: View {
    let components: [LicenseComponent]
    @State var selection: LicenseComponent.ID?
    @ObservedObject private var lang = LanguageObserver.shared

    var body: some View {
        if components.isEmpty {
            VStack(spacing: 8) {
                Text(L("about.licenses_missing")).font(.headline)
                Text(L("about.licenses_missing.body")).foregroundStyle(.secondary).multilineTextAlignment(.center)
            }
            .padding(30)
            .frame(width: 460, height: 200)
        } else {
            HSplitView {
                List(components, selection: $selection) { c in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(c.name).lineLimit(1).truncationMode(.middle)
                        Text(c.license).font(.caption).foregroundStyle(.secondary)
                    }
                    .padding(.vertical, 2)
                    .tag(c.id)
                }
                .frame(minWidth: 210, idealWidth: 230, maxWidth: 300)
                detail
                    .frame(minWidth: 420, maxWidth: .infinity, maxHeight: .infinity)
            }
            .frame(minWidth: 680, minHeight: 460)
        }
    }

    @ViewBuilder var detail: some View {
        if let c = components.first(where: { $0.id == selection }) ?? components.first {
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    Text(c.name).font(.title3.weight(.semibold))
                    Text(L("licenses.license", ["license": c.license])).foregroundStyle(.secondary)
                    if let mods = c.modules, !mods.isEmpty {
                        Text(L("licenses.modules")).font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                        Text(mods.joined(separator: "\n")).font(.caption.monospaced()).textSelection(.enabled)
                    }
                    if let n = c.notice, !n.isEmpty {
                        Text("NOTICE").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                        Text(n).font(.caption.monospaced()).textSelection(.enabled)
                    }
                    Text("LICENSE").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                    Text(c.text).font(.caption.monospaced()).textSelection(.enabled)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(16)
            }
        }
    }
}

final class LicensesWindowController: NSWindowController {
    static var shared: LicensesWindowController?

    /// Opens (or brings forward) the viewer, optionally selecting a component by name.
    static func show(select name: String? = nil) {
        let wc = shared ?? LicensesWindowController()
        shared = wc
        wc.select(name)
        NSApp.activate(ignoringOtherApps: true)
        wc.showWindow(nil)
    }

    private let components = Licenses.load()

    convenience init() {
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 760, height: 520),
                              styleMask: [.titled, .closable, .resizable], backing: .buffered, defer: false)
        window.title = L("licenses.title")
        window.isReleasedWhenClosed = false
        self.init(window: window)
        select(nil)
        window.center()
        NotificationCenter.default.addObserver(forName: L10n.changed, object: nil, queue: .main) { [weak window] _ in
            window?.title = L("licenses.title")
        }
    }

    func select(_ name: String?) {
        let id = name.flatMap { n in components.first { $0.name == n }?.id } ?? components.first?.id
        window?.contentViewController = NSHostingController(rootView: LicensesView(components: components, selection: id))
    }
}
