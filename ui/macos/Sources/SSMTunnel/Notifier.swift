import Foundation
import UserNotifications

/// System notifications (4.4): only when the user needs to know or act, with a suggested action button.
final class Notifier: NSObject, UNUserNotificationCenterDelegate {
    /// The user clicked a notification button: action is "login", "force-connect", "start-connect" or "edit-config"; tunnel and profile as sent by the core.
    var onAction: ((String, String, String) -> Void)?
    private var center: UNUserNotificationCenter?
    /// Whether system notifications can be shown at all (permission granted, alerts on). When not, background events
    /// fall back to hints (4.4). Updated on every post and when the app becomes active.
    private(set) var available = true

    func setUp() {
        // UNUserNotificationCenter crashes when not running from an app bundle (e.g. swift run).
        guard Bundle.main.bundleIdentifier != nil else { return }
        let c = UNUserNotificationCenter.current()
        c.delegate = self
        c.requestAuthorization(options: [.alert, .sound]) { [weak self] _, _ in self?.checkAvailable() }
        center = c
        registerCategories()
    }

    /// Re-reads the notification settings (the user may have turned notifications off in System Settings).
    func checkAvailable(_ done: ((Bool) -> Void)? = nil) {
        guard let center else {
            available = false
            done?(false)
            return
        }
        center.getNotificationSettings { s in
            let ok = (s.authorizationStatus == .authorized || s.authorizationStatus == .provisional) && s.alertSetting != .disabled
            DispatchQueue.main.async {
                self.available = ok
                done?(ok)
            }
        }
    }

    /// Action button titles are part of the category: re-register them when the language changes.
    func registerCategories() {
        center?.setNotificationCategories([
            UNNotificationCategory(identifier: "login", actions: [
                UNNotificationAction(identifier: "login", title: L("notify.action.login"), options: [.foreground]),
            ], intentIdentifiers: []),
            UNNotificationCategory(identifier: "force-connect", actions: [
                UNNotificationAction(identifier: "force-connect", title: L("notify.action.force_connect")),
            ], intentIdentifiers: []),
            UNNotificationCategory(identifier: "start-connect", actions: [
                UNNotificationAction(identifier: "start-connect", title: L("notify.action.start_connect"), options: [.foreground]),
            ], intentIdentifiers: []),
            UNNotificationCategory(identifier: "edit-config", actions: [
                UNNotificationAction(identifier: "edit-config", title: L("notify.action.edit_config"), options: [.foreground]),
            ], intentIdentifiers: []),
        ])
    }

    /// Posts a system notification, or calls fallback when notifications are unavailable (then shown as a hint).
    func post(_ e: NotifyEvent, fallback: @escaping (NotifyEvent) -> Void) {
        checkAvailable { [weak self] ok in
            if ok { self?.deliver(e) } else { fallback(e) }
        }
    }

    private func deliver(_ e: NotifyEvent) {
        guard let center else {
            NSLog("notification: %@ %@", e.tunnel ?? "", e.msg.full)
            return
        }
        let c = UNMutableNotificationContent()
        // Title: the translated message and the tunnel; body: the untranslated detail (AWS error etc.), if any.
        c.title = [e.msg.text, e.tunnel ?? ""].filter { !$0.isEmpty }.joined(separator: " · ")
        c.body = e.msg.detail ?? ""
        if let a = e.action, !a.isEmpty { c.categoryIdentifier = a }
        c.userInfo = ["tunnel": e.tunnel ?? "", "profile": e.profile ?? "", "action": e.action ?? ""]
        center.add(UNNotificationRequest(identifier: UUID().uuidString, content: c, trigger: nil))
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                withCompletionHandler done: @escaping (UNNotificationPresentationOptions) -> Void) {
        done([.banner, .list])
    }

    func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                withCompletionHandler done: @escaping () -> Void) {
        let info = response.notification.request.content.userInfo
        let tunnel = info["tunnel"] as? String ?? ""
        let profile = info["profile"] as? String ?? ""
        if ["login", "force-connect", "start-connect", "edit-config"].contains(response.actionIdentifier) {
            DispatchQueue.main.async { self.onAction?(response.actionIdentifier, tunnel, profile) }
        }
        done()
    }
}
