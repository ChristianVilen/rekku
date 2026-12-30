// swift-tools-version: 6.2

import PackageDescription

// Only for `swift test`. XcodeGen builds the app from project.yml.
let package = Package(
  name: "RekkuMenu",
  platforms: [.macOS("26.0")],
  targets: [
    .target(
      name: "RekkuMenu",
      path: "Rekku",
      exclude: [
        "Assets.xcassets", "LaunchAgents", "MenuBarContentView.swift", "QRCodeView.swift",
        "RekkuMacApp.swift",
      ],
      sources: [
        "ControlClient.swift", "Debug", "LaunchAgentController.swift", "MenuBarModel.swift",
      ]
    ),
    .testTarget(name: "RekkuMenuTests", dependencies: ["RekkuMenu"]),
  ],
  swiftLanguageModes: [.v6]
)
