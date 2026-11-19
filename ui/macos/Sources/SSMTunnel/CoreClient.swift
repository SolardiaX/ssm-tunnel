import Foundation

/// RPC 错误（-32000 段的业务错误，message 是给用户看的一句话）。
struct RPCError: Error, LocalizedError {
    var code: Int
    var message: String
    var errorDescription: String? { message }
}

/// 以子进程方式运行 `ssmt serve --stdio`，通过 stdin/stdout 交换每行一条的 JSON-RPC 2.0 消息（5.4）。
/// 不监听任何 socket。界面退出时管道关闭，core 断开所有隧道后退出（core 生命周期跟随界面）。
final class CoreClient {
    static let protocolVersion = 1
    /// profile 的凭证无效或过期（docs/rpc-protocol.md 的错误码）。
    static let needsLogin = -32004

    var onNotification: ((String, Data) -> Void)?
    /// core 发来的请求（目前只有 confirm.request），返回要回复的结果。
    var onRequest: ((String, Data, @escaping (Encodable) -> Void) -> Void)?
    var onExit: ((Int32) -> Void)?

    private var process: Process?
    private let exitLock = NSLock()
    private var exited = true

    /// core 是否已经退出。在后台线程里设置，不依赖主队列：退出流程里主线程可能处在模态运行循环中。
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

    /// ssmt 的位置：app 包里的 Contents/Helpers/ssmt；开发时可以用 SSMT_PATH 覆盖。
    static func corePath() -> URL? {
        if let p = ProcessInfo.processInfo.environment["SSMT_PATH"] {
            return URL(fileURLWithPath: p)
        }
        let helpers = Bundle.main.bundleURL.appendingPathComponent("Contents/Helpers/ssmt")
        return FileManager.default.isExecutableFile(atPath: helpers.path) ? helpers : nil
    }

    /// 用户主目录。尊重 HOME 环境变量，和 core（Go 的 os.UserHomeDir）保持一致。
    static var home: URL {
        if let h = ProcessInfo.processInfo.environment["HOME"], !h.isEmpty { return URL(fileURLWithPath: h) }
        return FileManager.default.homeDirectoryForCurrentUser
    }

    static var logDir: URL { home.appendingPathComponent("Library/Logs/ssm-tunnel") }

    func start() throws {
        guard let path = Self.corePath() else {
            throw RPCError(code: -1, message: "找不到 ssmt（应在 app 包的 Contents/Helpers 下），请重新安装")
        }
        let p = Process()
        p.executableURL = path
        p.arguments = ["serve", "--stdio"]
        let inPipe = Pipe(), outPipe = Pipe()
        p.standardInput = inPipe
        p.standardOutput = outPipe
        // core 自己写 core.log（按大小轮转、脱敏）。stderr 只剩崩溃信息（比如 panic），记到 core-stderr.log，
        // 超过 1 MB 就从头开始，不让它无限变大。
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
                for (_, cb) in waiting { cb(.failure(RPCError(code: -1, message: "core 已退出"))) }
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
        // 关闭 stdin 就是让 core 退出的信号。
        try? stdin?.close()
        stdin = nil
    }

    private func write(_ obj: [String: Any]) {
        guard let data = try? JSONSerialization.data(withJSONObject: obj) else { return }
        queue.async { [weak self] in
            try? self?.stdin?.write(contentsOf: data + Data([0x0A]))
        }
    }

    /// 发一个请求，在主线程回调结果。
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
                // core → 界面的请求：在主线程处理，回复结果。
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
            cb(.failure(RPCError(code: err["code"] as? Int ?? -1, message: err["message"] as? String ?? "未知错误")))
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
