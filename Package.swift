// swift-tools-version: 6.2
import PackageDescription

// SwiftPM 支持从仓库根目录或 sdk/swift 引用同一份清单。
let swift = Context.packageDirectory.hasSuffix("/sdk/swift") ? "" : "sdk/swift/"

let package = Package(
    name: "LuminyraMast",
    platforms: [.iOS(.v16), .macCatalyst(.v16), .macOS(.v13)],
    products: [.library(name: "LuminyraMast", targets: ["LuminyraMast"])],
    targets: [
        .target(name: "LuminyraMast", path: swift + "Sources/LuminyraMast"),
        .testTarget(name: "LuminyraMastTests", dependencies: ["LuminyraMast"],
                    path: swift + "Tests/LuminyraMastTests"),
    ],
    swiftLanguageModes: [.v6]
)
