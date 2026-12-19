// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "PersonaNavigationSchedules",
    platforms: [.macOS(.v15), .iOS(.v18)],
    products: [.library(name: "PersonaNavigationSchedules", targets: ["PersonaNavigationSchedules"])],
    dependencies: [.package(path: "../PersonaWire")],
    targets: [
        .target(name: "PersonaNavigationSchedules", dependencies: ["PersonaWire"]),
        .testTarget(name: "PersonaNavigationSchedulesTests", dependencies: ["PersonaNavigationSchedules"])
    ]
)
