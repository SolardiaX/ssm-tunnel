// swift-tools-version:5.10
// macOS tray UI (design doc 5.2). Open this file in Xcode to debug; for command-line builds see build-app.sh.
import PackageDescription

let package = Package(
    name: "SSMTunnel",
    platforms: [.macOS(.v13)],
    targets: [
        .executableTarget(name: "SSMTunnel", path: "Sources/SSMTunnel"),
    ]
)
