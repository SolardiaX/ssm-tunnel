import Foundation

// 与 docs/rpc-protocol.md 对应的数据结构。界面只显示这些数据，**拿不到任何凭证或 RDP 密码**（5.4）。

struct Snapshot: Decodable {
    var accounts: [Account]
    var tunnels: [TunnelStatus]
    var groups: [Group]
    var sshKey: KeyInfo?
    var config: ConfigInfo
    var autoLogin: Bool
    var plugin: String
}

struct Account: Decodable {
    var profile: String
    var kind: String
    var allowed: Bool
    var reason: String?
    var loggedIn: Bool
    var accountId: String?
    var expiresIn: String?
}

struct TunnelStatus: Decodable {
    var id: String
    var name: String
    var state: String
    var active: Int
    var localPort: Int
    var pluginPort: Int?
    var reason: String?
    var lastError: String?
    var rdpUser: String?
    var rdpReady: Bool?
}

struct Group: Decodable {
    var profile: String
    var region: String
    var tunnels: [String]
}

struct KeyInfo: Decodable {
    var path: String
    var fingerprint: String
    var publicKey: String
}

struct ConfigInfo: Decodable {
    var path: String
    var error: String?
}

struct SelfCheck: Decodable {
    var plugin: String
    var pluginVersion: String?
    var warnings: [String]?
}

struct StateResult: Decodable {
    var state: Snapshot
    var selfCheck: SelfCheck
}

struct InfoItem: Decodable {
    var key: String
    var label: String
    var value: String
    var note: String?
}

struct ConnectInfo: Decodable {
    var tunnel: String
    var profile: String
    var region: String
    var target: String
    var kind: String
    var items: [InfoItem]
    var remark: String?
    var warnings: [String]?
}

struct ScanView: Decodable {
    var scanId: String
    var profile: String
    var regions: [String]?
    var failed: [String: String]?
    var candidates: [Candidate]?
    var gone: [String]?
}

struct Candidate: Decodable, Identifiable {
    var id: String { instanceId }
    var instanceId: String
    var label: String
    var platform: String
    var pingStatus: String?
    var name: String?
    var remotePort: Int?
    var osUser: String?
    var localPort: Int?
    var writable: Bool
    var existing: String?
    var note: String?
}

struct HostKeyEntry: Decodable {
    var line: Int
    var host: String
    var keyType: String
}

struct HostKeyView: Decodable {
    var path: String
    var entries: [HostKeyEntry]
    var hashed: Int
    var skipped: [String: String]?
    var backup: String?
}

struct Confirmation: Decodable {
    var title: String
    var body: String
}

struct NotifyEvent: Decodable {
    var level: String
    var tunnel: String?
    var text: String
    var action: String?
}

struct Empty: Codable {}
