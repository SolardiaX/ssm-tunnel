import AppKit
import SwiftUI

/// The About window: version, component status, diagnostics, third-party licenses.
/// Shows no account or instance IDs; diagnostics replace the home directory with ~ so they can go straight into an issue.
struct AboutInfo {
    var appVersion: String        // 0.3.0; 0.0.0 without a tag
    var fullVersion: String       // git describe, compared with the core's version
    var commit: String
    var coreVersion: String
    var pluginVersion: String?
    var testedVersion: String?
    var pluginPath: String
    var warnings: [Msg]
    var repoURL: URL?

    static func current(coreVersion: String, selfCheck: SelfCheck?) -> AboutInfo {
        let info = Bundle.main.infoDictionary ?? [:]
        let s = { (k: String) in (info[k] as? String) ?? "" }
        return AboutInfo(appVersion: s("CFBundleShortVersionString").isEmpty ? "0.0.0" : s("CFBundleShortVersionString"),
                         fullVersion: s("SSMTVersion"), commit: s("SSMTCommit").isEmpty ? "dev" : s("SSMTCommit"),
                         coreVersion: coreVersion, pluginVersion: selfCheck?.pluginVersion, testedVersion: selfCheck?.testedVersion,
                         pluginPath: selfCheck?.plugin ?? "", warnings: selfCheck?.warnings ?? [],
                         repoURL: URL(string: s("SSMTRepoURL")).flatMap { $0.scheme == "https" ? $0 : nil })
    }

    /// Whether the plugin is the bundled one or a locally installed one.
    var pluginBundled: Bool { !pluginPath.isEmpty && pluginPath.hasPrefix(Bundle.main.bundleURL.path + "/") }
    var pluginVerified: Bool { pluginVersion != nil && pluginVersion == testedVersion }
    /// The core ships inside the app, so versions should always match; they differ only when a core is swapped during development.
    var coreMatches: Bool { fullVersion.isEmpty || coreVersion.isEmpty || coreVersion == fullVersion }

    static var macOS: String {
        let v = ProcessInfo.processInfo.operatingSystemVersion
        var u = utsname()
        uname(&u)
        let arch = withUnsafeBytes(of: &u.machine) { String(cString: $0.bindMemory(to: CChar.self).baseAddress!) }
        return "\(v.majorVersion).\(v.minorVersion).\(v.patchVersion) · \(arch)"
    }

    /// Replaces the home directory with ~: the user name in a path is personal information too.
    static func tilde(_ path: String) -> String {
        let home = CoreClient.home.path
        return path.hasPrefix(home) ? "~" + path.dropFirst(home.count) : path
    }

    var pluginSource: String {
        pluginPath.isEmpty ? L("about.plugin.missing") : pluginBundled ? L("about.plugin.bundled") : L("about.plugin.local", ["path": Self.tilde(pluginPath)])
    }

    /// Diagnostics for an issue report. Always English, whatever the UI language, so maintainers can read them.
    func diagnostics(configPath: String) -> String {
        let source = pluginPath.isEmpty ? "not found" : pluginBundled ? "bundled" : "local: \(Self.tilde(pluginPath))"
        var lines = [
            "SSM Tunnel \(appVersion) (\(commit))",
            "core: \(coreVersion.isEmpty ? "unknown" : coreVersion)\(coreMatches ? "" : " (app is \(fullVersion))")",
            "session-manager-plugin: \(pluginVersion ?? "unknown")\(pluginVerified ? " (verified)" : " (verified: \(testedVersion ?? "?"))"), \(source)",
            "macOS: \(Self.macOS)",
            "UI language: \(L10n.language) (setting: \(L10n.preference))",
            "config: \(Self.tilde(configPath))",
            "logs: \(Self.tilde(CoreClient.logDir.path))",
        ]
        lines += warnings.map { "self-check: \(Self.tilde($0.english))" }
        return lines.joined(separator: "\n")
    }
}

struct AboutView: View {
    let info: AboutInfo
    let onCopy: () -> Void
    let onLogs: () -> Void
    let onLicenses: () -> Void
    @State private var copied = false
    @ObservedObject private var lang = LanguageObserver.shared

    var body: some View {
        VStack(spacing: 14) {
            Image(nsImage: NSApp.applicationIconImage).resizable().frame(width: 88, height: 88)
            VStack(spacing: 3) {
                Text("SSM Tunnel").font(.title2.weight(.semibold))
                Text(L("about.version", ["version": info.appVersion, "commit": info.commit])).font(.callout).foregroundStyle(.secondary).textSelection(.enabled)
            }
            Grid(alignment: .leading, horizontalSpacing: 14, verticalSpacing: 7) {
                GridRow {
                    Text("core").foregroundStyle(.secondary)
                    if info.coreMatches {
                        Text(L("about.core.matches"))
                    } else {
                        Text(L("about.core.mismatch", ["version": info.coreVersion])).foregroundStyle(.orange)
                    }
                }
                GridRow {
                    Text("session-manager-plugin").foregroundStyle(.secondary)
                    HStack(spacing: 6) {
                        Text(info.pluginVersion ?? L("about.unknown")).font(.body.monospacedDigit())
                        if info.pluginVerified {
                            Label(L("about.verified"), systemImage: "checkmark.seal.fill").labelStyle(.titleAndIcon).foregroundStyle(.green)
                        } else {
                            Label(L("about.unverified"), systemImage: "exclamationmark.triangle.fill").foregroundStyle(.orange)
                                .help(L("about.unverified.tip", ["version": info.testedVersion ?? "?"]))
                        }
                    }
                }
                GridRow {
                    Text("")
                    Text(info.pluginSource).font(.caption).foregroundStyle(info.pluginBundled ? Color.secondary : Color.orange)
                        .lineLimit(1).truncationMode(.middle).help(AboutInfo.tilde(info.pluginPath))
                }
                GridRow {
                    Text("macOS").foregroundStyle(.secondary)
                    Text(AboutInfo.macOS)
                }
            }
            .font(.callout)
            .padding(12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 8).fill(Color.primary.opacity(0.05)))

            HStack {
                Button(copied ? L("alert.copied") : L("about.copy_diagnostics")) {
                    onCopy()
                    copied = true
                    DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) { copied = false }
                }
                .help(L("about.copy_diagnostics.tip"))
                Button(L("menu.open_logs"), action: onLogs)
            }
            Text(L("about.privacy"))
                .font(.caption).foregroundStyle(.secondary).multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 14) {
                if let url = info.repoURL { Link(L("about.homepage"), destination: url) }
                Button(L("about.licenses"), action: onLicenses).buttonStyle(.link)
            }
            .font(.caption)
            Text("© ssm-tunnel contributors").font(.caption2).foregroundStyle(.tertiary)
        }
        .padding(24)
        .frame(width: 400)
    }
}

final class AboutWindowController: NSWindowController {
    convenience init(info: AboutInfo, configPath: String) {
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 400, height: 460), styleMask: [.titled, .closable],
                              backing: .buffered, defer: false)
        window.title = L("menu.about")
        window.isReleasedWhenClosed = false
        self.init(window: window)
        let view = AboutView(info: info,
                             onCopy: { UI.copy(info.diagnostics(configPath: configPath)) },
                             onLogs: { NSWorkspace.shared.open(CoreClient.logDir) },
                             onLicenses: { AboutWindowController.showLicenses() })
        window.contentViewController = NSHostingController(rootView: view)
        window.center()
        NotificationCenter.default.addObserver(forName: L10n.changed, object: nil, queue: .main) { [weak window] _ in
            window?.title = L("menu.about")
        }
    }

    /// Selects the license files in Finder: the app's own (Apache-2.0) with the notices of the Go modules in the core,
    /// and session-manager-plugin's (Apache-2.0) LICENSE, NOTICE and THIRD-PARTY.
    static func showLicenses() {
        let res = Bundle.main.bundleURL.appendingPathComponent("Contents/Resources")
        let files = (["LICENSE", "NOTICE", "THIRD-PARTY-NOTICES.txt"].map { res.appendingPathComponent("Licenses/" + $0) }
            + ["NOTICE", "LICENSE", "THIRD-PARTY"].map { res.appendingPathComponent("session-manager-plugin/" + $0) })
            .filter { FileManager.default.fileExists(atPath: $0.path) }
        if files.isEmpty {
            UI.inform(L("about.licenses_missing"), L("about.licenses_missing.body"))
        } else {
            NSWorkspace.shared.activateFileViewerSelecting(files)
        }
    }
}
