import ActivityKit
import Foundation
import Observation
import UIKit
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "liveActivity")

/// Keeps the push-to-start token of the Live Activity panel and calls `onConfigChanged` when the
/// token, user toggle, or system permission changes. The server starts and updates the panel; the
/// app only registers. An iPad shows no panel, so on iPad this sends nothing.
@MainActor
@Observable
final class LiveActivityManager {
  enum Backing {
    case persistent(UserDefaults)
    case memory
  }

  private static let tokenKey = "rekku.liveActivity.pushToStartToken"
  private static let userEnabledKey = "rekku.liveActivity.enabled"

  /// `false` on iPad. Then the app sends no `liveActivityConfig`.
  let isSupported: Bool

  /// The push-to-start token in lowercase hexadecimal. `nil` until iOS gives one.
  private(set) var token: String?

  /// Whether the user has enabled Live Activities in Rekku Settings.
  var userEnabled: Bool {
    didSet {
      guard userEnabled != oldValue else { return }
      if case .persistent(let defaults) = backing {
        defaults.set(userEnabled, forKey: Self.userEnabledKey)
        if !userEnabled {
          Task {
            for activity in Activity<AgentPanelAttributes>.activities {
              await activity.end(nil, dismissalPolicy: .immediate)
            }
          }
        }
      }
      onConfigChanged?()
    }
  }

  /// Whether iOS currently allows Live Activities for this app.
  private(set) var systemEnabled: Bool

  /// `true` when the device supports Live Activities and both the user and iOS allow them.
  var enabled: Bool {
    isSupported && userEnabled && systemEnabled
  }

  @ObservationIgnored var onConfigChanged: (() -> Void)?

  @ObservationIgnored private let backing: Backing
  @ObservationIgnored private var tokenTask: Task<Void, Never>?
  @ObservationIgnored private var enablementTask: Task<Void, Never>?

  init(backing: Backing, isSupported: Bool, systemEnabled: Bool? = nil) {
    self.backing = backing
    self.isSupported = isSupported
    switch backing {
    case .persistent(let defaults):
      token = defaults.string(forKey: Self.tokenKey)
      userEnabled = defaults.object(forKey: Self.userEnabledKey) as? Bool ?? true
      self.systemEnabled =
        systemEnabled ?? (isSupported ? ActivityAuthorizationInfo().areActivitiesEnabled : false)
    case .memory:
      userEnabled = true
      self.systemEnabled = systemEnabled ?? isSupported
    }
  }

  static func live() -> LiveActivityManager {
    let manager = LiveActivityManager(
      backing: .persistent(.standard),
      isSupported: UIDevice.current.userInterfaceIdiom == .phone)
    manager.startObserving()
    return manager
  }

  static func memory(isSupported: Bool = false, systemEnabled: Bool = true) -> LiveActivityManager {
    LiveActivityManager(
      backing: .memory, isSupported: isSupported, systemEnabled: systemEnabled)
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
        guard let self else { return }
        logger.info("Live Activities enabled=\(enabled, privacy: .public)")
        self.systemEnabled = enabled
        self.onConfigChanged?()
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
