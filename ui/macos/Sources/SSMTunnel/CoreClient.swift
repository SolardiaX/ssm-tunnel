import Foundation

/// An RPC error. `message` is English; `msg` is the translatable message from `error.data` when the core sent one.
struct RPCError: Error, LocalizedError {
    var code: Int
    var message: String
    var msg: Msg?
    var errorDescription: String? { msg?.full ?? message }
}

/// Runs `ssmt serve --stdio` as a child process and exchanges newline-delimited JSON-RPC 2.0 over stdin/stdout (5.4).
/// No sockets. When the UI exits the pipe closes and the core disconnects every tunnel and exits (its lifetime follows the UI).
final class CoreClient {
    static let protocolVersion = 1
    /// The profile's credentials are invalid or expired (error codes in docs/rpc-protocol.md).
    static let needsLogin = -32004

    var onNotification: ((String, Data) -> Void)?
    /// Requests from the core (only confirm.request for now); the callback receives the result to reply with.
    var onRequest: ((String, Data, @escaping (Encodable) -> Void) -> Void)?
    var onExit: ((Int32) -> Void)?

    private var process: Process?
    private let exitLock = NSLock()
    private var exited = true

    /// Whether the core has exited. Set on a background thread, not via the main queue: during quit the main thread may be in a modal run loop.
    var hasExited: Bool {
        exitLock.lock()
        defer { exitLock.unlock() }
        return exited
    }
    private var stdin: FileHandle?
    private let queue = DispatchQueue(label: "ssmt.rpc")
    private var nextID = 0
    private var pending: [Int: (Result<Data, Error>) -> Void] = [:]
    private var buffer = Data()

    /// Location of ssmt: Contents/Helpers/ssmt in the app bundle; SSMT_PATH overrides it during development.
    static func corePath() -> URL? {
        if let p = ProcessInfo.processInfo.environment["SSMT_PATH"] {
            return URL(fileURLWithPath: p)
        }
        let helpers = Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers/ssmt")
        return FileManager.default.isExecutableFile(atPath: helpers.path) ? helpers : nil
    }

    /// The home directory. Honors HOME, like the core (Go's os.UserHomeDir).
    static var home: URL {
        if let h = ProcessInfo.processInfo.environment["HOME"], !h.isEmpty { return URL(fileURLWithPath: h) }
        return FileManager.default.homeDirectoryForCurrentUser
    }

    static var logDir: URL { home.appendingPathComponent("Library/Logs/ssm-tunnel") }

    func start() throws {
        guard let path = Self.corePath() else {
            throw RPCError(code: -1, message: "ssmt not found", msg: Msg(key: "ui.core_missing"))
        }
        let p = Process()
        p.executableURL = path
        p.arguments = ["serve", "--stdio"]
        let inPipe = Pipe(), outPipe = Pipe()
        p.standardInput = inPipe
        p.standardOutput = outPipe
        // The core writes core.log itself (size-rotated, redacted). stderr only carries crash output (panics);
        // it goes to core-stderr.log, which starts over once it exceeds 1 MB.
        try FileManager.default.createDirectory(at: Self.logDir, withIntermediateDirectories: true)
        let logURL = Self.logDir.appendingPathComponent("core-stderr.log")
        let size = (try? FileManager.default.attributesOfItem(atPath: logURL.path)[.size] as? Int) ?? 0
        if size > 1 << 20 || !FileManager.default.fileExists(atPath: logURL.path) {
            FileManager.default.createFile(atPath: logURL.path, contents: nil, attributes: [.posixPermissions: 0o600])
        }
        let log = try FileHandle(forWritingTo: logURL)
        log.seekToEndOfFile()
        p.standardError = log

        outPipe.fileHandleForReading.readabilityHandler = { [weak self] h in
            let data = h.availableData
            self?.queue.async { self?.consume(data) }
        }
        p.terminationHandler = { [weak self] proc in
            self?.exitLock.lock()
            self?.exited = true
            self?.exitLock.unlock()
            self?.queue.async {
                let waiting = self?.pending ?? [:]
                self?.pending = [:]
                for (_, cb) in waiting { cb(.failure(RPCError(code: -1, message: "core exited", msg: Msg(key: "ui.core_exited_short")))) }
            }
            DispatchQueue.main.async { self?.onExit?(proc.terminationStatus) }
        }
        exitLock.lock()
        exited = false
        exitLock.unlock()
        try p.run()
        process = p
        stdin = inPipe.fileHandleForWriting
    }

    func stop() {
        // Closing stdin tells the core to exit.
        try? stdin?.close()
        stdin = nil
    }

    private func write(_ obj: [String: Any]) {
        guard let data = try? JSONSerialization.data(withJSONObject: obj) else { return }
        queue.async { [weak self] in
            try? self?.stdin?.write(contentsOf: data + Data([0x0A]))
        }
    }

    /// Sends a request; `done` runs on the main thread.
    func call<R: Decodable>(_ method: String, _ params: [String: Any] = [:], as: R.Type = R.self,
                            _ done: @escaping (Result<R, Error>) -> Void) {
        queue.async { [weak self] in
            guard let self else { return }
            self.nextID += 1
            let id = self.nextID
            self.pending[id] = { result in
                let decoded = result.flatMap { data in
                    Result { try JSONDecoder().decode(R.self, from: data) }
                }
                DispatchQueue.main.async { done(decoded) }
            }
            self.write(["jsonrpc": "2.0", "id": id, "method": method, "params": params])
        }
    }

    private func consume(_ data: Data) {
        guard !data.isEmpty else { return }
        buffer.append(data)
        while let nl = buffer.firstIndex(of: 0x0A) {
            let line = buffer.subdata(in: buffer.startIndex..<nl)
            buffer.removeSubrange(buffer.startIndex...nl)
            handle(line)
        }
    }

    private func handle(_ line: Data) {
        guard let obj = (try? JSONSerialization.jsonObject(with: line)) as? [String: Any] else { return }
        let params = (obj["params"]).flatMap { try? JSONSerialization.data(withJSONObject: $0) } ?? Data("{}".utf8)
        if let method = obj["method"] as? String {
            if let id = obj["id"] {
                // A request from the core: handle it on the main thread and reply.
                DispatchQueue.main.async { [weak self] in
                    self?.onRequest?(method, params) { result in
                        let enc = (try? JSONEncoder().encode(AnyEncodable(result)))
                            .flatMap { try? JSONSerialization.jsonObject(with: $0) } ?? [:]
                        self?.write(["jsonrpc": "2.0", "id": id, "result": enc])
                    }
                }
            } else {
                DispatchQueue.main.async { [weak self] in self?.onNotification?(method, params) }
            }
            return
        }
        guard let id = obj["id"] as? Int, let cb = pending.removeValue(forKey: id) else { return }
        if let err = obj["error"] as? [String: Any] {
            let msg = (err["data"]).flatMap { try? JSONSerialization.data(withJSONObject: $0) }
                .flatMap { try? JSONDecoder().decode(Msg.self, from: $0) }
            cb(.failure(RPCError(code: err["code"] as? Int ?? -1, message: err["message"] as? String ?? "unknown error", msg: msg)))
        } else {
            let res = obj["result"].flatMap { try? JSONSerialization.data(withJSONObject: $0, options: .fragmentsAllowed) } ?? Data("{}".utf8)
            cb(.success(res))
        }
    }
}

struct AnyEncodable: Encodable {
    let value: Encodable
    init(_ v: Encodable) { value = v }
    func encode(to encoder: Encoder) throws { try value.encode(to: encoder) }
}
