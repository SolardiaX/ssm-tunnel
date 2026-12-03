import AppKit
import ServiceManagement
import os

let log = Logger(subsystem: Bundle.main.bundleIdentifier ?? "ssm-tunnel", category: "ui")

/// The menu bar app: shows the menu, turns user actions into RPC calls, and shows state and notifications pushed by the core.
/// **The UI never reads or writes the config file, never calls AWS, and never handles credentials or keys** (5.2).
final class AppController: NSObject, NSApplicationDelegate, NSMenuDelegate {
    let core = CoreClient()
    private let notifier = Notifier()
    /// Operation hints under the menu bar icon (4.4).
    let hints = HintCenter()
    /// Tunnels whose connect or disconnect the user just started: their outcome becomes a hint instead of a system
    /// notification (4.4). Cleared on the outcome, or after 10 minutes (an instance start takes at most 5).
    private var watching: [String: (op: WatchOp, since: Date)] = [:]
    private enum WatchOp { case connect, disconnect }
    private var statusItem: NSStatusItem!
    let menu = NSMenu()

    private(set) var snapshot: Snapshot?
    private(set) var selfCheck: SelfCheck?
    private(set) var infos: [String: ConnectInfo] = [:]
    private var coreVersion = ""
    private var coreDown: String?
    private var scanWindow: ScanWindowController?
    private var quitting = false
    /// Never rebuild while the menu is open: removeAllItems empties it for an instant and AppKit closes the open menu.
    /// Don't track this with paired menuWillOpen / menuDidClose: an unpaired menuWillOpen has been observed, which left
    /// the flag stuck "open" and deferred every rebuild, so the menu stayed stale. Check the run loop's tracking mode instead.
    private var menuOpen: Bool { simulatedMenuOpen || RunLoop.current.currentMode == .eventTracking }
    /// For the test driver: pretend the menu is open (a real open is detected from the tracking mode).
    var simulatedMenuOpen = false
    private var flushScheduled = false
    private var stateError: String?
    /// Something was just copied: the menu bar icon briefly shows a check mark.
    private var flashIcon = false
    private var needsRebuild = false

    // MARK: - Launch

    func applicationDidFinishLaunching(_ note: Notification) {
        statusItem = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        statusItem.menu = menu
        menu.delegate = self
        menu.autoenablesItems = false
        rebuild() // Show "Starting…" until the first snapshot arrives: AppKit doesn't show an empty menu at all

        notifier.onAction = { [weak self] action, tunnel, profile in self?.notificationAction(action, tunnel, profile) }
        notifier.setUp()
        hints.anchor = statusItem.button
        hints.menuOpen = { [weak self] in self?.menuOpen ?? false }

        core.onNotification = { [weak self] method, data in self?.coreNotification(method, data) }
        core.onRequest = { [weak self] method, data, reply in self?.coreRequest(method, data, reply) }
        core.onExit = { [weak self] code in self?.coreExited(code) }
        NotificationCenter.default.addObserver(forName: L10n.changed, object: nil, queue: .main) { [weak self] _ in
            self?.notifier.registerCategories()
            self?.rebuild()
        }
        startCore()
        // Refresh periodically while the menu is closed (time left, config errors…) so it opens up to date.
        Timer.scheduledTimer(withTimeInterval: 30, repeats: true) { [weak self] _ in
            guard let self, !self.menuOpen, self.coreDown == nil else { return }
            self.refresh()
        }
        #if DEBUG
        if ProcessInfo.processInfo.environment["SSMT_UI_SELFTEST"] != nil { UISelfTest(app: self).run() }
        #endif
    }

    /// For the test driver: refresh state and rebuild the menu (normally triggered by the menu closing).
    func refreshForTest() { refresh() }

    #if DEBUG
    /// For the test driver: mark a tunnel as connecting at the user's request (no RPC), and feed core events.
    func watchForTest(_ id: String) { watch(id, .connect) }
    func coreEventForTest(_ method: String, _ json: String) { coreNotification(method, Data(json.utf8)) }
    #endif

    private func startCore() {
        coreDown = nil
        log.info("starting core: \(CoreClient.corePath()?.path ?? "not found", privacy: .public)")
        do {
            try core.start()
        } catch {
            log.error("core failed to start: \(error.localizedDescription, privacy: .public)")
            coreDown = error.userMessage
            rebuild()
            return
        }
        core.call("hello", ["protocol": CoreClient.protocolVersion, "client": "SSM Tunnel.app"], as: [String: AnyDecodable].self) { [weak self] r in
            switch r {
            case .success(let v):
                log.info("hello ok, core \(v["version"]?.string ?? "?", privacy: .public)")
                self?.coreVersion = v["version"]?.string ?? ""
                self?.refresh()
            case .failure(let e):
                log.error("hello failed: \(e.localizedDescription, privacy: .public)")
                // Refuse to work on a protocol mismatch and suggest reinstalling (5.4).
                self?.coreDown = e.userMessage
                self?.rebuild()
            }
        }
    }

    private func coreExited(_ code: Int32) {
        if quitting { return } // the timer in applicationShouldTerminate finishes quitting
        // The core exited unexpectedly: show the error and offer "Restart" (5.4).
        coreDown = L("ui.core_exited", ["code": Int(code)])
        snapshot = nil
        rebuild()
    }

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        if quitting || coreDown != nil || core.hasExited { return .terminateNow }
        // Quit: close the pipe; the core disconnects every tunnel, ends its child processes and exits; then the UI exits (section 3, step 7).
        quitting = true
        core.stop()
        // After .terminateLater the main thread runs a modal loop and the GCD main queue doesn't run:
        // poll for the core's exit with a timer that is also registered in the modal mode, for up to 45 s.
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

    // MARK: - Core events

    private func coreNotification(_ method: String, _ data: Data) {
        switch method {
        case "state.changed":
            if let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any], obj["accounts"] != nil {
                refresh() // an account's sign-in state changed
            } else if let wrap = try? JSONDecoder().decode([String: TunnelStatus].self, from: data), let t = wrap["tunnel"],
               var snap = snapshot, let i = snap.tunnels.firstIndex(where: { $0.id == t.id }) {
                #if DEBUG
                if ProcessInfo.processInfo.environment["SSMT_UI_TRACE"] != nil {
                    print("TRACE \(Date().timeIntervalSince1970) state.changed \(t.name) \(t.state) rev=\(t.rev ?? 0) old=\(snap.tunnels[i].rev ?? 0)")
                }
                #endif
                let old = snap.tunnels[i]
                snap.tunnels[i] = merge(t, over: snap.tunnels[i])
                snapshot = snap
                rebuild()
                refreshDetailWindows()
                tunnelHint(old: old, new: snap.tunnels[i])
            }
        case "login.prompt":
            // SSO sign-in (4.2): open the AWS verification page and show the code it displays, so the user can
            // check they match. Only AWS sign-in pages over https are opened.
            if let p = try? JSONDecoder().decode(LoginPrompt.self, from: data), let url = URL(string: p.url), UI.trustedSSOPage(url) {
                busy[p.profile] = L("account.signing_in_code", ["code": p.userCode])
                rebuild()
                NSWorkspace.shared.open(url)
            }
        case "scan.progress":
            if let p = try? JSONDecoder().decode(ScanProgress.self, from: data), let wc = scanWindow, wc.model.profile == p.profile {
                wc.model.progress(p)
            }
        case "notify":
            if let e = try? JSONDecoder().decode(NotifyEvent.self, from: data) {
                present(e)
                refresh() // config reloads, expired credentials etc. all affect the menu
            }
        default:
            break // log: already in core.log
        }
    }

    private func coreRequest(_ method: String, _ data: Data, _ reply: @escaping (Encodable) -> Void) {
        guard method == "confirm.request", let c = try? JSONDecoder().decode(Confirmation.self, from: data) else {
            reply(["ok": false])
            return
        }
        reply(["ok": UI.confirm(c.text, L10n.format(L("msg.\(c.key).body"), Self.plain(c.args)), ok: L("msg.\(c.key).ok"))])
    }

    static func plain(_ args: [String: JSONValue]?) -> [String: Any] {
        (args ?? [:]).mapValues { $0 as Any }
    }

    private func notificationAction(_ action: String, _ tunnel: String, _ profile: String) {
        let t = snapshot?.tunnels.first(where: { $0.name == tunnel })
        switch action {
        case "login":
            // Sign-in notifications carry the profile; tunnel ones are resolved through the tunnel's group.
            if !profile.isEmpty {
                login(profile, force: true)
            } else if let t, let g = snapshot?.groups.first(where: { $0.tunnels.contains(t.id) }) {
                login(g.profile, force: true)
            }
        case "force-connect":
            if let t { connect(t, force: true) }
        case "start-connect":
            // The notification button is not the confirmation: starting an instance is confirmed in a dialog (4.5).
            if let t, UI.confirmStart(t) { connect(t, force: false, start: true) }
        case "edit-config":
            editConfig()
        default:
            break
        }
    }

    // MARK: - State

    #if DEBUG
    /// Demo mode for README screenshots (SSMT_UI_DEMO): a fixed, made-up state instead of the core's.
    private var demo = false

    func loadDemo(_ s: StateResult, infos: [String: ConnectInfo]) {
        demo = true
        snapshot = s.state
        selfCheck = s.selfCheck
        self.infos = infos
        rebuild()
    }
    #endif

    private func refresh() {
        #if DEBUG
        if demo { return rebuild() }
        #endif
        core.call("state.get", as: StateResult.self) { [weak self] r in
            guard let self else { return }
            if case .failure(let e) = r {
                log.error("state.get failed: \(String(describing: e), privacy: .public)")
                // Say so in the menu instead of silently keeping an empty or stale one.
                if self.snapshot == nil {
                    self.stateError = e.userMessage
                    self.rebuild()
                }
                return
            }
            guard case .success(let s) = r else { return }
            self.stateError = nil
            var fresh = s.state
            let old = Dictionary((self.snapshot?.tunnels ?? []).map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
            fresh.tunnels = fresh.tunnels.map { self.merge($0, over: old[$0.id]) }
            self.snapshot = fresh
            self.selfCheck = s.selfCheck
            self.rebuild()
            self.refreshDetailWindows()
            // Rebuild once connection info arrives, otherwise "Connection Info" keeps showing "Loading…".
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
        log.info("menu opened, \(menu.items.count) items")
        notifier.checkAvailable() // for the note under "Show Operation Hints"
        #if DEBUG
        if ProcessInfo.processInfo.environment["SSMT_UI_TRACE"] != nil { print("TRACE menuWillOpen \(menu === self.menu)") }
        #endif
    }

    func menuDidClose(_ menu: NSMenu) {
        log.info("menu closed")
        #if DEBUG
        if ProcessInfo.processInfo.environment["SSMT_UI_TRACE"] != nil { print("TRACE menuDidClose \(menu === self.menu)") }
        #endif
        // Apply state changes that arrived while open, and refresh so the next open is current (time left etc.).
        if needsRebuild { rebuild() }
        refresh()
        hints.menuClosed()
    }

    /// Animation of the "working" icon; runs only while something is in progress.
    private var iconTimer: Timer?
    private var iconPhase = 0

    private func updateIcon() {
        if coreDown != nil {
            stopIconAnimation()
            statusItem.button?.image = NSImage(systemSymbolName: "exclamationmark.triangle", accessibilityDescription: "SSM Tunnel")
            return
        }
        let connected = snapshot?.tunnels.contains { $0.state == "connected" } ?? false
        let working = !busy.isEmpty || (snapshot?.tunnels.contains { ["connecting", "retrying"].contains($0.state) } ?? false)
        let state: TrayIcon.State = flashIcon ? .copied : working ? .working(phase: iconPhase) : connected ? .connected : .idle
        statusItem.button?.image = TrayIcon.image(state)
        if working && !flashIcon {
            startIconAnimation()
        } else {
            stopIconAnimation()
        }
    }

    private func startIconAnimation() {
        guard iconTimer == nil else { return }
        // Common modes: keeps moving while the menu is open (event tracking).
        let t = Timer(timeInterval: 0.25, repeats: true) { [weak self] _ in
            guard let self else { return }
            self.iconPhase += 1
            self.updateIcon()
        }
        RunLoop.main.add(t, forMode: .common)
        iconTimer = t
    }

    private func stopIconAnimation() {
        iconTimer?.invalidate()
        iconTimer = nil
        iconPhase = 0
    }

    // MARK: - Menu

    /// A deferred rebuild runs once the main thread is back in the default mode (menu closed), without relying on menuDidClose.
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
            if ProcessInfo.processInfo.environment["SSMT_UI_TRACE"] != nil { print("TRACE rebuild deferred (menu open)") }
            #endif
            needsRebuild = true
            scheduleFlush()
            return
        }
        needsRebuild = false
        defer { log.info("menu rebuilt: \(self.menu.items.count) items, coreDown=\(self.coreDown ?? "nil", privacy: .public)") }
        menu.removeAllItems()
        if let down = coreDown {
            menu.addItem(ActionItem("⚠ \(UI.short(down))", nil))
            menu.addItem(ActionItem(L("menu.restart_core")) { [weak self] in self?.startCore() })
            menu.addItem(ActionItem(L("menu.open_logs")) { NSWorkspace.shared.open(CoreClient.logDir) })
            menu.addItem(.separator())
            menu.addItem(ActionItem(L("menu.quit"), key: "q") { NSApp.terminate(nil) })
            return
        }
        guard let snap = snapshot else {
            if let err = stateError {
                let item = ActionItem("⚠ " + L("menu.state_failed"), nil)
                item.toolTip = err
                menu.addItem(item)
                menu.addItem(ActionItem(L("menu.open_logs")) { NSWorkspace.shared.open(CoreClient.logDir) })
            } else {
                menu.addItem(ActionItem(L("menu.starting"), nil))
            }
            menu.addItem(ActionItem(L("menu.quit"), key: "q") { NSApp.terminate(nil) })
            return
        }

        // Self-check warnings and config errors collapse into one row at the top (4.9); details live in a submenu and dialogs so the menu stays narrow.
        if let p = problemsItem(snap) {
            menu.addItem(p)
            menu.addItem(.separator())
        }
        addAccountSections(snap)
        menu.addItem(.separator())
        // Hide "Disconnect All" when nothing runs rather than leaving a disabled item around.
        if snap.tunnels.contains(where: { ["connected", "connecting", "retrying"].contains($0.state) }) {
            let all = ActionItem(L("menu.disconnect_all")) { [weak self] in self?.core.call("tunnel.disconnectAll", as: Empty.self) { _ in } }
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
        let about = ActionItem(L("menu.about")) { [weak self] in self?.about() }
        about.image = UI.icon("info.circle")
        menu.addItem(about)
        let quit = ActionItem(L("menu.quit"), key: "q") { NSApp.terminate(nil) }
        quit.image = UI.icon("power")
        menu.addItem(quit)
    }

    private func problemsItem(_ snap: Snapshot) -> NSMenuItem? {
        var rows: [(String, () -> Void)] = []
        for w in selfCheck?.warnings ?? [] { rows.append((w.full, { UI.inform(L("alert.self_check"), w.full, style: .warning) })) }
        if let err = snap.config.error {
            let text = L("menu.config_error", ["error": err.full])
            rows.append((text, { [weak self] in self?.editConfig() }))
        }
        guard !rows.isEmpty else { return nil }
        let item = NSMenuItem(title: "", action: nil, keyEquivalent: "")
        item.attributedTitle = NSAttributedString(string: "⚠ " + L(rows.count == 1 ? "menu.problems.one" : "menu.problems", ["count": rows.count]), attributes: [.foregroundColor: NSColor.systemOrange])
        let sub = NSMenu()
        sub.autoenablesItems = false
        for (text, act) in rows {
            let r = ActionItem(UI.short(text, 60), act) // a submenu doesn't widen the main menu
            r.toolTip = text
            sub.addItem(r)
        }
        item.submenu = sub
        return item
    }

    /// Grouped by account (4.4): the account row (sign-in state, account ID, time left) with its tunnels right below.
    /// Only profiles used in config.yaml are shown; the rest go under "Other Profiles". With none (a new user) all are shown.
    private func addAccountSections(_ snap: Snapshot) {
        let used = snap.accounts.filter { $0.inConfig == true }
        let main = used.isEmpty ? snap.accounts : used
        let byID = Dictionary(uniqueKeysWithValues: snap.tunnels.map { ($0.id, $0) })
        var profiles = main.map(\.profile)
        // Profiles used in the config but missing from ~/.aws/config: still list the tunnels; the account row says why.
        for g in snap.groups where !profiles.contains(g.profile) { profiles.append(g.profile) }
        for (n, name) in profiles.enumerated() {
            if n > 0 { menu.addItem(.separator()) }
            menu.addItem(accountItem(snap.accounts.first { $0.profile == name }, name, tabs: accountTabs(profiles.map { a in (a, snap.accounts.first { $0.profile == a }) })))
            let groups = snap.groups.filter { $0.profile == name }
            // When an account's tunnels span regions, each region gets a subheader ("Tokyo · ap-northeast-1"); a single region gets none.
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
                let hint = ActionItem(L("menu.no_tunnels")) { [weak self] in self?.scan(name) }
                hint.indentationLevel = 1
                menu.addItem(hint)
            }
        }
    }

    /// "Other Profiles": profiles in ~/.aws/config that config.yaml doesn't use. Grouped with SSH and Settings.
    private func otherProfilesItem(_ snap: Snapshot) -> NSMenuItem? {
        let used = snap.accounts.filter { $0.inConfig == true }
        let more = used.isEmpty ? [] : snap.accounts.filter { $0.inConfig != true }
        guard !more.isEmpty else { return nil }
        let item = NSMenuItem(title: L("menu.other_profiles"), action: nil, keyEquivalent: "")
        item.image = UI.icon("person.2")
        let sub = NSMenu()
        sub.autoenablesItems = false
        let tabs = accountTabs(more.map { ($0.profile, $0) })
        for a in more { sub.addItem(accountItem(a, a.profile, tabs: tabs)) }
        item.submenu = sub
        return item
    }

    private func accountTabs(_ rows: [(String, Account?)]) -> [CGFloat] {
        // Drop the account ID column when no account has one (none signed in yet), instead of leaving a gap.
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
            // Unusable profiles are grayed out with the reason, not hidden (4.2).
            mark = ("xmark.circle", .tertiaryLabelColor)
            right = UI.short(a.reason?.text ?? L("account.unavailable"), 20)
        } else if a == nil {
            mark = ("xmark.circle", .tertiaryLabelColor)
            right = L("account.not_in_aws_config")
        } else if a!.loggedIn {
            mark = ("checkmark.circle.fill", .systemGreen)
            right = UI.expiresIn(a!.expiresAt) ?? L("account.signed_in")
        } else if a!.expired == true {
            mark = ("exclamationmark.circle.fill", .systemOrange)
            right = L("account.expired")
        } else {
            // Not signed in is normal (an account not needed yet): no red. Red and orange are for real problems.
            mark = ("circle.dashed", .secondaryLabelColor)
            right = L("account.signed_out")
        }
        let item = ActionItem("", nil)
        if allowed, let a {
            // Every usable profile can refresh instances, signed in or not: invalid credentials prompt a sign-in (4.3).
            let sub = NSMenu()
            sub.autoenablesItems = false
            let idle = busy[profile] == nil
            sub.addItem(ActionItem(a.loggedIn ? L("account.sign_in_again") : L("account.sign_in"), idle ? { [weak self] in self?.login(profile, force: a.loggedIn) } : nil))
            sub.addItem(ActionItem(L("account.refresh_instances"), idle ? { [weak self] in self?.scan(profile) } : nil))
            if a.loggedIn {
                sub.addItem(.separator())
                sub.addItem(ActionItem(L("account.sign_out")) { [weak self] in
                    self?.core.call("profile.logout", ["profile": profile], as: Empty.self) { _ in self?.refresh() }
                })
            }
            item.submenu = sub
            item.isEnabled = true
        }
        if let r = a?.reason, !allowed { item.toolTip = r.full }
        item.image = UI.symbol(mark.0, mark.1)
        var cols: [(String, NSFont, NSColor)] = [(profile, UI.bold, allowed ? .labelColor : .tertiaryLabelColor)]
        if tabs.count > 1 { cols.append((a?.accountId ?? "", UI.mono, .secondaryLabelColor)) }
        cols.append((right, UI.small, busy[profile] != nil ? .systemBlue : (allowed ? .secondaryLabelColor : .tertiaryLabelColor)))
        item.attributedTitle = UI.row(cols, tabs: tabs)
        return item
    }

    /// The tunnel row, plus the "Connect / Disconnect" item that replaces it while ⌥ is held (an alternate right after it).
    private func addTunnel(_ t: TunnelStatus, region: String, tabs: [CGFloat]) {
        menu.addItem(tunnelItem(t, region: region, tabs: tabs))
        let running = ["connected", "connecting", "retrying"].contains(t.state)
        guard running || t.instance?.gone != true else { return }
        let alt = ActionItem(L(running ? "tunnel.disconnect_named" : "tunnel.connect_named", ["name": t.name])) { [weak self] in
            if running {
                self?.disconnect(t)
            } else {
                self?.connectAsking(t)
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
        if t.rdpReady == true { status = L("tunnel.rdp_ready") + (status.isEmpty ? "" : " · " + status) }
        if t.instance?.oldAgent == true { status += (status.isEmpty ? "" : " · ") + "①" }
        let healthy = ["connected", "disconnected"].contains(t.state) && !shown.dim && shown.text == UI.stateText(t)
        item.attributedTitle = UI.row([
            (t.name, UI.bold, shown.dim ? .tertiaryLabelColor : .labelColor),
            (healthy ? ":\(t.localPort)" : "", UI.mono, .labelColor),
            (status, UI.small, shown.color),
        ], tabs: tabs)
        var tip = [infos[t.id]?.target, UI.regionLabel(region)].compactMap { $0 }.joined(separator: " · ")
        // Which local port maps to which port on the instance: several tunnels can share one instance (22, 8080, ...).
        if let rp = t.remotePort { tip += "\n" + L("tunnel.tip_mapping", ["local": "127.0.0.1:\(t.localPort)", "remote": rp]) }
        tip += "\n" + L(["connected", "connecting", "retrying"].contains(t.state) ? "tunnel.tip_option_disconnect" : "tunnel.tip_option_connect")
        if t.instance?.oldAgent == true { tip += "\n① " + L("tunnel.old_agent") }
        if let err = t.lastError { tip += "\n" + err.full }
        item.toolTip = tip.isEmpty ? nil : tip

        let sub = NSMenu()
        sub.autoenablesItems = false
        let running = ["connected", "connecting", "retrying"].contains(t.state)
        if running {
            sub.addItem(ActionItem(L("tunnel.disconnect")) { [weak self] in
                self?.disconnect(t)
            })
        } else if t.instance?.gone != true {
            sub.addItem(ActionItem(L("tunnel.connect")) { [weak self] in self?.connectAsking(t) })
        } else {
            // The instance is gone: keep it in the config and let the user decide whether to remove it (4.3).
            let gone = ActionItem(L("state.instance_gone"), nil)
            gone.toolTip = L("tunnel.gone_tip")
            sub.addItem(gone)
            sub.addItem(ActionItem(L("tunnel.remove_from_config")) { [weak self] in
                guard let self, self.confirmRemove([t.name]) else { return }
                self.removeTunnels([t.id])
            })
        }
        sub.addItem(infoMenuItem(t))
        sub.addItem(ActionItem(L("tunnel.details")) { [weak self] in self?.details(t) })
        if infos[t.id]?.kind == "rdp", t.rdpReady == true || infos[t.id]?.rdpProvision == true {
            sub.addItem(.separator())
            if t.rdpReady == true {
                sub.addItem(ActionItem(L("tunnel.copy_rdp_password")) { [weak self] in
                    // The UI never sees the plaintext: the core writes the clipboard itself (4.11).
                    self?.core.call("tunnel.copySecret", ["id": t.id], as: Empty.self) { r in
                        if case .failure(let e) = r { UI.inform(L("alert.copy_failed"), e.userMessage, style: .warning) }
                    }
                })
            }
            // Only where the app manages accounts (rdp.provision_account); `ssmt rdp forget` still cleans up after it was turned off.
            if infos[t.id]?.rdpProvision == true {
                sub.addItem(ActionItem(L("tunnel.delete_rdp_accounts")) { [weak self] in self?.rdpForget(t) })
            }
        }
        if t.instance?.state == "running" {
            sub.addItem(.separator())
            sub.addItem(ActionItem(L("tunnel.stop_instance")) { [weak self] in self?.stopInstance(t) })
        }
        item.submenu = sub
        return item
    }

    /// Connection info: click any item to copy it (4.10.1). Everything comes from config the core validated; copy only, never run.
    /// Commands are long, so they appear as "Copy SSH Command" with the full command in the tooltip, keeping the menu narrow.
    private func infoMenuItem(_ t: TunnelStatus) -> NSMenuItem {
        let item = NSMenuItem(title: L("tunnel.connection_info"), action: nil, keyEquivalent: "")
        let sub = NSMenu()
        sub.autoenablesItems = false
        guard let info = infos[t.id] else {
            sub.addItem(ActionItem(L("menu.loading"), nil))
            item.submenu = sub
            return item
        }
        let commands = ["ssh_command": L("info.copy_ssh_command"), "scp_command": L("info.copy_scp_command")]
        let labelTab = UI.tabs([info.items.filter { commands[$0.key] == nil }.map { ($0.label, NSFont.menuFont(ofSize: 0)) }], gap: 16, min: 40)
        for it in info.items where commands[it.key] == nil {
            let row = ActionItem("") { [weak self] in self?.copied(it.value) }
            row.image = UI.icon("doc.on.doc")
            row.attributedTitle = UI.row([(it.label, NSFont.menuFont(ofSize: 0), .secondaryLabelColor),
                                          (it.value, UI.mono, .labelColor)], tabs: labelTab)
            row.toolTip = (it.note.map { $0.full + "\n" } ?? "") + L("info.click_to_copy")
            sub.addItem(row)
        }
        if let remark = info.remark { sub.addItem(UI.header(UI.short(remark.text, 40))) }
        sub.addItem(.separator())
        for it in info.items {
            guard let title = commands[it.key] else { continue }
            let row = ActionItem(title) { [weak self] in self?.copied(it.value) }
            row.image = UI.icon("terminal")
            row.toolTip = it.value
            sub.addItem(row)
        }
        let all = ActionItem(L("info.copy_all")) { [weak self] in self?.copied(Self.infoText(info)) }
        all.image = UI.icon("doc.on.clipboard")
        sub.addItem(all)
        item.submenu = sub
        return item
    }

    /// Copy with a bit of feedback: the menu closes on click, so the menu bar icon briefly turns into a check mark.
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
        // Aligned columns in the current language; notes in parentheses (copied text is for humans, 4.10.1).
        var s = "\(info.tunnel) (\(info.profile) · \(info.region) · \(info.target))\n"
        let width = info.items.map { UI.displayWidth($0.label) }.max() ?? 0
        for it in info.items {
            s += it.label + String(repeating: " ", count: width - UI.displayWidth(it.label) + 2) + it.value + "\n"
        }
        if let r = info.remark { s += r.text + "\n" }
        return s
    }

    /// SSH: the app-managed key, the ssh_config snippet, known_hosts cleanup (4.6, 4.10.2).
    private func sshMenu(_ snap: Snapshot) -> NSMenuItem {
        let item = NSMenuItem(title: "SSH", action: nil, keyEquivalent: "")
        let sub = NSMenu()
        sub.autoenablesItems = false
        sub.addItem(UI.header(L("ssh.key")))
        if let k = snap.sshKey {
            let fp = ActionItem(k.fingerprint.count > 30 ? k.fingerprint.prefix(30) + "…" : k.fingerprint, nil)
            fp.toolTip = k.fingerprint
            sub.addItem(fp)
            sub.addItem(ActionItem(L("ssh.copy_public_key")) { [weak self] in self?.copied(k.publicKey) })
            sub.addItem(ActionItem(L("ssh.rotate")) { [weak self] in
                guard UI.confirm(L("ssh.rotate.title"), L("ssh.rotate.body"), ok: L("ssh.rotate.ok")) else { return }
                self?.core.call("sshkey.rotate", as: KeyInfo.self) { r in
                    switch r {
                    case .success(let k): UI.inform(L("ssh.rotated"), L("ssh.rotated.body", ["fingerprint": k.fingerprint]))
                    case .failure(let e): UI.inform(L("ssh.rotate_failed"), e.userMessage, style: .warning)
                    }
                    self?.refresh()
                }
            })
        } else {
            let none = ActionItem(L("ssh.not_generated"), nil)
            none.toolTip = L("ssh.not_generated.tip")
            sub.addItem(none)
            sub.addItem(ActionItem(L("ssh.generate")) { [weak self] in
                self?.core.call("sshkey.generate", as: KeyInfo.self) { _ in self?.refresh() }
            })
        }
        sub.addItem(ActionItem(L("ssh.open_key_folder")) {
            NSWorkspace.shared.open(CoreClient.home.appendingPathComponent(".ssh/ssm-tunnel"))
        })
        sub.addItem(.separator())
        sub.addItem(UI.header("ssh_config"))
        // The app never edits ~/.ssh/config; it offers the Include line for the user to add (4.10.2).
        sub.addItem(ActionItem(L("ssh.copy_include")) {
            UI.copy("Include ~/.ssh/ssm-tunnel/ssh_config")
            UI.inform(L("alert.copied"), L("ssh.copy_include.body"))
        })
        sub.addItem(ActionItem(L("ssh.open_ssh_config")) {
            UI.openInEditor(CoreClient.home.appendingPathComponent(".ssh/ssm-tunnel/ssh_config").path)
        })
        sub.addItem(.separator())
        sub.addItem(UI.header("known_hosts"))
        sub.addItem(ActionItem(L("ssh.clean_stale")) { [weak self] in self?.hostKeyBatch("stale") })
        sub.addItem(ActionItem(L("ssh.clear_all")) { [weak self] in self?.hostKeyBatch("all") })
        item.submenu = sub
        return item
    }

    private func settingsMenu(_ snap: Snapshot) -> NSMenuItem {
        let item = NSMenuItem(title: L("menu.settings"), action: nil, keyEquivalent: "")
        let sub = NSMenu()
        sub.autoenablesItems = false
        let auto = ActionItem(L("settings.auto_login")) { [weak self] in
            self?.core.call("settings.set", ["key": "autoLogin", "value": snap.autoLogin ? "false" : "true"], as: Empty.self) { _ in self?.refresh() }
        }
        auto.state = snap.autoLogin ? .on : .off
        sub.addItem(auto)
        sub.addItem(loginItem())
        sub.addItem(languageItem())
        let hintsItem = ActionItem(L("settings.hints")) { [weak self] in
            HintCenter.enabled.toggle()
            self?.rebuild()
        }
        hintsItem.state = HintCenter.enabled ? .on : .off
        hintsItem.toolTip = L("settings.hints.tip")
        sub.addItem(hintsItem)
        if !notifier.available {
            // Without system notifications background events show as hints too, whatever the setting says (4.4).
            let note = ActionItem(L("settings.hints.fallback"), nil)
            note.indentationLevel = 1
            sub.addItem(note)
        }
        sub.addItem(.separator())
        sub.addItem(ActionItem(L("settings.edit_config"), key: "e") { [weak self] in self?.editConfig() })
        sub.addItem(ActionItem(L("settings.reload_config"), key: "r") { [weak self] in self?.core.call("config.reload", as: Empty.self) { _ in } })
        // "Open Logs Folder" is in About, next to "Copy Diagnostics"; the menu also offers it directly when the core fails.
        item.submenu = sub
        return item
    }

    // MARK: - Hints (4.4)

    /// A hint for something the user just did; nothing when hints are off.
    private func feedback(_ key: String, _ style: Hint.Style, _ title: String, _ detail: String? = nil) {
        guard HintCenter.enabled else { return }
        hints.show(Hint(key: key, style: style, title: title, detail: detail))
    }

    private func watch(_ id: String, _ op: WatchOp) {
        let since = Date()
        watching[id] = (op, since)
        DispatchQueue.main.asyncAfter(deadline: .now() + 600) { [weak self] in
            if self?.watching[id]?.since == since { self?.watching[id] = nil }
        }
    }

    private func disconnect(_ t: TunnelStatus) {
        watch(t.id, .disconnect)
        core.call("tunnel.disconnect", ["id": t.id], as: Empty.self) { _ in }
    }

    /// The outcome of a connect or disconnect the user started, from the tunnel's state changes. Failures come as a
    /// notify event right after the state (with the reason and a suggested action), so they are handled in present(_:);
    /// the state only covers a failure that brings no event.
    private func tunnelHint(old: TunnelStatus, new: TunnelStatus) {
        guard let w = watching[new.id] else { return }
        let running = ["connecting", "retrying"].contains(new.state)
        switch w.op {
        case .connect where new.starting == true && old.starting != true:
            if HintCenter.enabled { hints.show(Hint(key: new.id, style: .info, title: L("hint.starting", ["name": new.name]),
                                                    detail: L("hint.starting.detail"), inProgress: true)) }
        case .connect where new.state == "connected":
            watching[new.id] = nil
            let local = "127.0.0.1:\(new.localPort)"
            feedback(new.id, .success, L("hint.connected", ["name": new.name]),
                     new.remotePort.map { L("tunnel.tip_mapping", ["local": local, "remote": $0]) } ?? local)
        case .connect where !running:
            // Ended without connecting. Give the notify event a moment to arrive and take over.
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) { [weak self] in
                guard let self, self.watching[new.id]?.since == w.since else { return }
                self.watching[new.id] = nil
                if let err = new.lastError {
                    self.feedback(new.id, .failure, L("hint.connect_failed", ["name": new.name]), err.full)
                } else {
                    self.hints.dismiss(key: new.id) // canceled while waiting for the instance
                }
            }
        case .disconnect where !running && new.state != "connected":
            watching[new.id] = nil
            feedback(new.id, .success, L("hint.disconnected", ["name": new.name]))
        default:
            break
        }
    }

    /// A notify event from the core. The failure of a connect the user just started is a hint, not a notification
    /// (they are looking at it); everything else is a system notification, or a sticky hint when those are unavailable.
    private func present(_ e: NotifyEvent) {
        let t = e.tunnel.flatMap { name in snapshot?.tunnels.first { $0.name == name } }
        let failure = e.level == "error" || ["force-connect", "start-connect", "login"].contains(e.action ?? "")
        if HintCenter.enabled, let t, failure, watching[t.id]?.op == .connect {
            watching[t.id] = nil
            hints.show(Hint(key: t.id, style: .failure, title: L("hint.connect_failed", ["name": t.name]), detail: e.msg.full,
                            actions: hintActions(e), onClick: { [weak self] in self?.details(t) }))
            return
        }
        notifier.post(e) { [weak self] e in
            guard let self else { return }
            let title = [e.msg.text, e.tunnel ?? ""].filter { !$0.isEmpty }.joined(separator: " · ")
            self.hints.show(Hint(key: "notify." + UUID().uuidString, style: e.level == "info" ? .info : .failure, title: title,
                                 detail: e.msg.detail, actions: self.hintActions(e), sticky: true))
        }
    }

    /// The buttons of a notification, as hint buttons.
    private func hintActions(_ e: NotifyEvent) -> [(title: String, run: () -> Void)] {
        let titles = ["login": "notify.action.login", "force-connect": "notify.action.force_connect",
                      "start-connect": "notify.action.start_connect", "edit-config": "notify.action.edit_config"]
        guard let a = e.action, let key = titles[a] else { return [] }
        return [(L(key), { [weak self] in self?.notificationAction(a, e.tunnel ?? "", e.profile ?? "") })]
    }

    // MARK: - Actions

    /// Account operations in progress ("Signing in…", "Scanning…"): visible on the account row and the menu bar icon right away.
    private var busy: [String: String] = [:]

    private func setBusy(_ profile: String, _ op: String?) {
        busy[profile] = op
        rebuild()
    }

    private func login(_ profile: String, force: Bool = false, thenScan: Bool = false) {
        let hadTunnels = snapshot?.groups.contains { $0.profile == profile } ?? false
        let sso = snapshot?.accounts.first { $0.profile == profile }?.kind == "sso"
        setBusy(profile, L(sso ? "account.signing_in_browser" : "account.signing_in"))
        core.call("profile.login", ["profile": profile, "force": force], as: [String: String].self) { [weak self] r in
            self?.setBusy(profile, nil)
            switch r {
            case .success:
                self?.refresh()
                self?.feedback("login." + profile, .success, L("hint.signed_in", ["profile": profile]))
                // First sign-in with no tunnels for it yet triggers discovery (4.3); so does coming from "Refresh Instances".
                if !hadTunnels || thenScan { self?.scan(profile) }
            case .failure(let e):
                UI.inform(L("alert.sign_in_failed", ["profile": profile]), e.userMessage, style: .warning)
            }
        }
    }

    /// Tunnels the user just asked to connect, with the Rev they had then. Until the core publishes a newer Rev, the
    /// menu shows them as connecting, so a click changes the row and the icon at once.
    private var pendingConnect: [String: UInt64] = [:]

    /// Picks the newer of two versions of a tunnel's status. Updates can arrive out of order (a state.get sent when the
    /// menu closed may answer after the first state.changed of a connect), so the higher Rev wins; equal Revs take the
    /// incoming one (it may carry fresher instance info).
    private func merge(_ incoming: TunnelStatus, over old: TunnelStatus?) -> TunnelStatus {
        let rev = incoming.rev ?? 0
        if let p = pendingConnect[incoming.id] {
            if rev <= p, let old { return old }
            pendingConnect[incoming.id] = nil
        }
        if let old, (old.rev ?? 0) > rev { return old }
        return incoming
    }

    /// Connect from the menu or Details: a stopped instance asks to be started, an offline or unregistered one asks
    /// "Connect Anyway" (PingStatus is cached, so the instance may be reachable anyway), otherwise connect (4.5).
    private func connectAsking(_ t: TunnelStatus) {
        if t.instance?.state == "stopped" {
            guard UI.confirmStart(t) else { return }
            connect(t, force: false, start: true)
        } else if let why = UI.offlineReason(t) {
            guard UI.confirmOffline(why) else { return }
            connect(t, force: true)
        } else {
            connect(t, force: t.state == "no_access")
        }
    }

    private func connect(_ t: TunnelStatus, force: Bool, start: Bool = false) {
        watch(t.id, .connect)
        if var snap = snapshot, let i = snap.tunnels.firstIndex(where: { $0.id == t.id }),
           !["connected", "connecting", "retrying"].contains(snap.tunnels[i].state) {
            pendingConnect[t.id] = snap.tunnels[i].rev ?? 0
            snap.tunnels[i].state = "connecting"
            snap.tunnels[i].reason = nil
            snap.tunnels[i].lastError = nil
            snapshot = snap
            rebuild()
            // If the core never publishes (it was already running), stop pretending after a while.
            DispatchQueue.main.asyncAfter(deadline: .now() + 15) { [weak self] in
                if self?.pendingConnect.removeValue(forKey: t.id) != nil { self?.refresh() }
            }
        }
        #if DEBUG
        if ProcessInfo.processInfo.environment["SSMT_UI_TRACE"] != nil { print("TRACE \(Date().timeIntervalSince1970) connect \(t.name)") }
        #endif
        core.call("tunnel.connect", ["id": t.id, "force": force, "startInstance": start], as: Empty.self) { [weak self] r in
            if case .failure(let e) = r {
                self?.pendingConnect[t.id] = nil
                self?.watching[t.id] = nil
                self?.refresh()
                if HintCenter.enabled {
                    self?.hints.show(Hint(key: t.id, style: .failure, title: L("hint.connect_failed", ["name": t.name]), detail: e.userMessage))
                } else {
                    UI.inform(L("alert.connect_failed"), e.userMessage, style: .warning)
                }
            }
        }
    }

    /// Refresh Instances: open the window right away with progress (the core pushes scan.progress), then show results (4.3).
    private func scan(_ profile: String, allRegions: Bool = false, window: ScanWindowController? = nil) {
        let wc = window ?? ScanWindowController(profile: profile, onApply: { [weak self] v, ids, removeIDs in
            guard let self else { return }
            // Removing is confirmed on its own (it is destructive); declining it still adds the selected instances.
            let gone = (v.goneTunnels ?? []).filter { removeIDs.contains($0.id) }
            let doRemove = !gone.isEmpty && self.confirmRemove(gone.map(\.name))
            let thenRemove = { [weak self] in
                if doRemove { self?.removeTunnels(gone.map(\.id)) } else { self?.refresh() }
            }
            guard !ids.isEmpty else { thenRemove(); return }
            // Add first: the scan's plan (names, ports) was computed against the config as it was.
            self.core.call("discovery.apply", ["scanId": v.scanId, "instanceIds": ids], as: [String: Int].self) { r in
                switch r {
                case .failure(let e): UI.inform(L("alert.write_failed"), e.userMessage, style: .warning)
                case .success(let v):
                    let n = v["written"] ?? 0
                    if n > 0 { self.feedback("scan", .success, L(n == 1 ? "hint.added.one" : "hint.added", ["count": n, "profile": profile])) }
                }
                thenRemove()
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
        setBusy(profile, L("account.scanning"))
        core.call("discovery.scan", ["profile": profile, "allRegions": allRegions], as: ScanView.self) { [weak self, weak wc] r in
            self?.setBusy(profile, nil)
            guard let self, let wc, !wc.closed else { return } // the user closed the window: drop the result
            switch r {
            case .success(let v):
                wc.model.phase = .done(v)
            case .failure(let e as RPCError) where e.code == CoreClient.needsLogin:
                // Invalid or expired credentials: offer to sign in, then continue scanning.
                wc.close()
                if UI.confirm(L("alert.needs_sign_in", ["profile": profile]), L("alert.needs_sign_in.body", ["profile": profile]), ok: L("button.sign_in")) {
                    self.login(profile, thenScan: true)
                }
            case .failure(let e):
                wc.model.phase = .failed(e.userMessage)
            }
        }
    }

    /// Open Details windows by tunnel ID; refreshed on state changes.
    private var detailWindows: [String: DetailsWindowController] = [:]

    func details(_ t: TunnelStatus) {
        if let wc = detailWindows[t.id] {
            NSApp.activate(ignoringOtherApps: true)
            wc.showWindow(nil)
            return
        }
        // Open from the cache (no AWS calls), then refresh instance info once in the background (the core rate-limits it).
        core.call("tunnel.details", ["id": t.id, "refresh": false], as: DetailsView.self) { [weak self] r in
            guard let self else { return }
            guard case .success(let v) = r else {
                if case .failure(let e) = r { UI.inform(L("alert.details_failed"), e.userMessage, style: .warning) }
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
                    self.disconnect(cur)
                } else {
                    self.connectAsking(cur)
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
                model.error = L("details.needs_sign_in")
            case .failure(let e):
                model.error = L("details.refresh_failed", ["error": UI.short(e.userMessage, 80)])
            }
        }
    }

    /// Update open Details windows after a state change (cache only, no AWS calls).
    private func refreshDetailWindows() {
        for wc in detailWindows.values { loadDetails(wc.model, refresh: false) }
    }

    private func forgetHostKey(_ t: TunnelStatus) {
        core.call("hostkey.forget", ["scope": "tunnel", "id": t.id], as: HostKeyView.self) { r in
            switch r {
            case .success(let v):
                UI.inform(v.entries.isEmpty ? L("hostkey.none_for_instance") : L(v.entries.count == 1 ? "hostkey.cleared.one" : "hostkey.cleared", ["count": v.entries.count]),
                          v.backup.map { L("hostkey.backup", ["path": $0]) } ?? "")
            case .failure(let e):
                UI.inform(L("hostkey.clear_failed"), e.userMessage, style: .warning)
            }
        }
    }

    /// known_hosts cleanup: list the entries to delete for confirmation, then report how many were removed (4.6).
    private func hostKeyBatch(_ scope: String) {
        core.call("hostkey.preview", ["scope": scope], as: HostKeyView.self) { [weak self] r in
            guard case .success(let v) = r else {
                if case .failure(let e) = r { UI.inform(L("hostkey.preview_failed"), e.userMessage, style: .warning) }
                return
            }
            let skipped = (v.skipped ?? [:]).map { $0.key + L("detail.separator") + $0.value.full }.joined(separator: "\n")
            if v.entries.isEmpty {
                UI.inform(L("hostkey.nothing"), skipped.isEmpty ? L("hostkey.nothing.body", ["path": v.path]) : L("hostkey.skipped", ["list": skipped]))
                return
            }
            var body = v.entries.map { L("hostkey.entry", ["line": $0.line, "host": $0.host, "type": $0.keyType]) }.joined(separator: "\n")
            if v.hashed > 0 { body += "\n\n" + L("hostkey.hashed", ["count": v.hashed]) }
            guard UI.confirm(L("hostkey.confirm", ["path": v.path, "count": v.entries.count]), body, ok: L("button.delete")) else { return }
            self?.core.call("hostkey.forget", ["scope": scope], as: HostKeyView.self) { r in
                switch r {
                case .success(let done): UI.inform(L("hostkey.deleted", ["count": done.entries.count]), done.backup.map { L("hostkey.backup", ["path": $0]) } ?? "")
                case .failure(let e): UI.inform(L("hostkey.clean_failed"), e.userMessage, style: .warning)
                }
            }
        }
    }

    /// Removing tunnels from the config is confirmed every time, naming them; their host keys go too (4.3, 4.6).
    private func confirmRemove(_ names: [String]) -> Bool {
        let title = names.count == 1 ? L("remove.confirm.one", ["name": names[0]]) : L("remove.confirm", ["count": names.count])
        return UI.confirm(title, L("remove.confirm.body", ["names": names.joined(separator: ", ")]), ok: L("button.remove"))
    }

    private func removeTunnels(_ ids: [String]) {
        core.call("tunnel.remove", ["ids": ids], as: RemoveResult.self) { [weak self] r in
            switch r {
            case .failure(let e): UI.inform(L("alert.remove_failed"), e.userMessage, style: .warning)
            case .success(let v):
                self?.feedback("remove", .success, L(v.removed.count == 1 ? "hint.removed.one" : "hint.removed",
                                                     ["count": v.removed.count, "names": v.removed.joined(separator: ", ")]))
            }
            self?.refresh()
        }
    }

    /// Stopping the instance changes an AWS resource: confirm every time, naming the tunnels that share the instance and
    /// those that will be disconnected (4.5; section 7, rule 12). The core disconnects this app's tunnels first.
    private func stopInstance(_ t: TunnelStatus) {
        guard let target = infos[t.id]?.target, let snap = snapshot,
              let group = snap.groups.first(where: { $0.tunnels.contains(t.id) }) else { return }
        let shared = snap.tunnels.filter { group.tunnels.contains($0.id) && infos[$0.id]?.target == target }
        let running = shared.filter { ["connected", "connecting", "retrying"].contains($0.state) }.map(\.name)
        var body = L("stop.confirm.body", ["instance": target, "profile": group.profile, "region": group.region])
        if shared.count > 1 { body += "\n\n" + L("stop.confirm.shared", ["names": shared.map(\.name).joined(separator: ", ")]) }
        if !running.isEmpty { body += "\n\n" + L("stop.confirm.running", ["names": running.joined(separator: ", ")]) }
        guard UI.confirm(L("stop.confirm", ["name": t.name]), body, ok: L("button.stop_instance")) else { return }
        core.call("instance.stop", ["id": t.id], as: Empty.self) { [weak self] r in
            switch r {
            case .failure(let e): UI.inform(L("alert.stop_failed"), e.userMessage, style: .warning)
            case .success: self?.feedback(t.id, .info, L("hint.stopping", ["name": t.name]), L("hint.stopping.detail"))
            }
            self?.refresh()
        }
    }

    /// Deleting accounts is destructive: confirm every time and list the account names (4.11).
    private func rdpForget(_ t: TunnelStatus) {
        core.call("rdp.list", ["id": t.id], as: [String: [String]].self) { [weak self] r in
            switch r {
            case .success(let v):
                let users = v["users"] ?? []
                if users.isEmpty {
                    UI.inform(L("rdp.no_accounts"))
                    return
                }
                guard UI.confirm(L("rdp.delete.title", ["count": users.count, "name": t.name]),
                                 users.joined(separator: "\n") + "\n\n" + L("rdp.delete.body"), ok: L("button.delete")) else { return }
                self?.core.call("rdp.forget", ["id": t.id, "users": users], as: [String: [String]].self) { r in
                    switch r {
                    case .success(let d): UI.inform(L("rdp.deleted", ["count": d["deleted"]?.count ?? 0]))
                    case .failure(let e): UI.inform(L("rdp.delete_failed"), e.userMessage, style: .warning)
                    }
                }
            case .failure(let e):
                UI.inform(L("rdp.list_failed"), e.userMessage, style: .warning)
            }
        }
    }

    private func editConfig() {
        core.call("config.path", as: [String: String].self) { r in
            guard case .success(let v) = r, let path = v["path"] else { return }
            if !FileManager.default.fileExists(atPath: path) {
                // The UI never writes the config: discovery generates it, or the user creates it.
                UI.inform(L("alert.no_config"), path + "\n\n" + L("alert.no_config.body"))
                return
            }
            UI.openInEditor(path)
        }
    }

    /// Launch at login (4.9, optional): SMAppService registers the app itself as a login item. Off by default.
    private func loginItem() -> NSMenuItem {
        let svc = SMAppService.mainApp
        let item = ActionItem(L("settings.launch_at_login")) { [weak self] in
            do {
                if svc.status == .enabled { try svc.unregister() } else { try svc.register() }
            } catch {
                UI.inform(L("settings.launch_at_login_failed"), error.localizedDescription, style: .warning)
            }
            if svc.status == .requiresApproval {
                UI.inform(L("settings.needs_approval"), L("settings.needs_approval.body"))
                SMAppService.openSystemSettingsLoginItems()
            }
            self?.rebuild()
        }
        item.state = svc.status == .enabled ? .on : (svc.status == .requiresApproval ? .mixed : .off)
        return item
    }

    /// Language: follow the system (default) or pick one. Language names are shown in their own language.
    private func languageItem() -> NSMenuItem {
        let item = NSMenuItem(title: L("settings.language"), action: nil, keyEquivalent: "")
        let sub = NSMenu()
        sub.autoenablesItems = false
        let current = L10n.preference
        let system = ActionItem(L("settings.language.system", ["language": Self.languageName(L10n.systemLanguage)])) { L10n.preference = "system" }
        system.state = L10n.supported.contains(current) ? .off : .on
        sub.addItem(system)
        sub.addItem(.separator())
        for lang in L10n.supported {
            let i = ActionItem(Self.languageName(lang)) { L10n.preference = lang }
            i.state = current == lang ? .on : .off
            sub.addItem(i)
        }
        item.submenu = sub
        return item
    }

    static func languageName(_ lang: String) -> String {
        ["en": "English", "zh-Hans": "简体中文"][lang] ?? lang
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

/// Decodes loosely typed JSON results (such as hello's version).
struct AnyDecodable: Decodable {
    let string: String?
    init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if let s = try? c.decode(String.self) { string = s } else if let i = try? c.decode(Int.self) { string = String(i) } else { string = nil }
    }
}
