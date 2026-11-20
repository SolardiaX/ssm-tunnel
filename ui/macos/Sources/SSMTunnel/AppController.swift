import AppKit
import ServiceManagement
import os

let log = Logger(subsystem: Bundle.main.bundleIdentifier ?? "ssm-tunnel", category: "ui")

/// 托盘 app 的主体：显示菜单、把用户操作转成 RPC 调用、显示 core 推送的状态和通知。
/// **界面不读写配置文件，不调用 AWS，不处理任何凭证或密钥**（5.2）。
final class AppController: NSObject, NSApplicationDelegate, NSMenuDelegate {
    let core = CoreClient()
    private let notifier = Notifier()
    private var statusItem: NSStatusItem!
    let menu = NSMenu()

    private(set) var snapshot: Snapshot?
    private(set) var selfCheck: SelfCheck?
    private(set) var infos: [String: ConnectInfo] = [:]
    private var coreVersion = ""
    private var coreDown: String?
    private var scanWindow: ScanWindowController?
    private var quitting = false
    /// 菜单打开期间不能重建：removeAllItems 让菜单一瞬间变空，AppKit 会直接把打开的菜单关掉。
    /// 不靠 menuWillOpen / menuDidClose 配对记标志：实测会收到没有配对的 menuWillOpen，标志卡在"打开"，
    /// 之后的重建全被推迟，菜单一直停在旧状态。改为直接看主线程是否在菜单跟踪模式里。
    private var menuOpen: Bool { simulatedMenuOpen || RunLoop.current.currentMode == .eventTracking }
    /// 测试驱动用：模拟菜单打开（真实打开时由跟踪模式判断）。
    var simulatedMenuOpen = false
    private var flushScheduled = false
    private var stateError: String?
    /// 刚复制了东西：托盘图标短暂显示对勾。
    private var flashIcon = false
    private var needsRebuild = false

    // MARK: - 启动

    func applicationDidFinishLaunching(_ note: Notification) {
        statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        statusItem.menu = menu
        menu.delegate = self
        menu.autoenablesItems = false
        rebuild() // 第一份快照到达之前，菜单里先显示"正在启动…"——空菜单 AppKit 根本不会显示

        notifier.onAction = { [weak self] action, tunnel in self?.notificationAction(action, tunnel) }
        notifier.setUp()

        core.onNotification = { [weak self] method, data in self?.coreNotification(method, data) }
        core.onRequest = { [weak self] method, data, reply in self?.coreRequest(method, data, reply) }
        core.onExit = { [weak self] code in self?.coreExited(code) }
        startCore()
        // 菜单关着的时候定时刷新（剩余时间、配置错误等），打开时直接显示最新内容。
        Timer.scheduledTimer(withTimeInterval: 30, repeats: true) { [weak self] _ in
            guard let self, !self.menuOpen, self.coreDown == nil else { return }
            self.refresh()
        }
        #if DEBUG
        if ProcessInfo.processInfo.environment["SSMT_UI_SELFTEST"] != nil { UISelfTest(app: self).run() }
        #endif
    }

    /// 测试驱动用：主动刷新状态并重建菜单（真实使用时由菜单打开触发）。
    func refreshForTest() { refresh() }

    private func startCore() {
        coreDown = nil
        log.info("启动 core：\(CoreClient.corePath()?.path ?? "找不到", privacy: .public)")
        do {
            try core.start()
        } catch {
            log.error("core 启动失败：\(error.localizedDescription, privacy: .public)")
            coreDown = error.localizedDescription
            rebuild()
            return
        }
        core.call("hello", ["protocol": CoreClient.protocolVersion, "client": "SSM Tunnel.app"], as: [String: AnyDecodable].self) { [weak self] r in
            switch r {
            case .success(let v):
                log.info("hello 成功，core \(v["version"]?.string ?? "?", privacy: .public)")
                self?.coreVersion = v["version"]?.string ?? ""
                self?.refresh()
            case .failure(let e):
                log.error("hello 失败：\(e.localizedDescription, privacy: .public)")
                // 协议版本不一致时拒绝工作，并提示重新安装（5.4）。
                self?.coreDown = e.localizedDescription
                self?.rebuild()
            }
        }
    }

    private func coreExited(_ code: Int32) {
        if quitting { return } // 退出流程由 applicationShouldTerminate 里的计时器收尾
        // core 意外退出：界面显示错误并提供"重新启动"（5.4）。
        coreDown = "core 已退出（退出码 \(code)）"
        snapshot = nil
        rebuild()
    }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        if quitting || coreDown != nil || core.hasExited { return .terminateNow }
        // 退出：关闭管道，core 断开所有隧道、结束所有子进程后退出，再结束界面（第 3 节第 7 步）。
        quitting = true
        core.stop()
        // 返回 .terminateLater 后主线程处在模态运行循环里，GCD 主队列不会被执行：
        // 用同时注册在模态模式下的计时器轮询 core 是否已退出，最多等 45 秒。
        let deadline = Date().addingTimeInterval(45)
        let timer = Timer(timeInterval: 0.2, repeats: true) { [weak self] t in
            guard let self else { return }
            if self.core.hasExited || Date() > deadline {
                t.invalidate()
                NSApp.reply(toApplicationShouldTerminate: true)
            }
        }
        RunLoop.main.add(timer, forMode: .common)
        RunLoop.main.add(timer, forMode: .modalPanel)
        return .terminateLater
    }

    // MARK: - core 的事件

    private func coreNotification(_ method: String, _ data: Data) {
        switch method {
        case "state.changed":
            if let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any], obj["accounts"] != nil {
                refresh() // 账号的登录状态变了
            } else if let wrap = try? JSONDecoder().decode([String: TunnelStatus].self, from: data), let t = wrap["tunnel"],
               var snap = snapshot, let i = snap.tunnels.firstIndex(where: { $0.id == t.id }) {
                snap.tunnels[i] = t
                snapshot = snap
                rebuild()
                refreshDetailWindows()
            }
        case "scan.progress":
            if let p = try? JSONDecoder().decode(ScanProgress.self, from: data), let wc = scanWindow, wc.model.profile == p.profile {
                wc.model.progress(p)
            }
        case "notify":
            if let e = try? JSONDecoder().decode(NotifyEvent.self, from: data) {
                notifier.post(e)
                refresh() // 配置重新加载、凭证过期等都会影响菜单
            }
        default:
            break // log：已经写在 core.log 里
        }
    }

    private func coreRequest(_ method: String, _ data: Data, _ reply: @escaping (Encodable) -> Void) {
        guard method == "confirm.request", let c = try? JSONDecoder().decode(Confirmation.self, from: data) else {
            reply(["ok": false])
            return
        }
        reply(["ok": UI.confirm(c.title, c.body)])
    }

    private func notificationAction(_ action: String, _ tunnel: String) {
        guard let t = snapshot?.tunnels.first(where: { $0.name == tunnel }) else { return }
        switch action {
        case "login":
            if let g = snapshot?.groups.first(where: { $0.tunnels.contains(t.id) }) { login(g.profile, force: true) }
        case "force-connect":
            connect(t, force: true)
        default:
            break
        }
    }

    // MARK: - 状态

    private func refresh() {
        core.call("state.get", as: StateResult.self) { [weak self] r in
            guard let self else { return }
            if case .failure(let e) = r {
                log.error("state.get 失败：\(String(describing: e), privacy: .public)")
                // 拉不到状态时在菜单里说出来，而不是静默留着一个空菜单或旧状态。
                if self.snapshot == nil {
                    self.stateError = e.localizedDescription
                    self.rebuild()
                }
                return
            }
            guard case .success(let s) = r else { return }
            self.stateError = nil
            self.snapshot = s.state
            self.selfCheck = s.selfCheck
            self.rebuild()
            self.refreshDetailWindows()
            // 连接信息取回后要重建菜单，否则"连接信息"子菜单会一直显示"加载中…"。
            let group = DispatchGroup()
            for t in s.state.tunnels {
                group.enter()
                self.core.call("tunnel.info", ["id": t.id], as: ConnectInfo.self) { [weak self] r in
                    if case .success(let info) = r { self?.infos[t.id] = info }
                    group.leave()
                }
            }
            group.notify(queue: .main) { [weak self] in self?.rebuild() }
        }
    }

    func menuWillOpen(_ menu: NSMenu) {
        log.info("菜单打开，\(menu.items.count) 项")
        #if DEBUG
        if ProcessInfo.processInfo.environment["SSMT_UI_TRACE"] != nil { print("TRACE menuWillOpen \(menu === self.menu)") }
        #endif
    }

    func menuDidClose(_ menu: NSMenu) {
        log.info("菜单关闭")
        #if DEBUG
        if ProcessInfo.processInfo.environment["SSMT_UI_TRACE"] != nil { print("TRACE menuDidClose \(menu === self.menu)") }
        #endif
        // 打开期间到达的状态变化，关闭后一次性补上；顺便刷新，下次打开时就是最新的（剩余时间等）。
        if needsRebuild { rebuild() }
        refresh()
    }

    private func updateIcon() {
        let connected = snapshot?.tunnels.contains { $0.state == "connected" } ?? false
        let working = !busy.isEmpty || (snapshot?.tunnels.contains { ["connecting", "retrying"].contains($0.state) } ?? false)
        let name = flashIcon ? "checkmark.circle" : working ? "arrow.triangle.2.circlepath"
            : (connected ? "point.3.filled.connected.trianglepath.dotted" : "point.3.connected.trianglepath.dotted")
        let img = NSImage(systemSymbolName: name, accessibilityDescription: "SSM Tunnel")
        img?.isTemplate = true
        statusItem.button?.image = img
        if coreDown != nil {
            statusItem.button?.image = NSImage(systemSymbolName: "exclamationmark.triangle", accessibilityDescription: "SSM Tunnel")
        }
    }

    // MARK: - 菜单

    /// 推迟的重建在主线程回到默认模式（菜单关掉）后补上，不依赖 menuDidClose 一定会被调用。
    private func scheduleFlush() {
        guard !flushScheduled else { return }
        flushScheduled = true
        RunLoop.main.perform(inModes: [.default]) { [weak self] in
            guard let self else { return }
            self.flushScheduled = false
            if self.needsRebuild && !self.menuOpen { self.rebuild() }
        }
    }

    private func rebuild() {
        updateIcon()
        if menuOpen {
            #if DEBUG
            if ProcessInfo.processInfo.environment["SSMT_UI_TRACE"] != nil { print("TRACE 重建推迟（菜单打开中）") }
            #endif
            needsRebuild = true
            scheduleFlush()
            return
        }
        needsRebuild = false
        defer { log.info("重建菜单：\(self.menu.items.count) 项，coreDown=\(self.coreDown ?? "nil", privacy: .public)") }
        menu.removeAllItems()
        if let down = coreDown {
            menu.addItem(ActionItem("⚠ \(UI.short(down))", nil))
            menu.addItem(ActionItem("重新启动") { [weak self] in self?.startCore() })
            menu.addItem(ActionItem("打开日志目录") { NSWorkspace.shared.open(CoreClient.logDir) })
            menu.addItem(.separator())
            menu.addItem(ActionItem("退出", key: "q") { NSApp.terminate(nil) })
            return
        }
        guard let snap = snapshot else {
            if let err = stateError {
                let item = ActionItem("⚠ 读取状态失败", nil)
                item.toolTip = err
                menu.addItem(item)
                menu.addItem(ActionItem("打开日志目录") { NSWorkspace.shared.open(CoreClient.logDir) })
            } else {
                menu.addItem(ActionItem("正在启动…", nil))
            }
            menu.addItem(ActionItem("退出", key: "q") { NSApp.terminate(nil) })
            return
        }

        // 自检警告和配置错误收成一行放在顶部（4.9），完整内容在子菜单和弹窗里，不把菜单撑宽。
        if let p = problemsItem(snap) {
            menu.addItem(p)
            menu.addItem(.separator())
        }
        addAccountSections(snap)
        menu.addItem(.separator())
        // 没有隧道在运行时不显示"全部断开"，免得一直挂着一个灰掉的项。
        if snap.tunnels.contains(where: { ["connected", "connecting", "retrying"].contains($0.state) }) {
            let all = ActionItem("全部断开") { [weak self] in self?.core.call("tunnel.disconnectAll", as: Empty.self) { _ in } }
            all.image = UI.icon("bolt.horizontal.circle")
            menu.addItem(all)
        }
        if let more = otherProfilesItem(snap) { menu.addItem(more) }
        let ssh = sshMenu(snap)
        ssh.image = UI.icon("terminal")
        menu.addItem(ssh)
        let settings = settingsMenu(snap)
        settings.image = UI.icon("gearshape")
        menu.addItem(settings)
        menu.addItem(.separator())
        let about = ActionItem("关于 SSM Tunnel") { [weak self] in self?.about() }
        about.image = UI.icon("info.circle")
        menu.addItem(about)
        let quit = ActionItem("退出", key: "q") { NSApp.terminate(nil) }
        quit.image = UI.icon("power")
        menu.addItem(quit)
    }

    private func problemsItem(_ snap: Snapshot) -> NSMenuItem? {
        var rows: [(String, () -> Void)] = []
        for w in selfCheck?.warnings ?? [] { rows.append((w, { UI.inform("SSM Tunnel 自检", w, style: .warning) })) }
        if let err = snap.config.error {
            rows.append(("配置有错误，仍使用上一份配置：\(err)", { [weak self] in self?.editConfig() }))
        }
        guard !rows.isEmpty else { return nil }
        let item = NSMenuItem(title: "", action: nil, keyEquivalent: "")
        item.attributedTitle = NSAttributedString(string: "⚠ \(rows.count) 个问题", attributes: [.foregroundColor: NSColor.systemOrange])
        let sub = NSMenu()
        sub.autoenablesItems = false
        for (text, act) in rows {
            let r = ActionItem(UI.short(text), act)
            r.toolTip = text
            sub.addItem(r)
        }
        item.submenu = sub
        return item
    }

    /// 按账号分组（4.4）：账号行（登录状态、账号 ID、剩余时间）下面直接列出它的隧道。
    /// 只显示 config.yaml 里用到的 profile，其余收进"其他 profile"；一个都没有时（新用户）全部显示。
    private func addAccountSections(_ snap: Snapshot) {
        let used = snap.accounts.filter { $0.inConfig == true }
        let main = used.isEmpty ? snap.accounts : used
        let byID = Dictionary(uniqueKeysWithValues: snap.tunnels.map { ($0.id, $0) })
        var profiles = main.map(\.profile)
        // 配置里写了、但 ~/.aws/config 里找不到的 profile：隧道照样列出，账号行说明原因。
        for g in snap.groups where !profiles.contains(g.profile) { profiles.append(g.profile) }
        for (n, name) in profiles.enumerated() {
            if n > 0 { menu.addItem(.separator()) }
            menu.addItem(accountItem(snap.accounts.first { $0.profile == name }, name, tabs: accountTabs(profiles.map { a in (a, snap.accounts.first { $0.profile == a }) })))
            let groups = snap.groups.filter { $0.profile == name }
            // 同一个账号的隧道跨 region 时，每个 region 一个小标题（"东京 · ap-northeast-1"）；只有一个 region 时不标。
            let multiRegion = Set(groups.map(\.region)).count > 1
            let names = groups.flatMap(\.tunnels).compactMap { byID[$0]?.name }
            let tunnelTabs = UI.tabs([names.map { ($0, UI.bold) }, [(":00000", UI.mono)]], gap: 16, min: 80)
            for g in groups {
                if multiRegion {
                    let h = UI.header(UI.regionLabel(g.region))
                    h.indentationLevel = 1
                    menu.addItem(h)
                }
                for id in g.tunnels { if let t = byID[id] { addTunnel(t, region: g.region, tabs: tunnelTabs) } }
            }
            if groups.isEmpty, snap.accounts.first(where: { $0.profile == name })?.allowed == true {
                let hint = ActionItem("还没有隧道：刷新实例列表") { [weak self] in self?.scan(name) }
                hint.indentationLevel = 1
                menu.addItem(hint)
            }
        }
    }

    /// "其他 profile"：~/.aws/config 里有、但 config.yaml 没用到的 profile。和 SSH、设置放在同一组。
    private func otherProfilesItem(_ snap: Snapshot) -> NSMenuItem? {
        let used = snap.accounts.filter { $0.inConfig == true }
        let more = used.isEmpty ? [] : snap.accounts.filter { $0.inConfig != true }
        guard !more.isEmpty else { return nil }
        let item = NSMenuItem(title: "其他 profile", action: nil, keyEquivalent: "")
        item.image = UI.icon("person.2")
        let sub = NSMenu()
        sub.autoenablesItems = false
        let tabs = accountTabs(more.map { ($0.profile, $0) })
        for a in more { sub.addItem(accountItem(a, a.profile, tabs: tabs)) }
        item.submenu = sub
        return item
    }

    private func accountTabs(_ rows: [(String, Account?)]) -> [CGFloat] {
        // 一个账号 ID 都没有时（都没登录过）省掉这一列，免得中间空出一大块。
        let ids = rows.map { ($0.1?.accountId ?? "", UI.mono) }
        let names = rows.map { ($0.0, UI.bold) }
        return ids.allSatisfy { $0.0.isEmpty } ? UI.tabs([names], gap: 20) : UI.tabs([names, ids], gap: 20)
    }

    private func accountItem(_ a: Account?, _ profile: String, tabs: [CGFloat]) -> NSMenuItem {
        let right: String
        let mark: (String, NSColor)
        let allowed = a?.allowed ?? false
        if let op = busy[profile] {
            mark = ("ellipsis.circle.fill", .systemBlue)
            right = op
        } else if let a, !a.allowed {
            // 不可用的 profile 灰显并写明原因，不要直接隐藏（4.2）。
            mark = ("xmark.circle", .tertiaryLabelColor)
            right = UI.short(a.reason ?? "不可用", 16)
        } else if a == nil {
            mark = ("xmark.circle", .tertiaryLabelColor)
            right = "不在 ~/.aws/config 里"
        } else if a!.loggedIn {
            mark = ("checkmark.circle.fill", .systemGreen)
            right = a!.expiresIn ?? "已登录"
        } else if a!.expiresIn == "已过期" {
            mark = ("exclamationmark.circle.fill", .systemOrange)
            right = "已过期"
        } else {
            // 未登录是常态（比如还没用到这个账号），不用红色；红色、橙色只留给真正需要处理的问题。
            mark = ("circle.dashed", .secondaryLabelColor)
            right = "未登录"
        }
        let item = ActionItem("", nil)
        if allowed, let a {
            // 每个可用的 profile 都能刷新实例列表，不管登录没有：凭证无效时会提示先登录（4.3）。
            let sub = NSMenu()
            sub.autoenablesItems = false
            let idle = busy[profile] == nil
            sub.addItem(ActionItem(a.loggedIn ? "重新登录" : "登录…", idle ? { [weak self] in self?.login(profile, force: a.loggedIn) } : nil))
            sub.addItem(ActionItem("刷新实例列表", idle ? { [weak self] in self?.scan(profile) } : nil))
            if a.loggedIn {
                sub.addItem(.separator())
                sub.addItem(ActionItem("注销") { [weak self] in
                    self?.core.call("profile.logout", ["profile": profile], as: Empty.self) { _ in self?.refresh() }
                })
            }
            item.submenu = sub
            item.isEnabled = true
        }
        if let r = a?.reason, !allowed { item.toolTip = r }
        item.image = UI.symbol(mark.0, mark.1)
        var cols: [(String, NSFont, NSColor)] = [(profile, UI.bold, allowed ? .labelColor : .tertiaryLabelColor)]
        if tabs.count > 1 { cols.append((a?.accountId ?? "", UI.mono, .secondaryLabelColor)) }
        cols.append((right, UI.small, busy[profile] != nil ? .systemBlue : (allowed ? .secondaryLabelColor : .tertiaryLabelColor)))
        item.attributedTitle = UI.row(cols, tabs: tabs)
        return item
    }

    /// 隧道行，以及按住 ⌥ 时替换它的"连接 / 断开"快捷项（备用菜单项，紧跟在主菜单项后面）。
    private func addTunnel(_ t: TunnelStatus, region: String, tabs: [CGFloat]) {
        menu.addItem(tunnelItem(t, region: region, tabs: tabs))
        let running = ["connected", "connecting", "retrying"].contains(t.state)
        guard running || t.instance?.gone != true else { return }
        let alt = ActionItem(running ? "断开 \(t.name)" : "连接 \(t.name)") { [weak self] in
            if running {
                self?.core.call("tunnel.disconnect", ["id": t.id], as: Empty.self) { _ in }
            } else if let why = UI.offlineReason(t) {
                guard UI.confirm("\(why)，仍然尝试连接？", "这是 SSM 的缓存状态，实例也可能其实能连。", ok: "仍然连接") else { return }
                self?.connect(t, force: true)
            } else {
                self?.connect(t, force: t.state == "no_access")
            }
        }
        alt.image = UI.symbol(running ? "stop.circle" : "play.circle", running ? .systemRed : .systemGreen)
        alt.indentationLevel = 1
        alt.isAlternate = true
        alt.keyEquivalentModifierMask = .option
        menu.addItem(alt)
    }

    private func tunnelItem(_ t: TunnelStatus, region: String, tabs: [CGFloat]) -> NSMenuItem {
        let item = NSMenuItem()
        let shown = UI.display(t)
        item.image = shown.icon
        item.indentationLevel = 1
        var status = shown.text
        if t.rdpReady == true { status = "RDP 凭据已就绪" + (status.isEmpty ? "" : " · " + status) }
        if t.instance?.oldAgent == true { status += (status.isEmpty ? "" : " · ") + "①" }
        let healthy = ["connected", "disconnected"].contains(t.state) && !shown.dim && shown.text == UI.stateText(t)
        item.attributedTitle = UI.row([
            (t.name, UI.bold, shown.dim ? .tertiaryLabelColor : .labelColor),
            (healthy ? ":\(t.localPort)" : "", UI.mono, .labelColor),
            (status, UI.small, shown.color),
        ], tabs: tabs)
        var tip = [infos[t.id]?.target, UI.regionLabel(region)].compactMap { $0 }.joined(separator: " · ")
        tip += "\n按住 ⌥ 可以直接\(["connected", "connecting", "retrying"].contains(t.state) ? "断开" : "连接")"
        if t.instance?.oldAgent == true { tip += "\n① SSM Agent 低于 3.0.222，同时只支持一条连接" }
        if let err = t.lastError, !err.isEmpty { tip += "\n" + err }
        item.toolTip = tip.isEmpty ? nil : tip

        let sub = NSMenu()
        sub.autoenablesItems = false
        let running = ["connected", "connecting", "retrying"].contains(t.state)
        if running {
            sub.addItem(ActionItem("断开") { [weak self] in
                self?.core.call("tunnel.disconnect", ["id": t.id], as: Empty.self) { _ in }
            })
        } else if t.instance?.gone != true {
            sub.addItem(ActionItem("连接") { [weak self] in
                if let why = UI.offlineReason(t) {
                    // PingStatus 是缓存值：实例也可能其实能连，提供"仍然尝试连接"，不能把用户堵死（4.5）。
                    guard UI.confirm("\(why)，仍然尝试连接？", "这是 SSM 的缓存状态，实例也可能其实能连。", ok: "仍然连接") else { return }
                    self?.connect(t, force: true)
                } else {
                    self?.connect(t, force: t.state == "no_access")
                }
            })
        } else {
            // 实例已不存在：配置里保留，由用户自己决定要不要删（4.3）。
            let gone = ActionItem("实例已不存在", nil)
            gone.toolTip = "可以在配置里删掉这条隧道"
            sub.addItem(gone)
        }
        sub.addItem(infoMenuItem(t))
        sub.addItem(ActionItem("详情…") { [weak self] in self?.details(t) })
        if infos[t.id]?.kind == "rdp" {
            sub.addItem(.separator())
            if t.rdpReady == true {
                sub.addItem(ActionItem("复制 RDP 密码") { [weak self] in
                    // 界面拿不到明文：由 core 自己写剪贴板（4.11）。
                    self?.core.call("tunnel.copySecret", ["id": t.id], as: Empty.self) { r in
                        if case .failure(let e) = r { UI.inform("复制失败", e.localizedDescription, style: .warning) }
                    }
                })
            }
            sub.addItem(ActionItem("删除实例上的 ssmt-* 账号…") { [weak self] in self?.rdpForget(t) })
        }
        item.submenu = sub
        return item
    }

    /// 连接信息：每一项点击即可复制（4.10.1）。全部来自 core 校验过的配置，只复制、不执行。
    /// 命令行太长，只放"复制 SSH 命令"这样的操作，完整命令在 tooltip 里，不把菜单撑宽。
    private func infoMenuItem(_ t: TunnelStatus) -> NSMenuItem {
        let item = NSMenuItem(title: "连接信息", action: nil, keyEquivalent: "")
        let sub = NSMenu()
        sub.autoenablesItems = false
        guard let info = infos[t.id] else {
            sub.addItem(ActionItem("加载中…", nil))
            item.submenu = sub
            return item
        }
        let commands = ["ssh_command": "复制 SSH 命令", "scp_command": "复制 scp 命令"]
        let labelTab = UI.tabs([info.items.filter { commands[$0.key] == nil }.map { ($0.label, NSFont.menuFont(ofSize: 0)) }], gap: 16, min: 40)
        for it in info.items where commands[it.key] == nil {
            let row = ActionItem("") { [weak self] in self?.copied(it.value) }
            row.image = UI.icon("doc.on.doc")
            row.attributedTitle = UI.row([(it.label, NSFont.menuFont(ofSize: 0), .secondaryLabelColor),
                                          (it.value, UI.mono, .labelColor)], tabs: labelTab)
            row.toolTip = (it.note.map { $0 + "\n" } ?? "") + "点击复制"
            sub.addItem(row)
        }
        if let remark = info.remark { sub.addItem(UI.header(UI.short(remark, 36))) }
        sub.addItem(.separator())
        for it in info.items {
            guard let title = commands[it.key] else { continue }
            let row = ActionItem(title) { [weak self] in self?.copied(it.value) }
            row.image = UI.icon("terminal")
            row.toolTip = it.value
            sub.addItem(row)
        }
        let all = ActionItem("复制全部") { [weak self] in self?.copied(Self.infoText(info)) }
        all.image = UI.icon("doc.on.clipboard")
        sub.addItem(all)
        item.submenu = sub
        return item
    }

    /// 复制并给一点反馈：菜单点完就关了，托盘图标短暂变成对勾。
    private func copied(_ s: String) {
        UI.copy(s)
        flashIcon = true
        updateIcon()
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.2) { [weak self] in
            self?.flashIcon = false
            self?.updateIcon()
        }
    }

    static func infoText(_ info: ConnectInfo) -> String {
        var s = "\(info.tunnel)（\(info.profile) · \(info.region) · \(info.target)）\n"
        for it in info.items { s += "\(it.label)  \(it.value)\n" }
        if let r = info.remark { s += r + "\n" }
        return s
    }

    /// SSH：app 管理的密钥和 ssh_config 片段、known_hosts 清理（4.6、4.10.2）。
    private func sshMenu(_ snap: Snapshot) -> NSMenuItem {
        let item = NSMenuItem(title: "SSH", action: nil, keyEquivalent: "")
        let sub = NSMenu()
        sub.autoenablesItems = false
        sub.addItem(UI.header("密钥"))
        if let k = snap.sshKey {
            let fp = ActionItem(UI.short(k.fingerprint, 26), nil)
            fp.toolTip = k.fingerprint
            sub.addItem(fp)
            sub.addItem(ActionItem("复制公钥") { UI.copy(k.publicKey) })
            sub.addItem(ActionItem("轮换…") { [weak self] in
                guard UI.confirm("轮换 app 管理的 SSH 密钥？",
                                 "实例上不保存公钥，不需要去实例上做任何事；已建立的 SSH 连接不受影响。\nTermius 这类把私钥导入自己密钥库的工具，轮换后需要重新导入。",
                                 ok: "轮换") else { return }
                self?.core.call("sshkey.rotate", as: KeyInfo.self) { r in
                    switch r {
                    case .success(let k): UI.inform("已轮换", "新指纹 \(k.fingerprint)")
                    case .failure(let e): UI.inform("轮换失败", e.localizedDescription, style: .warning)
                    }
                    self?.refresh()
                }
            })
        } else {
            let none = ActionItem("尚未生成", nil)
            none.toolTip = "第一次连接 SSH 隧道时自动生成"
            sub.addItem(none)
            sub.addItem(ActionItem("现在生成") { [weak self] in
                self?.core.call("sshkey.generate", as: KeyInfo.self) { _ in self?.refresh() }
            })
        }
        sub.addItem(ActionItem("打开密钥目录") {
            NSWorkspace.shared.open(CoreClient.home.appendingPathComponent(".ssh/ssm-tunnel"))
        })
        sub.addItem(.separator())
        sub.addItem(UI.header("ssh_config"))
        // app 不修改用户的 ~/.ssh/config，只提供 Include 行让用户自己添加（4.10.2）。
        sub.addItem(ActionItem("复制 Include 行") {
            UI.copy("Include ~/.ssh/ssm-tunnel/ssh_config")
            UI.inform("已复制", "把它加到 ~/.ssh/config 的开头（第一个 Host 块之前），否则会被前面的 Host 块吞掉。")
        })
        sub.addItem(ActionItem("打开 ssh_config") {
            UI.openInEditor(CoreClient.home.appendingPathComponent(".ssh/ssm-tunnel/ssh_config").path)
        })
        sub.addItem(.separator())
        sub.addItem(UI.header("known_hosts"))
        sub.addItem(ActionItem("清理已不存在的实例…") { [weak self] in self?.hostKeyBatch("stale") })
        sub.addItem(ActionItem("清除全部主机密钥记录…") { [weak self] in self?.hostKeyBatch("all") })
        item.submenu = sub
        return item
    }

    private func settingsMenu(_ snap: Snapshot) -> NSMenuItem {
        let item = NSMenuItem(title: "设置", action: nil, keyEquivalent: "")
        let sub = NSMenu()
        sub.autoenablesItems = false
        let auto = ActionItem("自动登录上次的 profile") { [weak self] in
            self?.core.call("settings.set", ["key": "autoLogin", "value": snap.autoLogin ? "false" : "true"], as: Empty.self) { _ in self?.refresh() }
        }
        auto.state = snap.autoLogin ? .on : .off
        sub.addItem(auto)
        sub.addItem(loginItem())
        sub.addItem(.separator())
        sub.addItem(ActionItem("编辑配置", key: "e") { [weak self] in self?.editConfig() })
        sub.addItem(ActionItem("重新加载配置", key: "r") { [weak self] in self?.core.call("config.reload", as: Empty.self) { _ in } })
        // "打开日志目录"在"关于"里，和"复制诊断信息"放在一起；core 出错时菜单顶部也会直接给出。
        item.submenu = sub
        return item
    }

    // MARK: - 操作

    /// 正在进行的账号操作（"登录中…"、"扫描中…"）：点了立刻在账号行和托盘图标上看得到，不用干等。
    private var busy: [String: String] = [:]

    private func setBusy(_ profile: String, _ op: String?) {
        busy[profile] = op
        rebuild()
    }

    private func login(_ profile: String, force: Bool = false, thenScan: Bool = false) {
        let hadTunnels = snapshot?.groups.contains { $0.profile == profile } ?? false
        let sso = snapshot?.accounts.first { $0.profile == profile }?.kind == "sso"
        setBusy(profile, sso ? "登录中…（在浏览器里完成）" : "登录中…")
        core.call("profile.login", ["profile": profile, "force": force], as: [String: String].self) { [weak self] r in
            self?.setBusy(profile, nil)
            switch r {
            case .success:
                self?.refresh()
                // 首次登录、配置里还没有它的隧道时，触发实例发现（4.3）；从"刷新实例列表"过来的也接着扫描。
                if !hadTunnels || thenScan { self?.scan(profile) }
            case .failure(let e):
                UI.inform("\(profile) 登录失败", e.localizedDescription, style: .warning)
            }
        }
    }

    private func connect(_ t: TunnelStatus, force: Bool) {
        core.call("tunnel.connect", ["id": t.id, "force": force], as: Empty.self) { r in
            if case .failure(let e) = r { UI.inform("连接失败", e.localizedDescription, style: .warning) }
        }
    }

    /// 刷新实例列表：立刻打开窗口显示进度（core 推送 scan.progress），扫完换成结果（4.3）。
    private func scan(_ profile: String, allRegions: Bool = false, window: ScanWindowController? = nil) {
        let wc = window ?? ScanWindowController(profile: profile, onApply: { [weak self] v, ids in
            self?.core.call("discovery.apply", ["scanId": v.scanId, "instanceIds": ids], as: [String: Int].self) { r in
                if case .failure(let e) = r { UI.inform("写入失败", e.localizedDescription, style: .warning) }
                self?.refresh()
            }
        }, onScanAll: { [weak self] in
            guard let self, let wc = self.scanWindow else { return }
            self.scan(profile, allRegions: true, window: wc)
        })
        if scanWindow !== wc { scanWindow?.close() }
        scanWindow = wc
        if window == nil {
            NSApp.activate(ignoringOtherApps: true)
            wc.showWindow(nil)
        }
        setBusy(profile, "扫描中…")
        core.call("discovery.scan", ["profile": profile, "allRegions": allRegions], as: ScanView.self) { [weak self, weak wc] r in
            self?.setBusy(profile, nil)
            guard let self, let wc, !wc.closed else { return } // 用户已经关掉窗口：结果丢掉
            switch r {
            case .success(let v):
                wc.model.phase = .done(v)
            case .failure(let e as RPCError) where e.code == CoreClient.needsLogin:
                // 凭证无效或过期：不只是报错，直接提供登录，登录成功后接着扫描。
                wc.close()
                if UI.confirm("\(profile) 需要先登录", "刷新实例列表要用 \(profile) 的凭证，但它现在无效或已过期。", ok: "登录") {
                    self.login(profile, thenScan: true)
                }
            case .failure(let e):
                wc.model.phase = .failed(e.localizedDescription)
            }
        }
    }

    /// 打开着的详情窗口，按隧道标识。状态变化时刷新内容。
    private var detailWindows: [String: DetailsWindowController] = [:]

    func details(_ t: TunnelStatus) {
        if let wc = detailWindows[t.id] {
            NSApp.activate(ignoringOtherApps: true)
            wc.showWindow(nil)
            return
        }
        // 先用缓存打开（不调 AWS），再在后台刷新一次实例信息（core 那边有频率限制）。
        core.call("tunnel.details", ["id": t.id, "refresh": false], as: DetailsView.self) { [weak self] r in
            guard let self else { return }
            guard case .success(let v) = r else {
                if case .failure(let e) = r { UI.inform("读取详情失败", e.localizedDescription, style: .warning) }
                return
            }
            let model = DetailsModel(v)
            model.onRefresh = { [weak self, weak model] in
                guard let model else { return }
                self?.loadDetails(model, refresh: true)
            }
            model.onToggle = { [weak self, weak model] in
                guard let self, let model else { return }
                let cur = model.view.tunnel
                if ["connected", "connecting", "retrying"].contains(cur.state) {
                    self.core.call("tunnel.disconnect", ["id": cur.id], as: Empty.self) { _ in }
                } else if let why = UI.offlineReason(cur) {
                    // 和菜单里一样：PingStatus 是缓存值，提醒一下但允许仍然尝试（4.5）。
                    guard UI.confirm("\(why)，仍然尝试连接？", "这是 SSM 的缓存状态，实例也可能其实能连。", ok: "仍然连接") else { return }
                    self.connect(cur, force: true)
                } else {
                    self.connect(cur, force: cur.state == "no_access")
                }
            }
            model.onCopyInfo = { [weak self, weak model] in
                guard let self, let model, let info = self.infos[model.id] else { return }
                self.copied(Self.infoText(info))
            }
            model.onForgetHostKey = { [weak self, weak model] in
                guard let model else { return }
                self?.forgetHostKey(model.view.tunnel)
            }
            let wc = DetailsWindowController(model: model)
            wc.onClose = { [weak self] in self?.detailWindows[t.id] = nil }
            self.detailWindows[t.id] = wc
            NSApp.activate(ignoringOtherApps: true)
            wc.showWindow(nil)
            self.loadDetails(model, refresh: true)
        }
    }

    private func loadDetails(_ model: DetailsModel, refresh: Bool) {
        if refresh { model.refreshing = true }
        core.call("tunnel.details", ["id": model.id, "refresh": refresh], as: DetailsView.self) { [weak model] r in
            guard let model else { return }
            if refresh { model.refreshing = false }
            switch r {
            case .success(let v):
                model.view = v
                model.error = nil
            case .failure(let e as RPCError) where e.code == CoreClient.needsLogin:
                model.error = "凭证无效或已过期，登录后才能刷新实例信息"
            case .failure(let e):
                model.error = "刷新失败：\(UI.short(e.localizedDescription, 60))"
            }
        }
    }

    /// 状态变化后更新打开着的详情窗口（只读缓存，不调 AWS）。
    private func refreshDetailWindows() {
        for wc in detailWindows.values { loadDetails(wc.model, refresh: false) }
    }

    private func forgetHostKey(_ t: TunnelStatus) {
        core.call("hostkey.forget", ["scope": "tunnel", "id": t.id], as: HostKeyView.self) { r in
            switch r {
            case .success(let v):
                UI.inform(v.entries.isEmpty ? "没有这台实例的记录" : "已清除 \(v.entries.count) 条主机密钥记录",
                          v.backup.map { "原文件备份在 \($0)" } ?? "")
            case .failure(let e):
                UI.inform("清除失败", e.localizedDescription, style: .warning)
            }
        }
    }

    /// 清理 known_hosts：先列出将要删除的条目让用户确认，完成后报告删了几条（4.6）。
    private func hostKeyBatch(_ scope: String) {
        core.call("hostkey.preview", ["scope": scope], as: HostKeyView.self) { [weak self] r in
            guard case .success(let v) = r else {
                if case .failure(let e) = r { UI.inform("预览失败", e.localizedDescription, style: .warning) }
                return
            }
            let skipped = (v.skipped ?? [:]).map { "\($0.key)：\($0.value)" }.joined(separator: "\n")
            if v.entries.isEmpty {
                UI.inform("无需清理", skipped.isEmpty ? "\(v.path) 里没有要删除的记录" : "以下 profile 没能扫描：\n\(skipped)")
                return
            }
            var body = v.entries.map { "第 \($0.line) 行  \($0.host)  \($0.keyType)" }.joined(separator: "\n")
            if v.hashed > 0 { body += "\n\n另有 \(v.hashed) 条哈希形式的记录无法判断归属，需要时请手工处理。" }
            guard UI.confirm("将从 \(v.path) 删除 \(v.entries.count) 条记录", body, ok: "删除") else { return }
            self?.core.call("hostkey.forget", ["scope": scope], as: HostKeyView.self) { r in
                switch r {
                case .success(let done): UI.inform("已删除 \(done.entries.count) 条记录", done.backup.map { "原文件备份在 \($0)" } ?? "")
                case .failure(let e): UI.inform("清理失败", e.localizedDescription, style: .warning)
                }
            }
        }
    }

    /// 删除账号是破坏性操作：每次都要确认，并列出待删的账号名（4.11）。
    private func rdpForget(_ t: TunnelStatus) {
        core.call("rdp.list", ["id": t.id], as: [String: [String]].self) { [weak self] r in
            switch r {
            case .success(let v):
                let users = v["users"] ?? []
                if users.isEmpty {
                    UI.inform("这台实例上没有 ssmt- 账号")
                    return
                }
                guard UI.confirm("删除 \(t.name) 上的 \(users.count) 个账号？",
                                 users.joined(separator: "\n") + "\n\n只删 ssmt- 前缀的账号。", ok: "删除") else { return }
                self?.core.call("rdp.forget", ["id": t.id, "users": users], as: [String: [String]].self) { r in
                    switch r {
                    case .success(let d): UI.inform("已删除 \(d["deleted"]?.count ?? 0) 个账号")
                    case .failure(let e): UI.inform("删除失败", e.localizedDescription, style: .warning)
                    }
                }
            case .failure(let e):
                UI.inform("列出账号失败", e.localizedDescription, style: .warning)
            }
        }
    }

    private func editConfig() {
        core.call("config.path", as: [String: String].self) { r in
            guard case .success(let v) = r, let path = v["path"] else { return }
            if !FileManager.default.fileExists(atPath: path) {
                // 界面不写配置文件：配置由实例发现生成，或者用户自己创建。
                UI.inform("配置文件还不存在", "\(path)\n\n登录一个 profile 并刷新实例列表，确认后会自动生成。")
                return
            }
            UI.openInEditor(path)
        }
    }

    /// 开机自启（4.9，可选）：SMAppService 把 app 自己注册为登录项。默认关闭。
    private func loginItem() -> NSMenuItem {
        let svc = SMAppService.mainApp
        let item = ActionItem("登录 Mac 时启动") { [weak self] in
            do {
                if svc.status == .enabled { try svc.unregister() } else { try svc.register() }
            } catch {
                UI.inform("设置登录时启动失败", error.localizedDescription, style: .warning)
            }
            if svc.status == .requiresApproval {
                UI.inform("需要在系统设置里允许", "系统设置 › 通用 › 登录项 里打开 SSM Tunnel。")
                SMAppService.openSystemSettingsLoginItems()
            }
            self?.rebuild()
        }
        item.state = svc.status == .enabled ? .on : (svc.status == .requiresApproval ? .mixed : .off)
        return item
    }

    private var aboutWindow: AboutWindowController?

    func about() {
        core.call("config.path", as: [String: String].self) { [weak self] r in
            guard let self else { return }
            let path = (try? r.get())?["path"] ?? ""
            self.aboutWindow?.close()
            let wc = AboutWindowController(info: AboutInfo.current(coreVersion: self.coreVersion, selfCheck: self.selfCheck), configPath: path)
            self.aboutWindow = wc
            NSApp.activate(ignoringOtherApps: true)
            wc.showWindow(nil)
        }
    }
}

/// 解析结构不固定的 JSON 结果（比如 hello 的 version）。
struct AnyDecodable: Decodable {
    let string: String?
    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if let s = try? c.decode(String.self) { string = s } else if let i = try? c.decode(Int.self) { string = String(i) } else { string = nil }
    }
}
