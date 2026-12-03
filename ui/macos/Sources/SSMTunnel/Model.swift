import Foundation

// Data structures matching docs/rpc-protocol.md. The UI only displays these and **never receives credentials or RDP passwords** (5.4).
// Text meant for the user arrives as `Msg` (key + args) and is translated here; free-form fields (names, IDs) are data.

struct Snapshot: Decodable {
    var accounts: [Account]
    var tunnels: [TunnelStatus]
    var groups: [Group]
    var sshKey: KeyInfo?
    var config: ConfigInfo
    var autoLogin: Bool
    var plugin: String

    // A missing or null list decodes as empty: one unexpected field must not fail the whole snapshot (the menu would stay empty).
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
    /// Why the profile can't be used (when `allowed` is false).
    var reason: Msg?
    var loggedIn: Bool
    var accountId: String?
    /// When the credentials expire (RFC 3339); absent when they don't expire or aren't known.
    var expiresAt: String?
    var expired: Bool?
    var inConfig: Bool?
}

struct TunnelStatus: Decodable {
    var id: String
    var name: String
    var state: String
    var active: Int
    var localPort: Int
    /// The port on the instance. Optional so an older core without the field still decodes.
    var remotePort: Int?
    var pluginPort: Int?
    /// Set while connecting means the core is waiting for a stopped instance it started (4.5).
    var starting: Bool?
    /// Why the last session ended: a stable code such as "idle" or "credentials" (UI key "reason.<code>").
    var reason: String?
    var lastError: Msg?
    var rdpUser: String?
    var rdpReady: Bool?
    var lastKeyPush: String?
    /// Increases with every change the core publishes; the UI keeps the higher one (updates can arrive out of order).
    var rev: UInt64?
    var instance: InstanceInfo?
}

/// Instance status (the ⊘ ⚠ ① marks in 4.4). PingStatus is cached by SSM: a hint, not a guarantee.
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
    var error: Msg?
}

struct SelfCheck: Decodable {
    var plugin: String
    var pluginVersion: String?
    var testedVersion: String?
    var warnings: [Msg]?
}

struct StateResult: Decodable {
    var state: Snapshot
    var selfCheck: SelfCheck
}

/// One copyable item; the label comes from the key ("info.<key>").
struct InfoItem: Decodable {
    var key: String
    var value: String
    var note: Msg?

    var label: String { L("info." + key) }
}

struct ConnectInfo: Decodable {
    var tunnel: String
    var profile: String
    var region: String
    var target: String
    var kind: String
    /// The app manages a dedicated account on the instance (rdp.provision_account).
    var rdpProvision: Bool?
    var items: [InfoItem]
    var remark: Msg?
    var warnings: [Msg]?
}

/// The login.prompt notification: the AWS page to confirm an SSO sign-in on, and the code it shows (4.2).
struct LoginPrompt: Decodable {
    var profile: String
    var url: String
    var userCode: String
}

/// The scan.progress notification (4.3).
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
    var regionNote: Msg?
    var newRegions: [String]?
    var failed: [String: Msg]?
    var candidates: [Candidate]?
    var gone: [String]?
    /// The same tunnels with what the window shows; the window offers to remove them (4.3).
    var goneTunnels: [GoneTunnel]?
}

/// A tunnel whose instance no longer exists, from a scan.
struct GoneTunnel: Decodable, Identifiable {
    var id: String
    var name: String
    var target: String
    var region: String
    var localPort: Int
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
    var notes: [Msg]?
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
    var skipped: [String: Msg]?
    var backup: String?
}

/// confirm.request: the message key selects the title, body and confirm button ("msg.<key>", ".body", ".ok").
typealias Confirmation = Msg

struct NotifyEvent: Decodable {
    var level: String
    var tunnel: String?
    /// Set on sign-in notifications so "Sign In Again" knows which profile.
    var profile: String?
    var key: String
    var args: [String: JSONValue]?
    var action: String?

    var msg: Msg { Msg(key: key, args: args) }
}

struct Empty: Codable {}

/// Result of tunnel.details (the Details window). No credentials or passwords.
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

/// tunnel.remove: the removed tunnels and how many known_hosts entries went with them.
struct RemoveResult: Decodable {
    var removed: [String]
    var hostKeys: Int
}
