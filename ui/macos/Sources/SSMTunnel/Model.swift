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

    // 列表缺失或为 null 时当作空列表：一个字段不合预期不能让整份快照解码失败（那样菜单就永远是空的）。
    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        accounts = try c.decodeIfPresent([Account].self, forKey: .accounts) ?? []
        tunnels = try c.decodeIfPresent([TunnelStatus].self, forKey: .tunnels) ?? []
        groups = try c.decodeIfPresent([Group].self, forKey: .groups) ?? []
        sshKey = try c.decodeIfPresent(KeyInfo.self, forKey: .sshKey)
        config = try c.decode(ConfigInfo.self, forKey: .config)
        autoLogin = try c.decodeIfPresent(Bool.self, forKey: .autoLogin) ?? false
        plugin = try c.decodeIfPresent(String.self, forKey: .plugin) ?? ""
    }

    private enum CodingKeys: String, CodingKey { case accounts, tunnels, groups, sshKey, config, autoLogin, plugin }
}

struct Account: Decodable {
    var profile: String
    var kind: String
    var allowed: Bool
    var reason: String?
    var loggedIn: Bool
    var accountId: String?
    var expiresIn: String?
    var inConfig: Bool?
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
    var lastKeyPush: String?
    var instance: InstanceInfo?
}

/// 实例的状态（4.4 的 ⊘ ⚠ ①）。PingStatus 是 SSM 的缓存值，只是提示，不是保证。
struct InstanceInfo: Decodable {
    var gone: Bool?
    var state: String?
    var registered: Bool?
    var pingStatus: String?
    var agentVersion: String?
    var oldAgent: Bool?
    var platform: String?
}

struct Group: Decodable {
    var profile: String
    var region: String
    var tunnels: [String]

    init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        profile = try c.decode(String.self, forKey: .profile)
        region = try c.decode(String.self, forKey: .region)
        tunnels = try c.decodeIfPresent([String].self, forKey: .tunnels) ?? []
    }

    private enum CodingKeys: String, CodingKey { case profile, region, tunnels }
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
    var testedVersion: String?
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

/// scan.progress 通知（4.3）。
struct ScanProgress: Decodable {
    var profile: String
    var stage: String
    var done: Int
    var total: Int
    var region: String?
}

struct ScanView: Decodable {
    var scanId: String
    var profile: String
    var regions: [String]?
    var allRegions: Bool?
    var skipped: [String]?
    var regionNote: String?
    var newRegions: [String]?
    var failed: [String: String]?
    var candidates: [Candidate]?
    var gone: [String]?
}

struct Candidate: Decodable, Identifiable {
    var id: String { instanceId }
    var instanceId: String
    var region: String?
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

/// tunnel.details 的结果（"详情"窗口）。不含任何凭证或密码。
struct DetailsView: Decodable {
    var tunnel: TunnelStatus
    var kind: String
    var profile: String
    var region: String
    var accountId: String?
    var target: String
    var remotePort: Int
    var osUser: String?
    var idleTimeoutSeconds: Int
    var instance: InstanceInfo?
    var detail: InstanceDetail?
    var checkedAt: String?
}

struct InstanceDetail: Decodable {
    var name: String?
    var instanceType: String?
    var architecture: String?
    var platformDetails: String?
    var privateIp: String?
    var publicIp: String?
    var availabilityZone: String?
    var launchTime: String?
    var iamInstanceProfile: String?
    var lastPing: String?
}
