import AppKit

let app = NSApplication.shared
L10n.reload()
let controller = AppController()
app.delegate = controller
// Menu bar app: no Dock icon (LSUIElement in Info.plist when bundled; this covers `swift run`).
app.setActivationPolicy(.accessory)
app.run()
