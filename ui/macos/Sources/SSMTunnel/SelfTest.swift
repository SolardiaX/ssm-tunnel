#if DEBUG
import AppKit

/// GUI test driver, only in Debug builds (SSMT_UI_SELFTEST=<tunnel name>).
/// Triggers menu items with NSMenu.performActionForItem (the same path as a user's click) and checks how the menu
/// follows the state. Doesn't touch the system clipboard or post notifications. Menu titles are compared through
/// L(), so the scenarios pass in every language (SSMT_UI_LANG=en / zh-Hans).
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

    /// Polls on the main thread until the condition holds or the timeout passes.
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
            log(indent + title(item) + (item.isEnabled ? "" : "  (disabled)") + (item.state == .on ? "  ☑" : ""))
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
        // The menu must not be empty before the first snapshot: AppKit doesn't show an empty menu at all.
        check(app.menu.items.count > 0, "menu not empty at launch (\(app.menu.items.map(title).joined(separator: ", ")))")
        if tunnel == "@empty" { return runEmpty() }
        if tunnel == "@instances" { return runInstances() }
        if tunnel == "@shot" { return runShot() }
        if tunnel == "@scan" { return runScan() }
        if tunnel == "@about" { return runAbout() }
        if tunnel == "@details" { return runDetails() }
        if tunnel == "@lang" { return runLanguage() }
        if tunnel == "@icon" { return runIcon() }
        if tunnel == "@hints" { return runHints() }
        log("== waiting for the menu")
        wait(30, "menu", { self.tunnelItem() != nil && self.app.infos.count == (self.app.snapshot?.tunnels.count ?? -1) }) { ok in
            self.check(ok, "tunnel \(self.tunnel) is in the menu, connection info loaded")
            guard ok else { return self.finish() }
            self.dump(self.app.menu)
            let accts = self.app.snapshot?.accounts ?? []
            self.check(self.app.menu.items.contains { r in accts.contains { self.title(r).hasPrefix($0.profile + " |") } }, "menu has account rows")
            self.check(self.app.menu.items.first { self.title($0) == "SSH" }?.submenu?.items.contains { self.title($0) == L("ssh.open_key_folder") } ?? false,
                       "SSH submenu has the key items")
            self.check(self.app.menu.items.first { self.title($0) == L("menu.settings") }?.submenu?.items.contains { self.title($0) == L("settings.edit_config") } ?? false,
                       "Settings submenu has Edit Config")
            self.check(self.app.menu.items.first { self.title($0) == L("menu.settings") }?.submenu?.items.contains { self.title($0) == L("settings.language") } ?? false,
                       "Settings submenu has Language")
            // Grouped by account: one row per profile; "Refresh Instances" only in the account submenu.
            self.check(!self.app.menu.items.contains { self.title($0) == L("account.refresh_instances") }, "no duplicate top-level Refresh Instances")
            self.check(self.app.menu.items.contains { self.title($0) == L("menu.quit") }, "menu has Quit")
            if let info = self.tunnelItem()?.submenu?.items.first(where: { self.title($0) == L("tunnel.connection_info") })?.submenu {
                self.check(info.items.contains { self.title($0).contains("127.0.0.1") }, "connection info has 127.0.0.1")
                let cmd = info.items.first { self.title($0) == L("info.copy_ssh_command") }
                self.check(cmd?.toolTip?.contains("HashKnownHosts=no") ?? false, "Copy SSH Command's tooltip has the full command with HashKnownHosts=no")
                self.check(!info.items.contains { self.title($0).contains("ssh -p") }, "long commands are not shown inline")
                self.check(!info.items.contains { self.title($0).contains("info.") }, "every connection info label is translated")
            } else {
                self.check(false, "tunnel submenu has Connection Info")
            }
            self.menuOpenRefresh()
        }
    }

    /// SSMT_UI_DEMO=<json>: made-up state for screenshots and tests ({"state":…, "selfCheck":…, "infos":{id: Info}}).
    func loadDemo() {
        guard let path = ProcessInfo.processInfo.environment["SSMT_UI_DEMO"], let data = FileManager.default.contents(atPath: path) else { return }
        struct Demo: Decodable { var state: Snapshot; var selfCheck: SelfCheck; var infos: [String: ConnectInfo] }
        do {
            let d = try JSONDecoder().decode(Demo.self, from: data)
            app.loadDemo(StateResult(state: d.state, selfCheck: d.selfCheck), infos: d.infos)
        } catch {
            log("demo state: \(error)")
            exit(1)
        }
    }

    /// Screenshot: pops the menu up at the top left and captures it to SSMT_UI_SHOT (default /tmp/ssmt-shot.png), then quits.
    /// SSMT_UI_SHOT_SUB=<title prefix> pops up that item's submenu instead.
    func runShot() {
        let env = ProcessInfo.processInfo.environment
        let out = env["SSMT_UI_SHOT"] ?? "/tmp/ssmt-shot.png"
        // For a signed-in shot use a temporary HOME with auto sign-in on in state.json (silent renewal; never opens a browser).
        // Never call profile.login in tests: with expired credentials it opens the browser for SSO.
        let logged = env["SSMT_UI_SHOT_LOGGEDIN"] ?? "" // wait for this profile's silent sign-in
        // SSMT_UI_APPEARANCE=light|dark forces the appearance (checking colors in both).
        if let ap = env["SSMT_UI_APPEARANCE"], ["light", "dark"].contains(ap) { NSApp.appearance = NSAppearance(named: ap == "light" ? .aqua : .darkAqua) }
        loadDemo()
        wait(40, "snapshot", { self.app.snapshot != nil && self.app.infos.count == (self.app.snapshot?.tunnels.count ?? -1)
            && (logged.isEmpty || self.app.snapshot?.accounts.first { $0.profile == logged }?.loggedIn == true) }) { _ in
            self.dump(self.app.menu)
            var menu = self.app.menu
            // SSMT_UI_SHOT_SUB can be a path such as "docker-test/Connection Info"
            for part in (env["SSMT_UI_SHOT_SUB"] ?? "").split(separator: "/").map(String.init) where !part.isEmpty {
                if let m = menu.items.first(where: { self.title($0).hasPrefix(part) })?.submenu { menu = m }
            }
            self.shoot(menu, out) { exit(0) }
        }
    }

    /// Operation hints (4.4): timing, waiting while the menu is open, sticky fallback hints. No core events or AWS
    /// calls; the hints are shown directly. SSMT_UI_SHOT=<dir> also captures the hint panel's own window.
    func runHints() {
        let shots = ProcessInfo.processInfo.environment["SSMT_UI_SHOT"]
        let h = app.hints
        func shot(_ name: String) { if let d = shots, let w = h.visibleWindow { shootWindow(w, d + "/hint-" + name + ".png") } }
        loadDemo()
        // Captures within the first second or so after launch fail (screencapture exit 1), so start a little later.
        DispatchQueue.main.asyncAfter(deadline: .now() + 2) { self.hintSteps(h, shot) }
    }

    private func hintSteps(_ h: HintCenter, _ shot: @escaping (String) -> Void) {
        h.show(Hint(key: "t1", style: .info, title: L("hint.starting", ["name": "web-1"]), detail: L("hint.starting.detail"), inProgress: true))
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.0) {
            self.check(h.visibleWindow != nil, "a hint is shown")
            shot("starting")
            h.show(Hint(key: "t1", style: .success, title: L("hint.connected", ["name": "web-1"]),
                        detail: L("tunnel.tip_mapping", ["local": "127.0.0.1:23001", "remote": 22])))
            self.check(h.currentTitle == L("hint.connected", ["name": "web-1"]), "the same tunnel's hint is replaced in place")
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) {
                shot("connected")
                DispatchQueue.main.asyncAfter(deadline: .now() + 2.5) {
                    self.check(h.visibleWindow == nil, "a success hint goes away after 2.5 s")
                    h.show(Hint(key: "t2", style: .failure, title: L("hint.connect_failed", ["name": "db-1"]),
                                detail: L("msg.instance.start_no_capacity") + L("detail.separator") + "InsufficientInstanceCapacity: Insufficient capacity.",
                                actions: [(L("notify.action.force_connect"), {})]))
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) {
                        shot("failure")
                        self.app.simulatedMenuOpen = true
                        h.show(Hint(key: "t3", style: .success, title: L("hint.disconnected", ["name": "web-1"])))
                        self.check(h.currentTitle != L("hint.disconnected", ["name": "web-1"]), "hints wait while the menu is open")
                        self.app.simulatedMenuOpen = false
                        h.menuClosed()
                        self.check(h.currentTitle == L("hint.disconnected", ["name": "web-1"]), "the waiting hint shows when the menu closes")
                        h.show(Hint(key: "n1", style: .failure, title: L("msg.reason.server_idle") + " · web-1", sticky: true))
                        h.show(Hint(key: "n2", style: .failure, title: L("msg.profile.sign_in_needed", ["profile": "dev"]),
                                    actions: [(L("notify.action.login"), {})], sticky: true))
                        DispatchQueue.main.asyncAfter(deadline: .now() + 9) {
                            self.check(h.currentTitle == L("msg.reason.server_idle") + " · web-1", "a sticky hint stays and the next one queues")
                            self.check(h.queued == 1, "the sticky hint says one more is waiting")
                            shot("sticky")
                            h.dismiss(key: "n1")
                            self.check(h.currentTitle == L("msg.profile.sign_in_needed", ["profile": "dev"]), "dismissing shows the queued one")
                            h.dismiss(key: "n2")
                            self.hintRouting(h)
                        }
                    }
                }
            }
        }
    }

    /// Which core events become hints (4.4), fed as fake events: no RPC, no AWS.
    private func hintRouting(_ h: HintCenter) {
        wait(20, "snapshot", { self.app.snapshot?.tunnels.contains { $0.name == "bastion" } == true }) { ok in
            guard ok, let t = self.app.snapshot?.tunnels.first(where: { $0.name == "bastion" }) else {
                self.check(false, "demo tunnel bastion is there")
                return self.finish()
            }
            // The failure of a connect the user started is a hint with the suggested action.
            self.app.watchForTest(t.id)
            self.app.coreEventForTest("notify", #"{"level":"warn","tunnel":"bastion","key":"instance.stopped","action":"start-connect"}"#)
            self.check(h.currentTitle == L("hint.connect_failed", ["name": "bastion"]), "a failed connect the user started is a hint")
            // A success after a user's connect.
            self.app.watchForTest(t.id)
            let connected = #"{"tunnel":{"id":"\#(t.id)","name":"bastion","state":"connected","active":0,"localPort":23004,"remotePort":22,"rev":999999}}"#
            self.app.coreEventForTest("state.changed", connected)
            self.check(h.currentTitle == L("hint.connected", ["name": "bastion"]), "a connect the user started ends in a success hint")
            // A background event: a system notification, here unavailable (no app bundle), so a sticky hint.
            self.app.coreEventForTest("notify", #"{"level":"info","tunnel":"web-1","key":"reason.server_idle"}"#)
            DispatchQueue.main.asyncAfter(deadline: .now() + 1) {
                self.check(h.currentTitle == L("msg.reason.server_idle") + " · web-1", "a background event falls back to a sticky hint without notifications")
                self.finish()
            }
        }
    }

    /// Pops the menu up at the top left and captures only the menu's own window (never the whole screen), then closes it.
    func shoot(_ menu: NSMenu, _ out: String, then: @escaping () -> Void) {
        let t = Timer(timeInterval: 1.5, repeats: false) { _ in
            let wins = NSApp.windows.filter { $0.isVisible && $0.className.contains("Menu") }
            guard let w = wins.last else { self.log("menu window not found, no screenshot"); menu.cancelTracking(); return }
            let p = Process()
            p.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
            p.arguments = ["-x", "-o", "-l", String(w.windowNumber), out]
            try? p.run(); p.waitUntilExit()
            self.log("screenshot \(out) (screencapture exit \(p.terminationStatus))")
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
        log("screenshot \(out) (screencapture exit \(p.terminationStatus))")
    }

    /// Refresh Instances (4.3): opens the window with progress right away, the account row says "Scanning…", then the
    /// result replaces the progress. Read-only; nothing is written. SSMT_UI_SCAN_PROFILE picks the profile (default
    /// global); its credentials must be valid.
    func runScan() {
        let profile = ProcessInfo.processInfo.environment["SSMT_UI_SCAN_PROFILE"] ?? "global"
        wait(30, "snapshot", { self.app.snapshot != nil }) { _ in
            guard let acct = self.app.menu.items.first(where: { self.title($0).hasPrefix(profile + " |") }),
                  let sub = acct.submenu, self.perform(sub, L("account.refresh_instances")) else {
                self.check(false, "account \(profile) has Refresh Instances")
                return self.finish()
            }
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.3) {
                let w = NSApp.windows.first { $0.title == L("scan.title", ["profile": profile]) && $0.isVisible }
                self.check(w != nil, "scan window opened within 0.3 s")
                let row = self.app.menu.items.first { self.title($0).hasPrefix(profile + " |") }.map(self.title) ?? ""
                self.check(row.contains(L("account.scanning")), "account row says scanning: \(row)")
                if let w { self.shootWindow(w, "/tmp/ssmt-scan-progress.png") }
                self.wait(90, "scan", { self.app.menu.items.first { self.title($0).hasPrefix(profile + " |") }.map { !self.title($0).contains(L("account.scanning")) } ?? false }) { ok in
                    self.check(ok, "account row recovers after the scan")
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) {
                        if let w { self.shootWindow(w, "/tmp/ssmt-scan-done.png"); w.close() }
                        self.finish()
                    }
                }
            }
        }
    }

    /// Details window: opens, shows the instance ID and local address, explains a failed refresh instead of hanging; captures its own window.
    func runDetails() {
        let name = ProcessInfo.processInfo.environment["SSMT_UI_DETAILS"] ?? "docker-test"
        let title = L("details.title", ["name": name])
        wait(40, "snapshot", { self.app.snapshot != nil && self.app.infos.count == (self.app.snapshot?.tunnels.count ?? -1) }) { _ in
            guard let t = self.app.snapshot?.tunnels.first(where: { $0.name == name }) else {
                self.check(false, "config has tunnel \(name)")
                return self.finish()
            }
            self.check(self.app.menu.items.first { self.title($0) == L("menu.settings") }?.submenu?.items.contains { self.title($0) == L("menu.open_logs") } == false,
                       "Settings no longer has Open Logs Folder")
            self.app.details(t)
            self.wait(20, "details window", { NSApp.windows.contains { $0.title == title && $0.isVisible } }) { ok in
                self.check(ok, "Details window opened")
                // Wait for the background refresh to finish (success or failure).
                DispatchQueue.main.asyncAfter(deadline: .now() + 6) {
                    if let w = NSApp.windows.first(where: { $0.title == title }) {
                        if let out = ProcessInfo.processInfo.environment["SSMT_UI_SHOT"], !out.isEmpty { self.shootWindow(w, out) }
                        w.close()
                    }
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.5) {
                        self.check(!NSApp.windows.contains { $0.title == title && $0.isVisible }, "Details window closes")
                        self.finish()
                    }
                }
            }
        }
    }

    /// About window: opens; diagnostics contain no home directory, account IDs or instance IDs; captures its own window.
    func runAbout() {
        wait(30, "snapshot", { self.app.snapshot != nil }) { _ in
            self.app.about()
            self.wait(10, "about window", { NSApp.windows.contains { $0.title == L("menu.about") && $0.isVisible } }) { ok in
                self.check(ok, "About window opened")
                let info = AboutInfo.current(coreVersion: "x", selfCheck: self.app.selfCheck)
                let diag = info.diagnostics(configPath: CoreClient.home.appendingPathComponent(".config/ssm-tunnel/config.yaml").path)
                self.log(diag)
                self.check(!diag.contains(CoreClient.home.path), "diagnostics have no home directory (replaced with ~)")
                let ids = (self.app.snapshot?.accounts.compactMap(\.accountId) ?? []) + (self.app.snapshot?.tunnels.map(\.id) ?? [])
                self.check(!ids.contains { !$0.isEmpty && diag.contains($0) }, "diagnostics have no account IDs or tunnel IDs")
                self.check(diag.range(of: "i-[0-9a-f]{8,}", options: .regularExpression) == nil, "diagnostics have no instance IDs")
                self.check(!diag.unicodeScalars.contains { (0x4E00...0x9FFF).contains($0.value) }, "diagnostics are English whatever the UI language")
                let comps = Licenses.load()
                self.check(["SSM Tunnel", "session-manager-plugin", "AWS SDK for Go v2", "golang.org/x/crypto"].allSatisfy { n in comps.contains { $0.name == n } },
                           "license viewer lists our license, the plugin and the Go modules (\(comps.count) components)")
                self.check(comps.allSatisfy { !$0.text.isEmpty && !$0.license.isEmpty }, "every component has a license text and an SPDX id")
                AboutWindowController.showLicenses()
                let lw = NSApp.windows.first { $0.title == L("licenses.title") && $0.isVisible }
                self.check(lw != nil, "Third-Party Licenses opens the in-app viewer")
                if let lw, let out = ProcessInfo.processInfo.environment["SSMT_UI_SHOT_LICENSES"], !out.isEmpty {
                    DispatchQueue.main.asyncAfter(deadline: .now() + 0.8) { self.shootWindow(lw, out) }
                }
                if let w = NSApp.windows.first(where: { $0.title == L("menu.about") }), let out = ProcessInfo.processInfo.environment["SSMT_UI_SHOT"], !out.isEmpty {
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

    /// No tunnels in the config yet (the usual first state): the snapshot loads and the menu has content.
    func runEmpty() {
        log("== empty config: waiting for the snapshot")
        wait(30, "snapshot", { self.app.snapshot != nil }) { ok in
            self.check(ok, "snapshot loaded")
            let titles = self.app.menu.items.map(self.title)
            self.check(!titles.contains { $0.contains(L("menu.state_failed")) }, "menu doesn't say the state failed to load")
            self.check(self.app.snapshot?.tunnels.isEmpty == true && self.app.snapshot?.groups.isEmpty == true, "snapshot has empty tunnel and group lists")
            self.check(titles.contains { $0.contains(L("menu.no_tunnels")) }, "menu hints that there are no tunnels yet")
            for name in ["SSH", L("menu.settings"), L("menu.quit")] {
                self.check(titles.contains(name), "menu has \"\(name)\"")
            }
            // Every usable profile can refresh instances, not only through sign-in.
            let allowed = (self.app.snapshot?.accounts ?? []).filter(\.allowed)
            let accountItems = self.app.menu.items + (self.app.menu.items.first { self.title($0) == L("menu.other_profiles") }?.submenu?.items ?? [])
            let withRefresh = accountItems.filter { r in allowed.contains { self.title(r).hasPrefix("\($0.profile) |") } && (r.submenu?.items.contains { self.title($0) == L("account.refresh_instances") } ?? false) }
            self.check(withRefresh.count == allowed.count, "every usable profile has Refresh Instances (\(withRefresh.count)/\(allowed.count))")
            // The accounts section shows only profiles used in config.yaml, the rest under Other Profiles; with none, all.
            let accounts = self.app.snapshot?.accounts ?? []
            let used = accounts.filter { $0.inConfig == true }
            let rows = titles.filter { t in accounts.contains { t.hasPrefix("\($0.profile) |") } }
            if used.isEmpty {
                self.check(rows.count == accounts.count && !titles.contains(L("menu.other_profiles")),
                           "no profiles in the config: all \(accounts.count) listed, no Other Profiles")
            } else {
                let more = self.app.menu.items.first { self.title($0) == L("menu.other_profiles") }?.submenu?.items.map(self.title) ?? []
                self.check(rows.count == used.count, "accounts section lists the \(used.count) profiles used in the config (\(rows.count))")
                self.check(accounts.count == used.count || more.filter { $0.contains(" | ") }.count == accounts.count - used.count,
                           "the other \(accounts.count - used.count) are under Other Profiles")
            }
            self.dump(self.app.menu)
            self.finish()
        }
    }

    /// Menu bar icon states rendered side by side, on a light and a dark strip, at 8x (SSMT_UI_SHOT). Draws the
    /// images directly; never captures the real menu bar (it shows other apps' icons).
    func runIcon() {
        let states: [TrayIcon.State] = [.idle, .connected, .working(phase: 0), .working(phase: 1), .working(phase: 2), .copied]
        let scale: CGFloat = 8, pad: CGFloat = 6
        let cell = NSSize(width: TrayIcon.size.width + pad, height: TrayIcon.size.height + pad)
        let out = NSImage(size: NSSize(width: cell.width * CGFloat(states.count) * scale, height: cell.height * 2 * scale), flipped: false) { r in
            for (row, (bg, fg)) in [(NSColor(white: 0.93, alpha: 1), NSColor.black), (NSColor(white: 0.15, alpha: 1), NSColor.white)].enumerated() {
                bg.setFill()
                NSRect(x: 0, y: CGFloat(1 - row) * cell.height * scale, width: r.width, height: cell.height * scale).fill()
                for (i, st) in states.enumerated() {
                    let icon = TrayIcon.image(st)
                    let tinted = NSImage(size: icon.size, flipped: false) { ir in
                        icon.draw(in: ir)
                        fg.set()
                        ir.fill(using: .sourceAtop)
                        return true
                    }
                    tinted.draw(in: NSRect(x: (CGFloat(i) * cell.width + pad / 2) * scale, y: (CGFloat(1 - row) * cell.height + pad / 2) * scale,
                                           width: icon.size.width * scale, height: icon.size.height * scale))
                }
            }
            return true
        }
        if let path = ProcessInfo.processInfo.environment["SSMT_UI_SHOT"], let tiff = out.tiffRepresentation,
           let png = NSBitmapImageRep(data: tiff)?.representation(using: .png, properties: [:]) {
            try? png.write(to: URL(fileURLWithPath: path))
            log("icon sheet \(path)")
        }
        check(TrayIcon.image(.idle).isTemplate, "the menu bar icon is a template image")
        finish()
    }

    /// Language (Settings › Language): switching applies at once, without a relaunch, in both directions. Uses
    /// L10n.apply so the user's saved choice is not touched.
    func runLanguage() {
        wait(30, "snapshot", { self.app.snapshot != nil }) { _ in
            let start = L10n.language
            var round: [(String, String, String)] = [] // language, Quit, Settings
            for lang in ["zh-Hans", "en", "zh-Hans"] {
                L10n.apply(lang)
                round.append((lang, self.app.menu.items.last.map(self.title) ?? "", self.app.menu.items.first { $0.submenu != nil && $0.image != nil && self.title($0) == L("menu.settings") }.map(self.title) ?? ""))
            }
            self.check(round[0].1 == "退出" && round[1].1 == "Quit" && round[2].1 == "退出", "Quit follows the language at once: \(round.map(\.1))")
            self.check(round[0].2 == "设置" && round[1].2 == "Settings", "Settings follows the language: \(round.map(\.2))")
            self.check(L("msg.reason.idle") != "msg.reason.idle" && L("region.ap-northeast-1") == "东京", "core message keys and region names are translated")
            L10n.apply("en")
            self.check(L("region.ap-northeast-1") == "Tokyo", "English region name")
            self.check(Msg(key: "no.such.key").text == "no.such.key", "unknown message keys fall back to the key")
            let m = Msg(key: "reason.plugin_died", args: ["error": .string("boom")])
            self.check(m.full == L("msg.reason.plugin_died") + ": boom", "detail is appended when the template lacks {error}: \(m.full)")
            self.check(UI.duration(1800) == "30 minutes" && UI.duration(5400) == "1 hour, 30 minutes", "English durations: \(UI.duration(5400))")
            L10n.apply("zh-Hans")
            self.check(UI.duration(1800).contains("30") && UI.duration(1800).contains("分钟"), "Chinese durations: \(UI.duration(1800))")
            var light = NSColor.clear, dark = NSColor.clear
            NSAppearance(named: .aqua)!.performAsCurrentDrawingAppearance { light = UI.idleText.usingColorSpace(.sRGB)! }
            NSAppearance(named: .darkAqua)!.performAsCurrentDrawingAppearance { dark = UI.idleText.usingColorSpace(.sRGB)! }
            self.check(light.brightnessComponent < 0.6 && dark.brightnessComponent > 0.8, "idle text is darker on light menus (\(light.brightnessComponent), \(dark.brightnessComponent))")
            L10n.apply(start)
            self.finish()
        }
    }

    /// Instance status (4.4): after auto sign-in the core queries the configured instances and rows show instance problems.
    /// The config has a healthy instance and one that doesn't exist (gone-box).
    func runInstances() {
        log("== instance status: waiting for silent sign-in and the instance query")
        wait(60, "instance status", { (self.app.snapshot?.tunnels ?? []).allSatisfy { $0.instance != nil } && !(self.app.snapshot?.tunnels.isEmpty ?? true) }) { ok in
            self.check(ok, "every tunnel has an instance status")
            guard ok else { return self.finish() }
            let row = { (name: String) in self.app.menu.items.first { self.title($0).hasPrefix(name + " |") } }
            let good = row("docker-test"), gone = row("gone-box")
            self.check(good.map { !self.title($0).contains(L("state.instance_gone")) && !self.title($0).contains(L("state.instance_offline")) } ?? false,
                       "a healthy instance is not shown offline or gone: \(good.map(self.title) ?? "none")")
            self.check(good?.submenu?.items.contains { self.title($0) == L("tunnel.connect") } ?? false, "a healthy instance can connect")
            self.check(gone.map { self.title($0).contains(L("state.instance_gone")) } ?? false, "a missing instance shows as gone: \(gone.map(self.title) ?? "none")")
            self.check(!(gone?.submenu?.items.contains { self.title($0) == L("tunnel.connect") } ?? true), "a missing instance has no Connect")
            let s = self.app.snapshot?.tunnels.first { $0.name == "docker-test" }?.instance
            self.check(s?.registered == true && s?.pingStatus == "Online" && (s?.agentVersion ?? "").count > 0,
                       "docker-test instance info: \(s?.pingStatus ?? "?") · agent \(s?.agentVersion ?? "?") · \(s?.platform ?? "?")")
            self.finish()
        }
    }

    /// A state refresh while the menu is open must not empty it (AppKit would close the open menu).
    func menuOpenRefresh() {
        log("== refresh while the menu is open")
        let before = app.menu.items.count
        app.simulatedMenuOpen = true
        app.menuWillOpen(app.menu)
        app.refreshForTest()
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
            self.check(self.app.menu.items.count == before && before > 0, "menu items kept while open (\(self.app.menu.items.count)/\(before))")
            self.app.simulatedMenuOpen = false
            self.app.menuDidClose(self.app.menu)
            self.check(self.app.menu.items.count > 0, "menu rebuilt after closing")
            self.connect()
        }
    }

    func connect() {
        log("== connect through the menu")
        let clicked = Date()
        guard let sub = tunnelItem()?.submenu, perform(sub, L("tunnel.connect")) else {
            check(false, "submenu has Connect")
            return finish()
        }
        // Feedback must be immediate: the row says connecting right after the click, before the core answers.
        check(tunnelItem().map { title($0).contains(L("state.connecting")) } ?? false,
              "row says connecting right after the click: \(tunnelItem().map(title) ?? "none")")
        // Watch the states the menu goes through; none may go back to disconnected on the way.
        var seen: [String] = []
        let watch = Timer(timeInterval: 0.05, repeats: true) { _ in
            if let st = self.status()?.state, seen.last != st { seen.append(st) }
        }
        RunLoop.main.add(watch, forMode: .common)
        wait(60, "connect", { self.status()?.state == "connected" }) { ok in
            watch.invalidate()
            self.log(String(format: "connected after %.1f s; states: %@", Date().timeIntervalSince(clicked), seen.joined(separator: " → ")))
            self.check(!seen.contains("disconnected"), "no flash back to disconnected while connecting: \(seen)")
            self.check(ok, "state is connected (\(self.status()?.state ?? "?") \(self.status()?.lastError?.full ?? ""))")
            guard ok else { return self.finish() }
            self.check(self.tunnelItem().map { self.title($0).contains(L("state.connected")) } ?? false, "row says connected")
            // The ⌥ alternate right after the tunnel row.
            if let i = self.app.menu.items.firstIndex(where: { self.title($0).hasPrefix(self.tunnel + " |") }), i + 1 < self.app.menu.items.count {
                let alt = self.app.menu.items[i + 1]
                self.check(alt.isAlternate && alt.keyEquivalentModifierMask == .option && self.title(alt) == L("tunnel.disconnect_named", ["name": self.tunnel]),
                           "⌥ alternate: \(self.title(alt))")
            }
            if let out = ProcessInfo.processInfo.environment["SSMT_UI_SHOT_CONNECTED"], !out.isEmpty { self.shoot(self.app.menu, out, then: self.sshThrough); return }
            self.check(self.tunnelItem()?.submenu?.items.first.map { self.title($0) == L("tunnel.disconnect") } ?? false, "first submenu item is Disconnect")
            let acct = self.app.menu.items.first { self.title($0).hasPrefix("global |") }.map(self.title) ?? ""
            let left = L("account.expires_hours", ["n": 0]).components(separatedBy: "0").last ?? "\u{0}"
            self.check(acct.contains(left) || acct.contains(L("account.signed_in")) || acct.contains(L("account.expires_minutes", ["n": 0]).components(separatedBy: "0").last ?? "\u{0}"),
                       "account row is signed in after connecting: \(acct)")
            self.sshThrough()
        }
    }

    func sshThrough() {
        log("== SSH through the tunnel, watch the connection count")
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
        wait(20, "connections", { (self.status()?.active ?? 0) >= 1 }) { ok in
            self.check(ok, "state has \(self.status()?.active ?? 0) connections")
            self.check(self.tunnelItem().map { self.title($0).contains(L("state.connections.one", ["count": 1])) } ?? false, "row says 1 connection")
            DispatchQueue.global().async {
                p.waitUntilExit()
                let text = String(data: out.fileHandleForReading.readDataToEndOfFile(), encoding: .utf8) ?? ""
                DispatchQueue.main.async {
                    self.check(p.terminationStatus == 0, "SSH succeeded: \(text.trimmingCharacters(in: .whitespacesAndNewlines).replacingOccurrences(of: "\n", with: " / "))")
                    self.wait(10, "connection closed", { self.status()?.active == 0 }) { ok in
                        self.check(ok, "connection count back to 0 after SSH")
                        if ProcessInfo.processInfo.environment["SSMT_UI_SELFTEST_QUIT_CONNECTED"] != nil {
                            self.log("== quitting with the tunnel up: the UI must wait for the core to disconnect and end the session")
                            return self.finish()
                        }
                        self.disconnect()
                    }
                }
            }
        }
    }

    func disconnect() {
        log("== disconnect through the menu")
        guard let sub = tunnelItem()?.submenu, perform(sub, L("tunnel.disconnect")) else {
            check(false, "submenu has Disconnect")
            return finish()
        }
        wait(30, "disconnect", { self.status()?.state == "disconnected" }) { ok in
            self.check(ok, "state is disconnected")
            self.check(self.tunnelItem()?.submenu?.items.first.map { self.title($0) == L("tunnel.connect") } ?? false, "first submenu item is Connect again")
            self.finish()
        }
    }

    func finish() {
        log("== result: \(failures == 0 ? "all passed" : "\(failures) failed"); quitting through the menu (should exit as soon as the core is done)")
        quitStarted = Date()
        atexit { if let t = UISelfTest.quitStartedGlobal { print(String(format: "quit took %.1f s", Date().timeIntervalSince(t))) } }
        UISelfTest.quitStartedGlobal = quitStarted
        _ = perform(app.menu, L("menu.quit"))
    }

    var quitStarted: Date?
    static var quitStartedGlobal: Date?
}
#endif
