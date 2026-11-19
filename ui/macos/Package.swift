// swift-tools-version:5.10
// macOS 托盘界面（设计文档 5.2）。用 Xcode 打开这个文件即可调试；命令行构建见 build-app.sh。
import PackageDescription

let package = Package(
    name: "SSMTunnel",
    platforms: [.macOS(.v13)],
    targets: [
        .executableTarget(name: "SSMTunnel", path: "Sources/SSMTunnel"),
    ]
)
