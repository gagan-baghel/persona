// swift-tools-version: 6.2
import PackageDescription

// Run native/terminal-vt/scripts/build-apple.sh before building or testing the package.
let strictSwift: [SwiftSetting] = [
    .swiftLanguageMode(.v6),
    .defaultIsolation(nil),
    .enableExperimentalFeature("StrictConcurrency"),
    .unsafeFlags(["-warnings-as-errors"]),
]

let package = Package(
    name: "PersonaTerminalVT",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: [
        .library(name: "PersonaTerminalVT", targets: ["PersonaTerminalVT"]),
    ],
    targets: [
        .binaryTarget(name: "PersonaTerminalVTC", path: "build/PersonaTerminalVTC.xcframework"),
        .target(
            name: "PersonaTerminalVT",
            dependencies: ["PersonaTerminalVTC"],
            swiftSettings: strictSwift
        ),
        .testTarget(
            name: "PersonaTerminalVTTests",
            dependencies: ["PersonaTerminalVT"],
            swiftSettings: strictSwift
        ),
    ]
)
