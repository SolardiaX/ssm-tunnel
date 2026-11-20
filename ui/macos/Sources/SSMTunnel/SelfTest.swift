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
        if tunnel == "@shot" { return runShot() }
        if tunnel == "@scan" { return runScan() }
        if tunnel == "@about" { return runAbout() }
        if tunnel == "@details" { return runDetails() }
        log("== 等菜单加载")
        wait(30, "菜单加载", { self.tunnelItem() != nil && self.app.infos.count == (self.app.snapshot?.tunnels.count ?? -1) }) { ok in
            self.check(ok, "菜单里出现了隧道 \(self.tunnel)，连接信息已加载")
            guard ok else { return self.finish() }
            self.dump(self.app.menu)
            let accts = self.app.snapshot?.accounts ?? []
            self.check(self.app.menu.items.contains { r in accts.contains { self.title(r).hasPrefix($0.profile + " |") } }, "菜单有账号行")
            self.check(self.app.menu.items.first { self.title($0) == "SSH" }?.submenu?.items.contains { self.title($0) == "打开密钥目录" } ?? false,
                       "SSH 子菜单里有密钥")
            self.check(self.app.menu.items.first { self.title($0) == "设置" }?.submenu?.items.contains { self.title($0) == "编辑配置" } ?? false,
                       "设置子菜单里有编辑配置")
            // 按账号分组：同一个 profile 只有一个账号行，"刷新实例列表"只在账号子菜单里。
            self.check(!self.app.menu.items.contains { self.title($0) == "刷新实例列表" }, "顶层菜单没有重复的\"刷新实例列表\"")
            self.check(self.app.menu.items.contains { self.title($0) == "退出" }, "菜单有退出")
            if let info = self.tunnelItem()?.submenu?.items.first(where: { self.title($0) == "连接信息" })?.submenu {
                self.check(info.items.contains { self.title($0).contains("127.0.0.1") }, "连接信息里有 127.0.0.1")
                let cmd = info.items.first { self.title($0) == "复制 SSH 命令" }
                self.check(cmd?.toolTip?.contains("HashKnownHosts=no") ?? false, "\"复制 SSH 命令\"的完整命令（tooltip）带 HashKnownHosts=no")
                self.check(!info.items.contains { self.title($0).contains("ssh -p") }, "连接信息里不直接显示长命令，不把菜单撑宽")
            } else {
                self.check(false, "隧道子菜单里有连接信息")
            }
            self.menuOpenRefresh()
        }
    }

    /// 截图：在屏幕左上角弹出菜单，截屏到 SSMT_UI_SHOT（默认 /tmp/ssmt-shot.png）后退出。
    /// SSMT_UI_SHOT_SUB=<菜单项标题前缀> 改为弹出那一项的子菜单。
    func runShot() {
        let env = ProcessInfo.processInfo.environment
        let out = env["SSMT_UI_SHOT"] ?? "/tmp/ssmt-shot.png"
        // 要截登录后的样子：用临时 HOME，在 state.json 里打开自动登录（静默续期，绝不会打开浏览器）。
        // 不在测试里调 profile.login：凭证过期时它会打开浏览器走 SSO 授权。
        let logged = env["SSMT_UI_SHOT_LOGGEDIN"] ?? "" // 等这个 profile 静默登录完成再截
        wait(40, "快照", { self.app.snapshot != nil && self.app.infos.count == (self.app.snapshot?.tunnels.count ?? -1)
            && (logged.isEmpty || self.app.snapshot?.accounts.first { $0.profile == logged }?.loggedIn == true) }) { _ in
            self.dump(self.app.menu)
            var menu = self.app.menu
            // SSMT_UI_SHOT_SUB 可以是"docker-test/连接信息"这样的多级路径
            for part in (env["SSMT_UI_SHOT_SUB"] ?? "").split(separator: "/").map(String.init) where !part.isEmpty {
                if let m = menu.items.first(where: { self.title($0).hasPrefix(part) })?.submenu { menu = m }
            }
            self.shoot(menu, out) { exit(0) }
        }
    }

    /// 在屏幕左上角弹出菜单，只截菜单自己的窗口（不截整个屏幕），然后关掉菜单继续。
    func shoot(_ menu: NSMenu, _ out: String, then: @escaping () -> Void) {
        let t = Timer(timeInterval: 1.5, repeats: false) { _ in
            let wins = NSApp.windows.filter { $0.isVisible && $0.className.contains("Menu") }
            guard let w = wins.last else { self.log("没找到菜单窗口，不截图"); menu.cancelTracking(); return }
            let p = Process()
            p.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
            p.arguments = ["-x", "-o", "-l", String(w.windowNumber), out]
            try? p.run(); p.waitUntilExit()
            self.log("截图 \(out)（screencapture 退出码 \(p.terminationStatus)）")
            menu.cancelTracking()
        }
        RunLoop.main.add(t, forMode: .eventTracking)
        let screen = NSScreen.main!.visibleFrame
        menu.popUp(positioning: nil, at: NSPoint(x: screen.minX + 20, y: screen.maxY - 4), in: nil)
        DispatchQueue.main.async(execute: then)
    }

    func shootWindow(_ w: NSWindow, _ out: String) {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
        p.arguments = ["-x", "-o", "-l", String(w.windowNumber), out]
        try? p.run(); p.waitUntilExit()
        log("截图 \(out)")
    }

    /// 刷新实例列表（4.3）：点了立刻打开窗口显示进度，账号行显示"扫描中…"，扫完换成结果。只读，不写入配置。
    /// SSMT_UI_SCAN_PROFILE 指定 profile（默认 global），需要凭证有效。
    func runScan() {
        let profile = ProcessInfo.processInfo.environment["SSMT_UI_SCAN_PROFILE"] ?? "global"
        wait(30, "快照", { self.app.snapshot != nil }) { _ in
            guard let acct = self.app.menu.items.first(where: { self.title($0).hasPrefix(profile + " |") }),
                  let sub = acct.submenu, self.perform(sub, "刷新实例列表") else {
                self.check(false, "账号 \(profile) 的子菜单里有\"刷新实例列表\"")
                return self.finish()
            }
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) {
                let w = NSApp.windows.first { $0.title.hasPrefix("实例发现") && $0.isVisible }
                self.check(w != nil, "0.3 秒内打开了扫描窗口")
                let row = self.app.menu.items.first { self.title($0).hasPrefix(profile + " |") }.map(self.title) ?? ""
                self.check(row.contains("扫描中"), "账号行显示扫描中：\(row)")
                if let w { self.shootWindow(w, "/tmp/ssmt-scan-progress.png") }
                self.wait(90, "扫描完成", { self.app.menu.items.first { self.title($0).hasPrefix(profile + " |") }.map { !self.title($0).contains("扫描中") } ?? false }) { ok in
                    self.check(ok, "扫描结束后账号行恢复")
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) {
                        if let w { self.shootWindow(w, "/tmp/ssmt-scan-done.png"); w.close() }
                        self.finish()
                    }
                }
            }
        }
    }

    /// 详情窗口：能打开，显示实例 ID、本地地址；刷新失败时给出原因而不是卡住；截窗口自己的图。
    func runDetails() {
        let name = ProcessInfo.processInfo.environment["SSMT_UI_DETAILS"] ?? "docker-test"
        wait(40, "快照", { self.app.snapshot != nil && self.app.infos.count == (self.app.snapshot?.tunnels.count ?? -1) }) { _ in
            guard let t = self.app.snapshot?.tunnels.first(where: { $0.name == name }) else {
                self.check(false, "配置里有隧道 \(name)")
                return self.finish()
            }
            self.check(self.app.menu.items.first { self.title($0) == "设置" }?.submenu?.items.contains { self.title($0) == "打开日志目录" } == false,
                       "设置菜单里不再有\"打开日志目录\"")
            self.app.details(t)
            self.wait(20, "详情窗口", { NSApp.windows.contains { $0.title == "\(name) · 详情" && $0.isVisible } }) { ok in
                self.check(ok, "打开了详情窗口")
                // 等后台刷新结束（成功或失败都行）
                DispatchQueue.main.asyncAfter(deadline: .now() + 6) {
                    if let w = NSApp.windows.first(where: { $0.title == "\(name) · 详情" }) {
                        if let out = ProcessInfo.processInfo.environment["SSMT_UI_SHOT"], !out.isEmpty { self.shootWindow(w, out) }
                        w.close()
                    }
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) {
                        self.check(!NSApp.windows.contains { $0.title == "\(name) · 详情" && $0.isVisible }, "详情窗口能关闭")
                        self.finish()
                    }
                }
            }
        }
    }

    /// "关于"窗口：能打开；诊断信息不含用户目录、账号 ID、实例 ID；截窗口自己的图。
    func runAbout() {
        wait(30, "快照", { self.app.snapshot != nil }) { _ in
            self.app.about()
            self.wait(10, "关于窗口", { NSApp.windows.contains { $0.title == "关于 SSM Tunnel" && $0.isVisible } }) { ok in
                self.check(ok, "打开了关于窗口")
                let info = AboutInfo.current(coreVersion: "x", selfCheck: self.app.selfCheck)
                let diag = info.diagnostics(configPath: CoreClient.home.appendingPathComponent(".config/ssm-tunnel/config.yaml").path)
                self.log(diag)
                self.check(!diag.contains(CoreClient.home.path), "诊断信息里没有用户目录（已换成 ~）")
                let ids = (self.app.snapshot?.accounts.compactMap(\.accountId) ?? []) + (self.app.snapshot?.tunnels.map(\.id) ?? [])
                self.check(!ids.contains { !$0.isEmpty && diag.contains($0) }, "诊断信息里没有账号 ID、隧道标识")
                self.check(diag.range(of: "i-[0-9a-f]{8,}", options: .regularExpression) == nil, "诊断信息里没有实例 ID")
                if let w = NSApp.windows.first(where: { $0.title == "关于 SSM Tunnel" }), let out = ProcessInfo.processInfo.environment["SSMT_UI_SHOT"], !out.isEmpty {
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.8) {
                        self.shootWindow(w, out)
                        self.finish()
                    }
                } else {
                    self.finish()
                }
            }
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
            self.check(titles.contains { $0.contains("还没有隧道") }, "菜单提示还没有隧道")
            for name in ["SSH", "设置", "退出"] {
                self.check(titles.contains(name), "菜单有\"\(name)\"")
            }
            // 每个可用的 profile 都能刷新实例列表，不只靠登录触发。
            let allowed = (self.app.snapshot?.accounts ?? []).filter(\.allowed)
            let accountItems = self.app.menu.items + (self.app.menu.items.first { self.title($0) == "其他 profile" }?.submenu?.items ?? [])
            let withRefresh = accountItems.filter { r in allowed.contains { self.title(r).hasPrefix("\($0.profile) |") } && (r.submenu?.items.contains { self.title($0) == "刷新实例列表" } ?? false) }
            self.check(withRefresh.count == allowed.count, "每个可用 profile 的子菜单都有\"刷新实例列表\"（\(withRefresh.count)/\(allowed.count)）")
            // 账号区只显示 config.yaml 里用到的 profile，其余收进"其他 profile"；一个都没有时全部显示。
            let accounts = self.app.snapshot?.accounts ?? []
            let used = accounts.filter { $0.inConfig == true }
            let rows = titles.filter { t in accounts.contains { t.hasPrefix("\($0.profile) |") } }
            if used.isEmpty {
                self.check(rows.count == accounts.count && !titles.contains("其他 profile"),
                           "配置里没有 profile：账号区列出全部 \(accounts.count) 个，没有\"其他 profile\"")
            } else {
                let more = self.app.menu.items.first { self.title($0) == "其他 profile" }?.submenu?.items.map(self.title) ?? []
                self.check(rows.count == used.count, "账号区只列出配置里用到的 \(used.count) 个 profile（\(rows.count)）")
                self.check(accounts.count == used.count || more.filter { $0.contains(" | ") }.count == accounts.count - used.count,
                           "其余 \(accounts.count - used.count) 个收进\"其他 profile\"")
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
        app.simulatedMenuOpen = true
        app.menuWillOpen(app.menu)
        app.refreshForTest()
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
            self.check(self.app.menu.items.count == before && before > 0, "菜单打开期间菜单项没被清空（\(self.app.menu.items.count)/\(before)）")
            self.app.simulatedMenuOpen = false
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
            // 按住 ⌥ 时替换隧道行的快捷项：紧跟在隧道行后面，标为备用项。
            if let i = self.app.menu.items.firstIndex(where: { self.title($0).hasPrefix(self.tunnel + " |") }), i + 1 < self.app.menu.items.count {
                let alt = self.app.menu.items[i + 1]
                self.check(alt.isAlternate && alt.keyEquivalentModifierMask == .option && self.title(alt) == "断开 \(self.tunnel)",
                           "按住 ⌥ 的快捷项：\(self.title(alt))")
            }
            if let out = ProcessInfo.processInfo.environment["SSMT_UI_SHOT_CONNECTED"], !out.isEmpty { self.shoot(self.app.menu, out, then: self.sshThrough); return }
            self.check(self.tunnelItem()?.submenu?.items.first.map { self.title($0) == "断开" } ?? false, "子菜单第一项变成\"断开\"")
            let acct = self.app.menu.items.first { self.title($0).hasPrefix("global |") }.map(self.title) ?? ""
            self.check(acct.contains("过期") || acct.contains("已登录"), "连接成功后账号行显示已登录：\(acct)")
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
