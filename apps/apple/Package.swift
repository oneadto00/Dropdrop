// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "DropdropAppleShell",
    platforms: [
        .macOS(.v13),
        .iOS(.v16),
    ],
    products: [
        .library(
            name: "DropdropAppleShell",
            targets: ["DropdropAppleShell"]
        ),
    ],
    targets: [
        .target(
            name: "DropdropAppleShell",
            resources: [
                .copy("Resources/web"),
            ]
        ),
        .executableTarget(
            name: "DropdropAppleSelfTest",
            dependencies: ["DropdropAppleShell"]
        ),
        .testTarget(
            name: "DropdropAppleShellTests",
            dependencies: ["DropdropAppleShell"]
        ),
    ]
)
