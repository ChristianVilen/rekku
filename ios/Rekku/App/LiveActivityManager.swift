import ActivityKit
import Foundation
import UIKit
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "liveActivity")

/// Keeps the push-to-start token of the Live Activity panel and calls `onConfigChanged` when the
/// token or the permission changes. The server starts and updates the panel; the app only registers.
/// An iPad shows no panel, so on iPad this sends nothing.
@MainActor
final class LiveActivityManager {
  enum Backing {
    case persistent(UserDefaults)
    case memory
  }

  private static let tokenKey = "rekku.liveActivity.pushToStartToken"

  /// `false` on iPad. Then the app sends no `liveActivityConfig`.
  let isSupported: Bool

  /// The push-to-start token in lowercase hexadecimal. `nil` until iOS gives one.
  private(set) var token: String?

  /// `true` when iOS lets the app show Live Activities.
  var enabled: Bool {
    guard isSupported, case .persistent = backing else { return false }
    return ActivityAuthorizationInfo().areActivitiesEnabled
  }

  var onConfigChanged: (() -> Void)?

  private let backing: Backing
  private var tokenTask: Task<Void, Never>?
  private var enablementTask: Task<Void, Never>?

  init(backing: Backing, isSupported: Bool) {
    self.backing = backing
    self.isSupported = isSupported
    if case .persistent(let defaults) = backing {
      token = defaults.string(forKey: Self.tokenKey)
    }
  }

  static func live() -> LiveActivityManager {
    let manager = LiveActivityManager(
      backing: .persistent(.standard),
      isSupported: UIDevice.current.userInterfaceIdiom == .phone)
    manager.startObserving()
    return manager
  }

  static func memory() -> LiveActivityManager {
    LiveActivityManager(backing: .memory, isSupported: false)
  }

  private func startObserving() {
    guard isSupported, tokenTask == nil else { return }
    tokenTask = Task { [weak self] in
      for await data in Activity<AgentPanelAttributes>.pushToStartTokenUpdates {
        self?.didReceiveToken(data)
      }
    }
    enablementTask = Task { [weak self] in
      let authorization = ActivityAuthorizationInfo()
      for await enabled in authorization.activityEnablementUpdates {
        logger.info("Live Activities enabled=\(enabled, privacy: .public)")
        self?.onConfigChanged?()
      }
    }
  }

  private func didReceiveToken(_ data: Data) {
    let hex = data.hexString
    guard hex != token else { return }
    token = hex
    if case .persistent(let defaults) = backing {
      defaults.set(hex, forKey: Self.tokenKey)
    }
    logger.info("Got a Live Activity push-to-start token.")
    onConfigChanged?()
  }
}
