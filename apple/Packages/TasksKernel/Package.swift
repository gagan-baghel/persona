// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "TasksKernel",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: [
        .library(name: "TasksKernel", targets: ["TasksKernel"]),
        .library(name: "PersonalTodos", targets: ["PersonalTodos"]),
        .library(name: "TaskWorkspace", targets: ["TaskWorkspace"]),
    ],
    dependencies: [.package(path: "../PersonaWire")],
    targets: [
        .target(name: "TasksKernel", dependencies: ["PersonaWire"]),
        .target(name: "PersonalTodos", dependencies: ["TasksKernel", "PersonaWire"]),
        .target(name: "TaskWorkspace", dependencies: ["TasksKernel", "PersonaWire"]),
        .testTarget(name: "TasksKernelTests", dependencies: ["TasksKernel", "PersonalTodos", "TaskWorkspace", "PersonaWire"]),
    ]
)
