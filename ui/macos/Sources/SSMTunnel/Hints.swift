import AppKit
import SwiftUI

/// Operation hints (4.4): a small panel under the menu bar icon that answers what the user just did ("web-1
/// connected", "Could not start the instance"). It never takes focus and goes away on its own. Background events
/// are system notifications instead, because a hint is gone before anyone who stepped away sees it; only when system
/// notifications are unavailable do they fall back to hints, which then stay until dismissed.
struct Hint {
    enum Style { case success, info, failure }

    /// Hints with the same key replace each other in place (a tunnel's "Starting…" becomes "Connected").
    var key: String
    var style: Style
    var title: String
    var detail: String?
    var actions: [(title: String, run: () -> Void)] = []
    /// Shows a spinner and stays until replaced (waiting for an instance to start).
    var inProgress = false
    /// A background event shown because system notifications are unavailable: stays until dismissed, and queues.
    var sticky = false
    var onClick: (() -> Void)?
}

final class HintCenter {
    /// "Show Operation Hints" in Settings; on by default. Fallback hints for background events show regardless,
    /// since otherwise those events would not show anywhere.
    static var enabled: Bool {
        get { UserDefaults.standard.object(forKey: "hints.enabled") as? Bool ?? true }
        set { UserDefaults.standard.set(newValue, forKey: "hints.enabled") }
    }

    /// The status item button the panel hangs under.
    weak var anchor: NSStatusBarButton?
    /// While the menu is open hints wait: the menu shows the state itself, and a panel over it would be in the way.
    var menuOpen: () -> Bool = { false }

    private var panel: NSPanel?
    private var current: Hint?
    #if DEBUG
    /// For the self-test: the visible hint's window and title.
    var visibleWindow: NSWindow? { panel?.isVisible == true && current != nil ? panel : nil }
    var currentTitle: String? { current?.title }
    var queued: Int { queue.count }
    #endif
    private var waiting: Hint?   // the latest hint that arrived while the menu was open
    private var queue: [Hint] = [] // sticky hints behind the current one
    private var timer: Timer?
    private var hovering = false

    func show(_ h: Hint) {
        if menuOpen() {
            if h.sticky { queue.append(h) } else { waiting = h }
            return
        }
        if let c = current, c.sticky, c.key != h.key {
            // Never push a sticky hint away; ordinary ones replace it only for the same subject.
            if h.sticky { queue.append(h); render() } else { queue.insert(c, at: 0); present(h) }
            return
        }
        present(h)
    }

    /// The menu closed: show what arrived meanwhile.
    func menuClosed() {
        if let w = waiting {
            waiting = nil
            show(w)
        } else if current == nil, !queue.isEmpty {
            present(queue.removeFirst())
        }
    }

    func dismiss(key: String) {
        if current?.key == key { close() }
        queue.removeAll { $0.key == key }
    }

    private func present(_ h: Hint) {
        current = h
        let p = render()
        if !p.isVisible {
            p.alphaValue = NSWorkspace.shared.accessibilityDisplayShouldReduceMotion ? 1 : 0
            p.orderFrontRegardless()
            if p.alphaValue == 0 { NSAnimationContext.runAnimationGroup { $0.duration = 0.15; p.animator().alphaValue = 1 } }
        }
        // VoiceOver reads it out: the panel itself never gets focus.
        NSAccessibility.post(element: NSApp as Any, notification: .announcementRequested,
                             userInfo: [.announcement: [h.title, h.detail].compactMap { $0 }.joined(separator: ". "),
                                        .priority: NSAccessibilityPriorityLevel.high.rawValue])
        arm()
    }

    /// Draws the current hint (again, e.g. when the queue behind it grew) and places the panel.
    @discardableResult private func render() -> NSPanel {
        let p = panel ?? makePanel()
        guard let h = current else { return p }
        let view = HintView(hint: h, more: queue.count, onClose: { [weak self] in self?.close() },
                            onHover: { [weak self] on in self?.hovering = on; if !on { self?.arm() } })
        let host = NSHostingView(rootView: view)
        host.frame.size = host.fittingSize
        p.contentView = host
        p.setContentSize(host.fittingSize)
        place(p)
        return p
    }

    /// Success 2.5 s, info 4 s, failure 8 s; paused while the pointer is over the hint. Sticky and in-progress hints stay.
    private func arm() {
        timer?.invalidate()
        guard let h = current, !h.sticky, !h.inProgress, !hovering else { return }
        let secs: TimeInterval = h.style == .failure ? 8 : h.style == .info ? 4 : 2.5
        timer = Timer.scheduledTimer(withTimeInterval: secs, repeats: false) { [weak self] _ in self?.close() }
    }

    private func close() {
        timer?.invalidate()
        current = nil
        hovering = false
        if !queue.isEmpty { present(queue.removeFirst()); return }
        guard let p = panel, p.isVisible else { return }
        if NSWorkspace.shared.accessibilityDisplayShouldReduceMotion {
            p.orderOut(nil)
        } else {
            NSAnimationContext.runAnimationGroup({ $0.duration = 0.2; p.animator().alphaValue = 0 }) { [weak self] in
                if self?.current == nil { p.orderOut(nil) }
            }
        }
    }

    private func makePanel() -> NSPanel {
        let p = NSPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: true)
        p.level = .statusBar
        p.isOpaque = false
        p.backgroundColor = .clear
        p.hasShadow = true
        p.hidesOnDeactivate = false
        p.isReleasedWhenClosed = false
        p.collectionBehavior = [.canJoinAllSpaces, .stationary, .ignoresCycle, .fullScreenAuxiliary]
        panel = p
        return p
    }

    /// Centered under the menu bar icon, kept inside the screen.
    private func place(_ p: NSPanel) {
        let size = p.frame.size
        guard let b = anchor, let w = b.window, let screen = w.screen ?? NSScreen.main else {
            if let s = NSScreen.main?.visibleFrame { p.setFrameOrigin(NSPoint(x: s.maxX - size.width - 12, y: s.maxY - size.height - 8)) }
            return
        }
        let icon = w.convertToScreen(b.convert(b.bounds, to: nil))
        let vis = screen.visibleFrame
        let x = min(max(icon.midX - size.width / 2, vis.minX + 8), vis.maxX - size.width - 8)
        p.setFrameOrigin(NSPoint(x: x, y: icon.minY - size.height - 6))
    }
}

private struct HintView: View {
    let hint: Hint
    let more: Int
    let onClose: () -> Void
    let onHover: (Bool) -> Void

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            icon.frame(width: 18, height: 18)
            VStack(alignment: .leading, spacing: 4) {
                Text(hint.title).font(.system(size: 13, weight: .semibold)).fixedSize(horizontal: false, vertical: true)
                if let d = hint.detail, !d.isEmpty {
                    Text(d).font(.system(size: 12)).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                }
                if !hint.actions.isEmpty {
                    HStack(spacing: 8) {
                        ForEach(Array(hint.actions.enumerated()), id: \.offset) { _, a in
                            Button(a.title) { onClose(); a.run() }.controlSize(.small)
                        }
                    }.padding(.top, 2)
                }
                if more > 0 {
                    Text(L("hint.more", ["count": more])).font(.system(size: 11)).foregroundStyle(.tertiary)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            if hint.sticky || hint.style == .failure {
                Button(action: onClose) { Image(systemName: "xmark").font(.system(size: 10, weight: .bold)).frame(width: 16, height: 16) }
                    .buttonStyle(.plain).foregroundStyle(.secondary).fixedSize().accessibilityLabel(L("button.close"))
            }
        }
        .padding(12)
        .frame(width: 320, alignment: .leading)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 10))
        .overlay(RoundedRectangle(cornerRadius: 10).strokeBorder(.separator, lineWidth: 0.5))
        .contentShape(Rectangle())
        .onTapGesture { if let c = hint.onClick { onClose(); c() } }
        .onHover(perform: onHover)
    }

    @ViewBuilder private var icon: some View {
        if hint.inProgress {
            ProgressView().controlSize(.small)
        } else {
            switch hint.style {
            case .success: Image(systemName: "checkmark.circle.fill").foregroundStyle(.green)
            case .info: Image(systemName: "info.circle.fill").foregroundStyle(.blue)
            case .failure: Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange)
            }
        }
    }
}
