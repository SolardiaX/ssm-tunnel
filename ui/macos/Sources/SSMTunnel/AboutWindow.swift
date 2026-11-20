import AppKit
import SwiftUI

/// "关于"窗口：版本、组件状态、诊断信息、第三方许可。
/// 不显示任何账号 ID、实例 ID；诊断信息里的路径把用户目录换成 ~，可以直接贴进 issue。
struct AboutInfo {
    var appVersion: String        // 0.3.0，没有 tag 时是 0.0.0
    var fullVersion: String       // git describe，和 core 的版本号对比用
    var commit: String
    var coreVersion: String
    var pluginVersion: String?
    var testedVersion: String?
    var pluginPath: String
    var warnings: [String]
    var repoURL: URL?

    static func current(coreVersion: String, selfCheck: SelfCheck?) -> AboutInfo {
        let info = Bundle.main.infoDictionary ?? [:]
        let s = { (k: String) in (info[k] as? String) ?? "" }
        return AboutInfo(appVersion: s("CFBundleShortVersionString").isEmpty ? "0.0.0" : s("CFBundleShortVersionString"),
                         fullVersion: s("SSMTVersion"), commit: s("SSMTCommit").isEmpty ? "开发构建" : s("SSMTCommit"),
                         coreVersion: coreVersion, pluginVersion: selfCheck?.pluginVersion, testedVersion: selfCheck?.testedVersion,
                         pluginPath: selfCheck?.plugin ?? "", warnings: selfCheck?.warnings ?? [],
                         repoURL: URL(string: s("SSMTRepoURL")).flatMap { $0.scheme == "https" ? $0 : nil })
    }

    /// plugin 是随 app 打包的，还是用了本机安装的。
    var pluginBundled: Bool { !pluginPath.isEmpty && pluginPath.hasPrefix(Bundle.main.bundleURL.path + "/") }
    var pluginVerified: Bool { pluginVersion != nil && pluginVersion == testedVersion }
    /// core 和 app 一起打包，版本应该总是一致；开发时单独换了 core 才会不一样。
    var coreMatches: Bool { fullVersion.isEmpty || coreVersion.isEmpty || coreVersion == fullVersion }

    static var macOS: String {
        let v = ProcessInfo.processInfo.operatingSystemVersion
        var u = utsname()
        uname(&u)
        let arch = withUnsafeBytes(of: &u.machine) { String(cString: $0.bindMemory(to: CChar.self).baseAddress!) }
        return "\(v.majorVersion).\(v.minorVersion).\(v.patchVersion) · \(arch)"
    }

    /// 把用户目录换成 ~：路径里的用户名也是个人信息。
    static func tilde(_ path: String) -> String {
        let home = CoreClient.home.path
        return path.hasPrefix(home) ? "~" + path.dropFirst(home.count) : path
    }

    var pluginSource: String {
        pluginPath.isEmpty ? "找不到" : pluginBundled ? "随 app 打包" : "本机安装：\(Self.tilde(pluginPath))"
    }

    /// 复制给 issue 用的诊断信息。
    func diagnostics(configPath: String) -> String {
        var lines = [
            "SSM Tunnel \(appVersion)（\(commit)）",
            "core: \(coreVersion.isEmpty ? "未知" : coreVersion)\(coreMatches ? "" : "（与 app 的 \(fullVersion) 不一致）")",
            "session-manager-plugin: \(pluginVersion ?? "未知")\(pluginVerified ? "（已验证）" : "（已验证的是 \(testedVersion ?? "?")）")，\(pluginSource)",
            "macOS: \(Self.macOS)",
            "配置文件: \(Self.tilde(configPath))",
            "日志目录: \(Self.tilde(CoreClient.logDir.path))",
        ]
        lines += warnings.map { "自检警告: \(Self.tilde($0))" }
        return lines.joined(separator: "\n")
    }
}

struct AboutView: View {
    let info: AboutInfo
    let onCopy: () -> Void
    let onLogs: () -> Void
    let onLicenses: () -> Void
    @State private var copied = false

    var body: some View {
        VStack(spacing: 14) {
            Image(nsImage: NSApp.applicationIconImage).resizable().frame(width: 88, height: 88)
            VStack(spacing: 3) {
                Text("SSM Tunnel").font(.title2.weight(.semibold))
                Text("版本 \(info.appVersion)（\(info.commit)）").font(.callout).foregroundStyle(.secondary).textSelection(.enabled)
            }
            Grid(alignment: .leading, horizontalSpacing: 14, verticalSpacing: 7) {
                GridRow {
                    Text("core").foregroundStyle(.secondary)
                    if info.coreMatches {
                        Text("与 app 同版本")
                    } else {
                        Text("\(info.coreVersion)，与 app 不一致").foregroundStyle(.orange)
                    }
                }
                GridRow {
                    Text("session-manager-plugin").foregroundStyle(.secondary)
                    HStack(spacing: 6) {
                        Text(info.pluginVersion ?? "未知").font(.body.monospacedDigit())
                        if info.pluginVerified {
                            Label("已验证", systemImage: "checkmark.seal.fill").labelStyle(.titleAndIcon).foregroundStyle(.green)
                        } else {
                            Label("未经验证", systemImage: "exclamationmark.triangle.fill").foregroundStyle(.orange)
                                .help("验证过的版本是 \(info.testedVersion ?? "?")")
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
                Button(copied ? "已复制" : "复制诊断信息") {
                    onCopy()
                    copied = true
                    DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) { copied = false }
                }
                .help("版本、系统、plugin 来源、配置和日志的位置、自检警告。不含账号 ID、实例 ID 或任何凭证")
                Button("打开日志目录", action: onLogs)
            }
            Text("凭证只从 ~/.aws 读取，和 aws CLI 共用；不上传任何数据。日志只存在本机，写入前已去掉凭证。")
                .font(.caption).foregroundStyle(.secondary).multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 14) {
                if let url = info.repoURL { Link("项目主页", destination: url) }
                Button("第三方许可", action: onLicenses).buttonStyle(.link)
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
        window.title = "关于 SSM Tunnel"
        window.isReleasedWhenClosed = false
        self.init(window: window)
        let view = AboutView(info: info,
                             onCopy: { UI.copy(info.diagnostics(configPath: configPath)) },
                             onLogs: { NSWorkspace.shared.open(CoreClient.logDir) },
                             onLicenses: { AboutWindowController.showLicenses() })
        window.contentViewController = NSHostingController(rootView: view)
        window.center()
    }

    /// session-manager-plugin 是 Apache-2.0：分发时附带它的 NOTICE、LICENSE，在 Finder 里选中给用户看。
    static func showLicenses() {
        let dir = Bundle.main.bundleURL.appendingPathComponent("Contents/Resources/session-manager-plugin")
        let files = ["NOTICE", "LICENSE", "THIRD-PARTY"].map { dir.appendingPathComponent($0) }
            .filter { FileManager.default.fileExists(atPath: $0.path) }
        if files.isEmpty {
            UI.inform("找不到许可文件", "开发构建可能没有附带；正式的 app 包里在 Contents/Resources/session-manager-plugin 下。")
        } else {
            NSWorkspace.shared.activateFileViewerSelecting(files)
        }
    }
}
