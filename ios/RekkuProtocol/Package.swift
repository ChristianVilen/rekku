// swift-tools-version: 6.2

import PackageDescription

let package = Package(
  name: "RekkuProtocol",
  platforms: [.iOS("26.0"), .macOS("26.0")],
  products: [
    .library(name: "RekkuProtocol", targets: ["RekkuProtocol"])
  ],
  targets: [
    .target(name: "RekkuProtocol"),
    .testTarget(name: "RekkuProtocolTests", dependencies: ["RekkuProtocol"]),
  ],
  swiftLanguageModes: [.v6]
)
