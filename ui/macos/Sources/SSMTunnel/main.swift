import AppKit

let app = NSApplication.shared
let controller = AppController()
app.delegate = controller
// 托盘 app：不在 Dock 里显示（打包后由 Info.plist 的 LSUIElement 决定，这里保证 swift run 时也一样）。
app.setActivationPolicy(.accessory)
app.run()
