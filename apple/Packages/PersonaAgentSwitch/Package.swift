// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "PersonaAgentSwitch",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: [.library(name: "PersonaAgentSwitch", targets: ["PersonaAgentSwitch"])],
    dependencies: [.package(path: "../PersonaWire")],
    targets: [
        .target(name: "PersonaAgentSwitch", dependencies: ["PersonaWire"]),
        .testTarget(name: "PersonaAgentSwitchTests", dependencies: ["PersonaAgentSwitch", "PersonaWire"]),
    ]
)
