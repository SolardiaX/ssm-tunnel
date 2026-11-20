import Foundation

/// UI localization.
///
/// Strings live in `Resources/<lang>.lproj/Localizable.strings` under semantic keys (`menu.quit`) with named
/// placeholders (`{count}`). Messages from the core use the same format: the core sends `{key, args}` and never
/// prose (docs/rpc-protocol.md), so its keys are in the same tables. Lookup order: selected language, then English,
/// then the key itself.
///
/// The language follows the system by default and can be overridden in Settings. The override takes effect
/// immediately: we load the tables ourselves instead of relying on `AppleLanguages`, which needs a relaunch.
enum L10n {
    static let supported = ["en", "zh-Hans"]
    /// UserDefaults key: "system", "en" or "zh-Hans".
    static let defaultsKey = "language"
    static let changed = Notification.Name("SSMTLanguageChanged")

    private(set) static var language = "en"
    private static var table: [String: String] = [:]
    private static var english: [String: String] = [:]
    private static var loaded = false

    /// The user's choice: "system" or one of `supported`.
    static var preference: String {
        get {
            // Tests can force a language without touching the user's defaults.
            if let env = ProcessInfo.processInfo.environment["SSMT_UI_LANG"], !env.isEmpty { return env }
            return UserDefaults.standard.string(forKey: defaultsKey) ?? "system"
        }
        set {
            UserDefaults.standard.set(newValue, forKey: defaultsKey)
            // Also steer the system-provided strings (standard menus, panels) on the next launch.
            if supported.contains(newValue) {
                UserDefaults.standard.set([newValue], forKey: "AppleLanguages")
            } else {
                UserDefaults.standard.removeObject(forKey: "AppleLanguages")
            }
            apply(newValue)
        }
    }

    /// Switches the language without saving the choice (the self-test uses this directly).
    static func apply(_ pref: String) {
        load(pref)
        NotificationCenter.default.post(name: changed, object: nil)
    }

    /// The language the system would pick for this app among the ones we ship.
    static var systemLanguage: String {
        Bundle.preferredLocalizations(from: supported, forPreferences: Locale.preferredLanguages).first ?? "en"
    }

    static var locale: Locale { Locale(identifier: language) }

    static func reload() { load(preference) }

    private static func load(_ pref: String) {
        language = supported.contains(pref) ? pref : systemLanguage
        english = load(table: "en")
        table = language == "en" ? english : load(table: language)
        loaded = true
    }

    static func lookup(_ key: String) -> String? {
        if !loaded { reload() }
        return table[key] ?? english[key]
    }

    static func lookupEnglish(_ key: String) -> String? {
        if !loaded { reload() }
        return english[key]
    }

    private static func load(table lang: String) -> [String: String] {
        guard let dir = resources else { return [:] }
        let url = dir.appendingPathComponent("\(lang).lproj/Localizable.strings")
        return (NSDictionary(contentsOf: url) as? [String: String]) ?? [:]
    }

    /// The app bundle's Resources; for `swift run` / Xcode debugging, the source tree's Resources.
    private static var resources: URL? {
        let fm = FileManager.default
        if let r = Bundle.main.resourceURL, fm.fileExists(atPath: r.appendingPathComponent("en.lproj").path) { return r }
        if let p = ProcessInfo.processInfo.environment["SSMT_UI_RESOURCES"] { return URL(fileURLWithPath: p) }
        #if DEBUG
        let src = URL(fileURLWithPath: #filePath).deletingLastPathComponent()
            .appendingPathComponent("../../Resources").standardizedFileURL
        if fm.fileExists(atPath: src.appendingPathComponent("en.lproj").path) { return src }
        #endif
        return nil
    }

    /// Fills `{name}` placeholders. Lists are joined with the language's list separator.
    static func format(_ template: String, _ args: [String: Any]) -> String {
        guard !args.isEmpty, template.contains("{") else { return template }
        var out = template
        for (k, v) in args {
            out = out.replacingOccurrences(of: "{\(k)}", with: describe(v))
        }
        return out
    }

    static func describe(_ v: Any) -> String {
        switch v {
        case let s as String: return s
        case let a as [Any]: return a.map(describe).joined(separator: L("list.separator"))
        case let j as JSONValue: return j.description
        default: return "\(v)"
        }
    }
}

/// Localized string for `key`, with `{name}` placeholders filled from `args`.
func L(_ key: String, _ args: [String: Any] = [:]) -> String {
    L10n.format(L10n.lookup(key) ?? key, args)
}

/// A message argument: a JSON scalar, a list, or a nested message (rendered in place).
indirect enum JSONValue: Decodable, Equatable, CustomStringConvertible {
    case string(String), number(Double), bool(Bool), list([JSONValue]), msg(Msg), null

    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() { self = .null }
        else if let b = try? c.decode(Bool.self) { self = .bool(b) }
        else if let n = try? c.decode(Double.self) { self = .number(n) }
        else if let s = try? c.decode(String.self) { self = .string(s) }
        else if let l = try? c.decode([JSONValue].self) { self = .list(l) }
        else if let m = try? c.decode(Msg.self) { self = .msg(m) }
        else { self = .null }
    }

    var description: String {
        switch self {
        case .string(let s): return s
        case .number(let n): return n == n.rounded() && abs(n) < 1e15 ? String(Int64(n)) : String(n)
        case .bool(let b): return b ? "true" : "false"
        case .list(let l): return l.map(\.description).joined(separator: L("list.separator"))
        case .msg(let m): return m.full
        case .null: return ""
        }
    }
}

/// A message from the core: a stable key plus arguments (docs/rpc-protocol.md, "Messages").
/// The UI translates the key; unknown keys fall back to English, then to the key itself.
struct Msg: Decodable, Equatable {
    var key: String
    var args: [String: JSONValue]?

    /// The translated message without the free-form detail.
    var text: String {
        let template = L10n.lookup("msg." + key) ?? key
        return L10n.format(template, args ?? [:])
    }

    /// Untranslated detail (AWS SDK error etc.) that the template doesn't already include.
    var detail: String? {
        guard let e = args?["error"]?.description, !e.isEmpty else { return nil }
        let template = L10n.lookup("msg." + key) ?? key
        return template.contains("{error}") ? nil : e
    }

    /// Text and detail on one line, for tooltips and alerts.
    var full: String { detail.map { text + L("detail.separator") + $0 } ?? text }

    /// English text and detail, for diagnostics.
    var english: String {
        let template = L10n.lookupEnglish("msg." + key) ?? key
        let text = L10n.format(template, args ?? [:])
        guard let e = args?["error"]?.description, !e.isEmpty, !template.contains("{error}") else { return text }
        return text + ": " + e
    }
}

/// Errors the UI shows to the user: an RPC error carries a `Msg` in its data when the core has one.
extension Error {
    var userMessage: String {
        if let e = self as? RPCError { return e.msg?.full ?? e.message }
        return localizedDescription
    }
}

/// SwiftUI views observe this to re-render when the language changes.
final class LanguageObserver: ObservableObject {
    static let shared = LanguageObserver()
    @Published private(set) var language = L10n.language

    private init() {
        NotificationCenter.default.addObserver(forName: L10n.changed, object: nil, queue: .main) { [weak self] _ in
            self?.language = L10n.language
        }
    }
}
