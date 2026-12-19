// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "PersonaIntegrations",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: [.library(name: "PersonaIntegrations", targets: ["PersonaIntegrations"])],
    dependencies: [.package(path: "../PersonaWire")],
    targets: [
        .target(name: "PersonaIntegrations", dependencies: ["PersonaWire"]),
        .testTarget(name: "PersonaIntegrationsTests", dependencies: ["PersonaIntegrations"]),
    ]
)
