import Foundation
import UserNotifications

/// 系统通知（4.4）：只在需要用户知道或处理时通知，带建议的操作按钮。
final class Notifier: NSObject, UNUserNotificationCenterDelegate {
    /// 用户点了通知里的按钮：action 是 "login" 或 "force-connect"，tunnel 是隧道名。
    var onAction: ((String, String) -> Void)?
    private var center: UNUserNotificationCenter?

    func setUp() {
        // 不在 app 包里运行（比如 swift run）时，UNUserNotificationCenter 会直接崩溃。
        guard Bundle.main.bundleIdentifier != nil else { return }
        let c = UNUserNotificationCenter.current()
        c.delegate = self
        c.requestAuthorization(options: [.alert, .sound]) { _, _ in }
        c.setNotificationCategories([
            UNNotificationCategory(identifier: "login", actions: [
                UNNotificationAction(identifier: "login", title: "重新登录", options: [.foreground]),
            ], intentIdentifiers: []),
            UNNotificationCategory(identifier: "force-connect", actions: [
                UNNotificationAction(identifier: "force-connect", title: "仍然尝试连接"),
            ], intentIdentifiers: []),
        ])
        center = c
    }

    func post(_ e: NotifyEvent) {
        guard let center else {
            NSLog("通知：%@ %@", e.tunnel ?? "", e.text)
            return
        }
        let c = UNMutableNotificationContent()
        let lines = e.text.split(separator: "\n", maxSplits: 1).map(String.init)
        c.title = [lines.first ?? "", e.tunnel ?? ""].filter { !$0.isEmpty }.joined(separator: " · ")
        c.body = lines.count > 1 ? lines[1] : ""
        if let a = e.action, !a.isEmpty { c.categoryIdentifier = a }
        c.userInfo = ["tunnel": e.tunnel ?? "", "action": e.action ?? ""]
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
        if response.actionIdentifier == "login" || response.actionIdentifier == "force-connect" {
            DispatchQueue.main.async { self.onAction?(response.actionIdentifier, tunnel) }
        }
        done()
    }
}
