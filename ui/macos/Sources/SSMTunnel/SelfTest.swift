#if DEBUG
import AppKit

/// 只在 Debug 构建里存在的 GUI 测试驱动（SSMT_UI_SELFTEST=<隧道名>）。
/// 用 NSMenu.performActionForItem 触发菜单项——和用户点击走同一条路径——再检查菜单随状态的变化。
/// 不碰系统剪贴板，不发系统通知。
final class UISelfTest {
    let app: AppController
    let tunnel: String
    var failures = 0

    init(app: AppController) {
        self.app = app
        tunnel = ProcessInfo.processInfo.environment["SSMT_UI_SELFTEST"] ?? ""
    }

    func log(_ s: String) { print(s); fflush(stdout) }

    func check(_ ok: Bool, _ what: String) {
        log((ok ? "PASS  " : "FAIL  ") + what)
        if !ok { failures += 1 }
    }

    /// 在主线程上轮询，直到条件成立或超时。
    func wait(_ timeout: TimeInterval, _ what: String, _ cond: @escaping () -> Bool, then: @escaping (Bool) -> Void) {
        let deadline = Date().addingTimeInterval(timeout)
        func tick() {
            if cond() { then(true); return }
            if Date() > deadline { then(false); return }
            app.refreshForTest()
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.5, execute: tick)
        }
        DispatchQueue.main.async(execute: tick)
    }

    func title(_ item: NSMenuItem) -> String {
        (item.attributedTitle?.string ?? item.title).replacingOccurrences(of: "\t", with: " | ")
    }

    func dump(_ menu: NSMenu, _ indent: String = "") {
        for item in menu.items {
            if item.isSeparatorItem { log(indent + "────"); continue }
            log(indent + title(item) + (item.isEnabled ? "" : "  (灰)") + (item.state == .on ? "  ☑" : ""))
            if let sub = item.submenu, indent.count < 4 { dump(sub, indent + "    ") }
        }
    }

    func tunnelItem() -> NSMenuItem? {
        app.menu.items.first { title($0).hasPrefix(tunnel + " |") }
    }

    func perform(_ menu: NSMenu, _ name: String) -> Bool {
        guard let i = menu.items.firstIndex(where: { title($0).hasPrefix(name) }) else { return false }
        menu.performActionForItem(at: i)
        return true
    }

    func status() -> TunnelStatus? { app.snapshot?.tunnels.first { $0.name == tunnel } }

    func run() {
        // 第一份快照到达之前菜单就不能是空的：空菜单 AppKit 根本不会显示，用户点了图标没反应。
        check(app.menu.items.count > 0, "启动瞬间菜单不为空（\(app.menu.items.map(title).joined(separator: "、"))）")
        if tunnel == "@empty" { return runEmpty() }
        if tunnel == "@instances" { return runInstances() }
        log("== 等菜单加载")
        wait(30, "菜单加载", { self.tunnelItem() != nil && self.app.infos.count == (self.app.snapshot?.tunnels.count ?? -1) }) { ok in
            self.check(ok, "菜单里出现了隧道 \(self.tunnel)，连接信息已加载")
            guard ok else { return self.finish() }
            self.dump(self.app.menu)
            self.check(self.app.menu.items.contains { self.title($0).hasPrefix("账号") }, "菜单有账号区")
            self.check(self.app.menu.items.contains { self.title($0) == "SSH 密钥" }, "菜单有 SSH 密钥子菜单")
            self.check(self.app.menu.items.contains { self.title($0) == "退出" }, "菜单有退出")
            if let info = self.tunnelItem()?.submenu?.items.first(where: { self.title($0) == "连接信息" })?.submenu {
                self.check(info.items.contains { self.title($0).contains("127.0.0.1") }, "连接信息里有 127.0.0.1")
                self.check(info.items.contains { self.title($0).hasPrefix("SSH 命令") && self.title($0).contains("HashKnownHosts=no") },
                           "SSH 命令带 HashKnownHosts=no")
            } else {
                self.check(false, "隧道子菜单里有连接信息")
            }
            self.menuOpenRefresh()
        }
    }

    /// 配置里还没有隧道（新用户最常见的初始状态）：快照要能正常加载，菜单要有内容。
    func runEmpty() {
        log("== 空配置：等快照加载")
        wait(30, "快照", { self.app.snapshot != nil }) { ok in
            self.check(ok, "快照加载成功")
            let titles = self.app.menu.items.map(self.title)
            self.check(!titles.contains { $0.contains("读取状态失败") }, "菜单里没有\"读取状态失败\"")
            self.check(self.app.snapshot?.tunnels.isEmpty == true && self.app.snapshot?.groups.isEmpty == true, "快照里隧道和分组都是空列表")
            self.check(titles.contains { $0.hasPrefix("账号") }, "菜单有账号区")
            self.check(titles.contains { $0.contains("配置里还没有隧道") }, "菜单提示配置里还没有隧道")
            for name in ["SSH 密钥", "SSH 配置", "编辑配置", "退出"] {
                self.check(titles.contains(name), "菜单有\"\(name)\"")
            }
            // 每个可用的 profile 都能刷新实例列表，不只靠登录触发。
            let allowed = (self.app.snapshot?.accounts ?? []).filter(\.allowed)
            let accountItems = self.app.menu.items + (self.app.menu.items.first { self.title($0) == "更多 profile" }?.submenu?.items ?? [])
            let withRefresh = accountItems.filter { r in allowed.contains { self.title(r).contains("| \($0.profile) |") } && (r.submenu?.items.contains { self.title($0) == "刷新实例列表" } ?? false) }
            self.check(withRefresh.count == allowed.count, "每个可用 profile 的子菜单都有\"刷新实例列表\"（\(withRefresh.count)/\(allowed.count)）")
            // 账号区只显示 config.yaml 里用到的 profile，其余收进"更多 profile"；一个都没有时全部显示。
            let accounts = self.app.snapshot?.accounts ?? []
            let used = accounts.filter { $0.inConfig == true }
            let rows = titles.filter { t in accounts.contains { t.contains("| \($0.profile) |") } }
            if used.isEmpty {
                self.check(rows.count == accounts.count && !titles.contains("更多 profile"),
                           "配置里没有 profile：账号区列出全部 \(accounts.count) 个，没有\"更多 profile\"")
            } else {
                let more = self.app.menu.items.first { self.title($0) == "更多 profile" }?.submenu?.items.map(self.title) ?? []
                self.check(rows.count == used.count, "账号区只列出配置里用到的 \(used.count) 个 profile（\(rows.count)）")
                self.check(accounts.count == used.count || more.filter { $0.contains(" | ") }.count == accounts.count - used.count,
                           "其余 \(accounts.count - used.count) 个收进\"更多 profile\"")
            }
            self.dump(self.app.menu)
            self.finish()
        }
    }

    /// 实例状态（4.4）：自动登录后查询配置里实例的状态，菜单行按实例层面的问题显示。
    /// 配置里放一台正常的实例和一台不存在的实例（gone-box）。
    func runInstances() {
        log("== 实例状态：等静默登录和实例查询")
        wait(60, "实例状态", { (self.app.snapshot?.tunnels ?? []).allSatisfy { $0.instance != nil } && !(self.app.snapshot?.tunnels.isEmpty ?? true) }) { ok in
            self.check(ok, "所有隧道都拿到了实例状态")
            guard ok else { return self.finish() }
            let row = { (name: String) in self.app.menu.items.first { self.title($0).hasPrefix(name + " |") } }
            let good = row("docker-test"), gone = row("gone-box")
            self.check(good.map { !self.title($0).contains("实例已不存在") && !self.title($0).contains("离线") } ?? false,
                       "正常的实例不显示离线或已不存在：\(good.map(self.title) ?? "无")")
            self.check(good?.submenu?.items.contains { self.title($0) == "连接" } ?? false, "正常的实例可以连接")
            self.check(gone.map { self.title($0).contains("实例已不存在") } ?? false, "不存在的实例显示\"实例已不存在\"：\(gone.map(self.title) ?? "无")")
            self.check(!(gone?.submenu?.items.contains { self.title($0) == "连接" } ?? true), "不存在的实例没有\"连接\"")
            let s = self.app.snapshot?.tunnels.first { $0.name == "docker-test" }?.instance
            self.check(s?.registered == true && s?.pingStatus == "Online" && (s?.agentVersion ?? "").count > 0,
                       "docker-test 的实例信息：\(s?.pingStatus ?? "?") · agent \(s?.agentVersion ?? "?") · \(s?.platform ?? "?")")
            self.finish()
        }
    }

    /// 菜单打开期间收到状态刷新，菜单不能被清空（否则 AppKit 会把打开的菜单直接关掉）。
    func menuOpenRefresh() {
        log("== 菜单打开期间刷新状态")
        let before = app.menu.items.count
        app.menuWillOpen(app.menu)
        app.refreshForTest()
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
            self.check(self.app.menu.items.count == before && before > 0, "菜单打开期间菜单项没被清空（\(self.app.menu.items.count)/\(before)）")
            self.app.menuDidClose(self.app.menu)
            self.check(self.app.menu.items.count > 0, "菜单关闭后补上重建")
            self.connect()
        }
    }

    func connect() {
        log("== 通过菜单连接")
        guard let sub = tunnelItem()?.submenu, perform(sub, "连接") else {
            check(false, "子菜单里有\"连接\"")
            return finish()
        }
        wait(60, "连接", { self.status()?.state == "connected" }) { ok in
            self.check(ok, "状态变成 connected（\(self.status()?.state ?? "?") \(self.status()?.lastError ?? "")）")
            guard ok else { return self.finish() }
            self.check(self.tunnelItem().map { self.title($0).contains("已连接") } ?? false, "菜单行显示\"已连接\"")
            self.check(self.tunnelItem()?.submenu?.items.first.map { self.title($0) == "断开" } ?? false, "子菜单第一项变成\"断开\"")
            let acct = self.app.menu.items.first { self.title($0).contains("| global |") }.map(self.title) ?? ""
            self.check(acct.contains("已登录"), "连接成功后账号区显示已登录：\(acct)")
            self.sshThrough()
        }
    }

    func sshThrough() {
        log("== 通过隧道 SSH，观察连接数")
        guard let s = status(), let info = app.infos[s.id],
              let user = info.items.first(where: { $0.key == "user" })?.value else { return finish() }
        let home = CoreClient.home.path
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/usr/bin/ssh")
        p.arguments = ["-F", "/dev/null", "-o", "IdentitiesOnly=yes", "-i", home + "/.ssh/ssm-tunnel/id_ed25519",
                       "-o", "HostKeyAlias=" + info.target, "-o", "UserKnownHostsFile=" + home + "/known_hosts",
                       "-o", "StrictHostKeyChecking=accept-new", "-o", "BatchMode=yes", "-o", "ConnectTimeout=20",
                       "-p", String(s.localPort), user + "@127.0.0.1", "hostname; sleep 4"]
        let out = Pipe()
        p.standardOutput = out
        p.standardError = out
        try? p.run()
        wait(20, "连接数", { (self.status()?.active ?? 0) >= 1 }) { ok in
            self.check(ok, "菜单状态显示 \(self.status()?.active ?? 0) 个连接")
            self.check(self.tunnelItem().map { self.title($0).contains("1 个连接") } ?? false, "菜单行显示\"1 个连接\"")
            DispatchQueue.global().async {
                p.waitUntilExit()
                let text = String(data: out.fileHandleForReading.readDataToEndOfFile(), encoding: .utf8) ?? ""
                DispatchQueue.main.async {
                    self.check(p.terminationStatus == 0, "SSH 成功：\(text.trimmingCharacters(in: .whitespacesAndNewlines).replacingOccurrences(of: "\n", with: " / "))")
                    self.wait(10, "连接关闭", { self.status()?.active == 0 }) { ok in
                        self.check(ok, "SSH 结束后连接数回到 0")
                        if ProcessInfo.processInfo.environment["SSMT_UI_SELFTEST_QUIT_CONNECTED"] != nil {
                            self.log("== 隧道还连着，直接退出：界面要等 core 断开隧道、结束会话后才退出")
                            return self.finish()
                        }
                        self.disconnect()
                    }
                }
            }
        }
    }

    func disconnect() {
        log("== 通过菜单断开")
        guard let sub = tunnelItem()?.submenu, perform(sub, "断开") else {
            check(false, "子菜单里有\"断开\"")
            return finish()
        }
        wait(30, "断开", { self.status()?.state == "disconnected" }) { ok in
            self.check(ok, "状态变成 disconnected")
            self.check(self.tunnelItem()?.submenu?.items.first.map { self.title($0) == "连接" } ?? false, "子菜单第一项变回\"连接\"")
            self.finish()
        }
    }

    func finish() {
        log("== 结果：\(failures == 0 ? "全部通过" : "\(failures) 项失败")；通过菜单退出（应在 core 收尾后立刻退出）")
        quitStarted = Date()
        atexit { if let t = UISelfTest.quitStartedGlobal { print(String(format: "退出用时 %.1f 秒", Date().timeIntervalSince(t))) } }
        UISelfTest.quitStartedGlobal = quitStarted
        _ = perform(app.menu, "退出")
    }

    var quitStarted: Date?
    static var quitStartedGlobal: Date?
}
#endif
