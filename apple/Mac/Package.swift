// swift-tools-version: 6.0
import PackageDescription

// The native Mac app (#23942): Persona's screens written in Loom (TelegramMessenger/Loom), rendered with Core Animation,
// on top of the shared headless wire package. Built for macOS only, so it stays out of the iOS, watch and Vision targets
// (scripts/test/test_apple_no_macos_branches.py skips packages that declare a macOS platform). Design, phases and the
// web parity table: docs/plans/plan-loom-mac.md.
//
// PersonaMacKit: hub pairing, pinned TLS, the REST client, the event socket, routes, shortcuts and the island model.
// Foundation, Security and CryptoKit only; no Loom, no AppKit.
// PersonaMacLoom: the Loom host profile (prelude, libraries, strings), the JSON bridge and the screen catalog. LoomCore and
// LoomCompiler only, so its tests compile every screen without a window.
// PersonaMac: the app (AppKit, LoomUI): windows, menu bar, notifications, login item, deep links, the notch island.
let loomRevision = "f993135e69d70969e1a38f968da76c768859b9fd"

let package = Package(
    name: "PersonaMac",
    platforms: [.macOS(.v15)],
    products: [
        .executable(name: "PersonaMac", targets: ["PersonaMac"]),
        .library(name: "PersonaMacKit", targets: ["PersonaMacKit"]),
        .library(name: "PersonaMacLoom", targets: ["PersonaMacLoom"]),
    ],
    dependencies: [
        .package(path: "../Packages/PersonaWire"),
        .package(path: "../Packages/PersonaNavigationSchedules"),
        .package(path: "../Packages/PersonaModuleAPI"),
        .package(url: "https://github.com/TelegramMessenger/Loom.git", revision: loomRevision),
    ],
    targets: [
        .target(
            name: "PersonaMacKit",
            dependencies: [
                .product(name: "PersonaWire", package: "PersonaWire"),
                .product(name: "PersonaNavigationSchedules", package: "PersonaNavigationSchedules"),
            ],
            swiftSettings: [.swiftLanguageMode(.v5)]
        ),
        .target(
            name: "PersonaMacLoom",
            dependencies: [
                "PersonaMacKit",
                .product(name: "LoomCore", package: "Loom"),
                .product(name: "LoomCompiler", package: "Loom"),
            ],
            resources: [.copy("Profile"), .copy("Screens")],
            swiftSettings: [.swiftLanguageMode(.v5)]
        ),
        .executableTarget(
            name: "PersonaMac",
            dependencies: [
                "PersonaMacKit",
                "PersonaMacLoom",
                .product(name: "PersonaWire", package: "PersonaWire"),
                .product(name: "PersonaModuleAPI", package: "PersonaModuleAPI"),
                .product(name: "LoomCore", package: "Loom"),
                .product(name: "LoomCompiler", package: "Loom"),
                .product(name: "LoomUI", package: "Loom"),
            ],
            swiftSettings: [.swiftLanguageMode(.v5)]
        ),
        .testTarget(
            name: "PersonaMacKitTests",
            dependencies: ["PersonaMacKit", .product(name: "PersonaWire", package: "PersonaWire")],
            swiftSettings: [.swiftLanguageMode(.v5)]
        ),
        .testTarget(
            name: "PersonaMacLoomTests",
            dependencies: [
                "PersonaMacLoom",
                "PersonaMacKit",
                .product(name: "LoomCore", package: "Loom"),
                .product(name: "LoomCompiler", package: "Loom"),
            ],
            swiftSettings: [.swiftLanguageMode(.v5)]
        ),
    ]
)
