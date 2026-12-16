// swift-tools-version:5.10
import PackageDescription

let package = Package(
    name: "Dedub",
    platforms: [.macOS(.v14)],
    products: [
        .library(name: "DedubKit", targets: ["DedubKit"]),
    ],
    targets: [
        .target(
            name: "DedubKit",
            path: "Sources/DedubKit"
        ),
        .executableTarget(
            name: "Dedub",
            dependencies: ["DedubKit"],
            path: "Sources/Dedub",
            resources: [.process("Resources")]
        ),
        .executableTarget(
            name: "CleanupBench",
            dependencies: ["DedubKit"],
            path: "Sources/CleanupBench"
        ),
        .testTarget(
            name: "DedubTests",
            dependencies: ["DedubKit"],
            path: "Tests/DedubTests"
        ),
    ]
)
