// swift-tools-version: 6.0
import PackageDescription

// What the iPhone, iPad and Apple TV apps share: Muncher's API client and models, the device
// profile, default tracks, subtitle look and WebVTT, and the wording of details. No UI, so
// `swift test` runs it on a Mac without a simulator.
let package = Package(
    name: "MuncherKit",
    platforms: [.iOS(.v18), .tvOS(.v18), .macOS(.v15)],
    products: [
        .library(name: "MuncherKit", targets: ["MuncherKit"]),
    ],
    targets: [
        .target(name: "MuncherKit"),
        .testTarget(name: "MuncherKitTests", dependencies: ["MuncherKit"]),
    ]
)
