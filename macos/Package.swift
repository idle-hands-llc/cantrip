// swift-tools-version: 6.2
import PackageDescription

let package = Package(
    name: "CantripApp",
    platforms: [
        .macOS(.v14),
    ],
    products: [
        .executable(name: "CantripApp", targets: ["CantripApp"]),
    ],
    dependencies: [
        .package(url: "https://github.com/FluidInference/FluidAudio.git", from: "0.18.7", traits: []),
    ],
    targets: [
        .executableTarget(
            name: "CantripApp",
            dependencies: [
                .product(name: "FluidAudio", package: "FluidAudio"),
            ],
            resources: [
                .copy("EdgeGlow.metal"),
            ]
        ),
        .testTarget(name: "CantripAppTests", dependencies: ["CantripApp"]),
    ],
    swiftLanguageModes: [.v5]
)
