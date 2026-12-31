import ActivityKit
import Foundation
import Observation
import UIKit
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "liveActivity")

/// Keeps the push-to-start token of the Live Activity panel and calls `onConfigChanged` when the
/// token, the setting, the permission of iOS, or the panel on the phone changes. The server starts
/// and updates the panel. The app ends it when the owner turns it off or unpairs, and shows the
/// owner's answer to a request in it (`AgentPanels`). An iPad shows no panel, so on iPad this sends
/// nothing.
@MainActor
@Observable
final class LiveActivityManager {
  enum Backing {
    case persistent(UserDefaults)
    case memory
  }

  private static let tokenKey = "rekku.liveActivity.pushToStartToken"
  private static let userEnabledKey = "rekku.liveActivity.enabled"
  private static let hasUnsentOffKey = "rekku.liveActivity.hasUnsentOff"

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
      }
      if !userEnabled {
        if systemEnabled { hasUnsentOff = true }
        endPanels()
      }
      onConfigChanged?()
    }
  }

  /// Whether iOS currently allows Live Activities for this app.
  private(set) var systemEnabled: Bool {
    didSet {
      if oldValue, !systemEnabled, userEnabled { hasUnsentOff = true }
    }
  }

  /// `true` from the time when the panel was turned off until the Mac knows it. When the owner turns
  /// the panel on again before that, the Mac must still get the "off". Else it sees no change and
  /// does not start a new panel. It is on disk, because the app can end before it connects.
  @ObservationIgnored private(set) var hasUnsentOff: Bool {
    didSet {
      guard hasUnsentOff != oldValue, case .persistent(let defaults) = backing else { return }
      defaults.set(hasUnsentOff, forKey: Self.hasUnsentOffKey)
    }
  }

  /// Whether a panel is on this phone.
  var panelShown: Bool { !shownPanels.isEmpty }

  var enabled: Bool {
    isSupported && userEnabled && systemEnabled
  }

  @ObservationIgnored var onConfigChanged: (() -> Void)?

  @ObservationIgnored private let backing: Backing
  @ObservationIgnored private var tokenTask: Task<Void, Never>?
  @ObservationIgnored private var enablementTask: Task<Void, Never>?
  @ObservationIgnored private var panelsTask: Task<Void, Never>?
  /// Each follows the state of one panel until the panel is gone.
  @ObservationIgnored private var panelTasks: [String: Task<Void, Never>] = [:]
  @ObservationIgnored private var shownPanels: Set<String> = []

  init(backing: Backing, isSupported: Bool, systemEnabled: Bool? = nil) {
    self.backing = backing
    self.isSupported = isSupported
    switch backing {
    case .persistent(let defaults):
      token = defaults.string(forKey: Self.tokenKey)
      userEnabled = defaults.object(forKey: Self.userEnabledKey) as? Bool ?? true
      hasUnsentOff = defaults.bool(forKey: Self.hasUnsentOffKey)
      self.systemEnabled =
        systemEnabled ?? (isSupported ? ActivityAuthorizationInfo().areActivitiesEnabled : false)
    case .memory:
      userEnabled = true
      hasUnsentOff = false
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
    for activity in AgentPanels.shown { follow(activity) }
    panelsTask = Task { [weak self] in
      for await activity in Activity<AgentPanelAttributes>.activityUpdates {
        self?.follow(activity)
      }
    }
  }

  private func follow(_ activity: Activity<AgentPanelAttributes>) {
    let id = activity.id
    guard panelTasks[id] == nil else { return }
    setPanel(id, isShown: AgentPanels.isShown(activity.activityState))
    let states = activity.activityStateUpdates
    panelTasks[id] = Task { [weak self] in
      for await state in states {
        self?.setPanel(id, isShown: AgentPanels.isShown(state))
      }
      self?.panelTasks[id] = nil
    }
  }

  private func setPanel(_ id: String, isShown: Bool) {
    let wasShown = panelShown
    if isShown { shownPanels.insert(id) } else { shownPanels.remove(id) }
    guard panelShown != wasShown else { return }
    logger.info("Live Activity panel shown=\(self.panelShown, privacy: .public)")
    onConfigChanged?()
  }

  /// Reads the panels again. The updates of the time in the background can still be on their way.
  func refreshPanels() {
    guard case .persistent = backing, isSupported else { return }
    shownPanels = Set(AgentPanels.shown.map(\.id))
  }

  func offDidArrive() {
    hasUnsentOff = false
  }

  /// Takes the panel off the lock screen. The server is not part of this.
  func endPanels() {
    guard case .persistent = backing, isSupported else { return }
    Task { await AgentPanels.endAll() }
  }

  /// Starts ending any shown Live Activities off the main actor for app termination,
  /// calling `completion` once finished. Returns `false` without calling `completion` if
  /// Live Activities are not supported or not persistent.
  func endPanelsOnTerminate(completion: @escaping @Sendable () -> Void) -> Bool {
    guard case .persistent = backing, isSupported else { return false }
    Task.detached {
      await AgentPanels.endAll()
      completion()
    }
    return true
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
