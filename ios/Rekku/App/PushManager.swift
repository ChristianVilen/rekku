import Foundation
import Observation
import RekkuProtocol
import UIKit
import UserNotifications
import os

private let logger = Logger(subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "push")

enum NotificationUserInfoKey {
  static let agent = "agent"
  static let request = "request"
}

enum NotificationActionCategory {
  static let approval = "REKKU_APPROVAL"
  static let approvalSimple = "REKKU_APPROVAL_SIMPLE"
  static let question = "REKKU_QUESTION"
  static let done = "REKKU_DONE"

  enum Action: String {
    case allow = "REKKU_ACTION_ALLOW"
    case deny = "REKKU_ACTION_DENY"
    case denyReason = "REKKU_ACTION_DENY_REASON"
    case answer = "REKKU_ACTION_ANSWER"
    case reply = "REKKU_ACTION_REPLY"
  }
}

@MainActor
@Observable
final class PushManager {
  enum Backing {
    case persistent(UserDefaults)
    case memory
  }

  private static let pushEnabledKey = "rekku.push.enabled"
  private static let notifyAlwaysKey = "rekku.push.notifyAlways"
  private static let notifyDoneKey = "rekku.push.notifyDone"
  private static let deviceTokenKey = "rekku.push.deviceToken"

  /// When `true`, this device sends its APNs token to the Mac so it receives push notifications.
  var pushEnabled: Bool {
    didSet {
      guard pushEnabled != oldValue else { return }
      if case .persistent(let defaults) = backing {
        defaults.set(pushEnabled, forKey: Self.pushEnabledKey)
      }
      if pushEnabled, authorizationStatus == .notDetermined {
        requestPermission()
      }
      onConfigChanged?()
    }
  }

  /// When `true`, the server sends pushes even while the owner is active at the Mac.
  var notifyAlways: Bool {
    didSet {
      guard notifyAlways != oldValue else { return }
      if case .persistent(let defaults) = backing {
        defaults.set(notifyAlways, forKey: Self.notifyAlwaysKey)
      }
      onConfigChanged?()
    }
  }

  /// When `true`, the server sends pushes when an agent finishes (`working` to `done`).
  var notifyDone: Bool {
    didSet {
      guard notifyDone != oldValue else { return }
      if case .persistent(let defaults) = backing {
        defaults.set(notifyDone, forKey: Self.notifyDoneKey)
      }
      onConfigChanged?()
    }
  }

  private(set) var deviceToken: String?
  private(set) var authorizationStatus: UNAuthorizationStatus
  private(set) var hasRefreshedAuthorization: Bool

  var effectiveDeviceToken: String? {
    pushEnabled ? deviceToken : nil
  }

  /// `true` once notification authorization has been checked and, when push notifications are
  /// enabled and authorized, an APNs token is available. Prevents sending `token: nil` on cold
  /// launch before APNs answers.
  var isReadyToSync: Bool {
    guard hasRefreshedAuthorization else { return false }
    if pushEnabled && authorizationStatus == .authorized {
      return deviceToken != nil
    }
    return true
  }

  var isSandbox: Bool {
    #if DEBUG
      true
    #else
      false
    #endif
  }

  @ObservationIgnored var onConfigChanged: (() -> Void)?
  @ObservationIgnored var onOpenLink: ((PanelLink) -> Void)?
  @ObservationIgnored var shouldSuppressForegroundBanner: ((AgentID?) -> Bool)?

  @ObservationIgnored private let backing: Backing

  init(backing: Backing, authorizationStatus: UNAuthorizationStatus = .notDetermined) {
    self.backing = backing
    self.authorizationStatus = authorizationStatus
    switch backing {
    case .persistent(let defaults):
      pushEnabled = defaults.object(forKey: Self.pushEnabledKey) as? Bool ?? true
      notifyAlways = defaults.bool(forKey: Self.notifyAlwaysKey)
      notifyDone = defaults.object(forKey: Self.notifyDoneKey) as? Bool ?? true
      deviceToken = defaults.string(forKey: Self.deviceTokenKey)
      hasRefreshedAuthorization = false
    case .memory:
      pushEnabled = true
      notifyAlways = false
      notifyDone = true
      deviceToken = nil
      hasRefreshedAuthorization = true
    }
  }

  static func live() -> PushManager {
    PushManager(backing: .persistent(.standard))
  }

  static func memory(authorizationStatus: UNAuthorizationStatus = .authorized) -> PushManager {
    PushManager(backing: .memory, authorizationStatus: authorizationStatus)
  }

  static func registerNotificationCategories() {
    let allow = UNNotificationAction(
      identifier: NotificationActionCategory.Action.allow.rawValue,
      title: "Allow",
      options: [.authenticationRequired])
    let deny = UNNotificationAction(
      identifier: NotificationActionCategory.Action.deny.rawValue,
      title: "Deny",
      options: [.authenticationRequired, .destructive])
    let denyReason = UNTextInputNotificationAction(
      identifier: NotificationActionCategory.Action.denyReason.rawValue,
      title: "Deny with reason…",
      options: [.authenticationRequired, .destructive],
      textInputButtonTitle: "Deny",
      textInputPlaceholder: "Reason")
    let answer = UNTextInputNotificationAction(
      identifier: NotificationActionCategory.Action.answer.rawValue,
      title: "Reply…",
      options: [.authenticationRequired],
      textInputButtonTitle: "Send",
      textInputPlaceholder: "Answer")
    let reply = UNTextInputNotificationAction(
      identifier: NotificationActionCategory.Action.reply.rawValue,
      title: "Reply…",
      options: [.authenticationRequired],
      textInputButtonTitle: "Send",
      textInputPlaceholder: "Message")

    let categories: Set<UNNotificationCategory> = [
      UNNotificationCategory(
        identifier: NotificationActionCategory.approval,
        actions: [allow, deny, denyReason],
        intentIdentifiers: [],
        options: []),
      UNNotificationCategory(
        identifier: NotificationActionCategory.approvalSimple,
        actions: [allow, deny],
        intentIdentifiers: [],
        options: []),
      UNNotificationCategory(
        identifier: NotificationActionCategory.question,
        actions: [answer],
        intentIdentifiers: [],
        options: []),
      UNNotificationCategory(
        identifier: NotificationActionCategory.done,
        actions: [reply],
        intentIdentifiers: [],
        options: []),
    ]
    UNUserNotificationCenter.current().setNotificationCategories(categories)
  }

  func refreshAuthorizationStatus() {
    guard case .persistent(let defaults) = backing else { return }
    Task {
      let settings = await UNUserNotificationCenter.current().notificationSettings()
      let wasReady = isReadyToSync
      authorizationStatus = settings.authorizationStatus
      hasRefreshedAuthorization = true
      switch settings.authorizationStatus {
      case .authorized:
        UIApplication.shared.registerForRemoteNotifications()
        if !wasReady && isReadyToSync {
          onConfigChanged?()
        }
      case .denied, .notDetermined:
        let hadToken = deviceToken != nil
        if hadToken {
          deviceToken = nil
          defaults.removeObject(forKey: Self.deviceTokenKey)
        }
        if hadToken || (!wasReady && isReadyToSync) {
          onConfigChanged?()
        }
      default:
        if !wasReady && isReadyToSync {
          onConfigChanged?()
        }
      }
    }
  }

  func requestPermission() {
    guard case .persistent(let defaults) = backing else {
      authorizationStatus = .authorized
      return
    }
    Task {
      do {
        let granted = try await UNUserNotificationCenter.current().requestAuthorization(
          options: [.alert, .sound, .badge])
        let settings = await UNUserNotificationCenter.current().notificationSettings()
        authorizationStatus = settings.authorizationStatus
        hasRefreshedAuthorization = true
        if granted {
          UIApplication.shared.registerForRemoteNotifications()
        } else if deviceToken != nil {
          deviceToken = nil
          defaults.removeObject(forKey: Self.deviceTokenKey)
          onConfigChanged?()
        }
      } catch {
        logger.error(
          "Could not request notification permission: \(error.localizedDescription, privacy: .public)"
        )
      }
    }
  }

  func didRegisterDeviceToken(_ data: Data) {
    let hex = data.hexString
    guard hex != deviceToken else { return }
    deviceToken = hex
    if case .persistent(let defaults) = backing {
      defaults.set(hex, forKey: Self.deviceTokenKey)
    }
    logger.info("Registered APNs device token.")
    onConfigChanged?()
  }

  func didTapNotification(_ link: PanelLink) {
    onOpenLink?(link)
  }
}

/// Gives APNs tokens and notification taps to `PushManager`, and notification actions to
/// `LiveServices`.
@MainActor
final class RekkuAppDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate {
  var onTerminate: (() -> Void)?
  private weak var push: PushManager?
  private var pendingTokenData: Data?
  private var pendingLink: PanelLink?

  func attach(_ push: PushManager) {
    guard self.push !== push else { return }
    self.push = push
    if let pendingTokenData {
      self.pendingTokenData = nil
      push.didRegisterDeviceToken(pendingTokenData)
    }
    if let pendingLink {
      self.pendingLink = nil
      push.didTapNotification(pendingLink)
    }
  }

  func application(
    _ application: UIApplication,
    didFinishLaunchingWithOptions launchOptions: [UIApplication.LaunchOptionsKey: Any]? = nil
  ) -> Bool {
    UNUserNotificationCenter.current().delegate = self
    PushManager.registerNotificationCategories()
    return true
  }

  func application(
    _ application: UIApplication,
    didRegisterForRemoteNotificationsWithDeviceToken deviceToken: Data
  ) {
    if let push {
      push.didRegisterDeviceToken(deviceToken)
    } else {
      pendingTokenData = deviceToken
    }
  }

  func application(
    _ application: UIApplication,
    didFailToRegisterForRemoteNotificationsWithError error: any Error
  ) {
    logger.error(
      "Could not register for remote notifications: \(error.localizedDescription, privacy: .public)"
    )
  }

  func applicationWillTerminate(_ application: UIApplication) {
    onTerminate?()
  }

  nonisolated func userNotificationCenter(
    _ center: UNUserNotificationCenter,
    willPresent notification: UNNotification,
    withCompletionHandler completionHandler:
      @escaping @Sendable (UNNotificationPresentationOptions) -> Void
  ) {
    let agent = Self.agent(of: notification)
    let isRemotePush = notification.request.trigger is UNPushNotificationTrigger
    runOnMainActor {
      let suppress = isRemotePush && (self.push?.shouldSuppressForegroundBanner?(agent) ?? false)
      completionHandler(suppress ? [] : [.banner, .sound])
    }
  }

  nonisolated func userNotificationCenter(
    _ center: UNUserNotificationCenter,
    didReceive response: UNNotificationResponse,
    withCompletionHandler completionHandler: @escaping @Sendable () -> Void
  ) {
    if response.actionIdentifier == UNNotificationDefaultActionIdentifier {
      let link = Self.agent(of: response.notification).map(PanelLink.agent) ?? .agents
      runOnMainActor {
        if let push = self.push {
          push.didTapNotification(link)
        } else {
          self.pendingLink = link
        }
        completionHandler()
      }
      return
    }

    if response.actionIdentifier == UNNotificationDismissActionIdentifier {
      runOnMainActor {
        completionHandler()
      }
      return
    }

    if let actionRequest = Self.backgroundActionRequest(for: response) {
      runOnMainActor {
        Task { @MainActor in
          await LiveServices.shared.backgroundActions.send(actionRequest)
          completionHandler()
        }
      }
      return
    }

    runOnMainActor {
      completionHandler()
    }
  }

  private nonisolated static func backgroundActionRequest(
    for response: UNNotificationResponse
  ) -> BackgroundActionRequest? {
    guard let action = NotificationActionCategory.Action(rawValue: response.actionIdentifier) else {
      return nil
    }
    let notification = response.notification
    let agent = Self.agent(of: notification)
    let title = notification.request.content.title
    let userText = (response as? UNTextInputNotificationResponse)?.userText
      .trimmingCharacters(in: .whitespacesAndNewlines)

    guard let agent else {
      logger.warning(
        "Dropped notification action \(action.rawValue, privacy: .public): missing agent.")
      return nil
    }

    if action == .reply {
      guard let text = userText, !text.isEmpty else {
        logger.warning(
          "Dropped notification action \(action.rawValue, privacy: .public): empty reply text.")
        return nil
      }
      return BackgroundActionRequest(
        .prompt(PromptContent(text: text), mode: .steer), for: agent, label: title)
    }

    guard let request = Self.request(of: notification) else {
      logger.warning(
        "Dropped notification action \(action.rawValue, privacy: .public): missing request.")
      return nil
    }

    switch action {
    case .allow:
      return BackgroundActionRequest(
        .approve(request: request, always: false), for: agent, label: title)
    case .deny:
      return BackgroundActionRequest(
        .deny(request: request, reason: nil), for: agent, label: title)
    case .denyReason:
      let reason = userText?.isEmpty == false ? userText : nil
      return BackgroundActionRequest(
        .deny(request: request, reason: reason), for: agent, label: title)
    case .answer:
      guard let text = userText, !text.isEmpty else {
        logger.warning(
          "Dropped notification action \(action.rawValue, privacy: .public): empty answer text.")
        return nil
      }
      return BackgroundActionRequest(
        .answer(request: request, answers: [QuestionAnswer(labels: [], text: text)]),
        for: agent, label: title)
    case .reply:
      return nil
    }
  }

  private nonisolated static func agent(of notification: UNNotification) -> AgentID? {
    guard
      let id = notification.request.content.userInfo[NotificationUserInfoKey.agent] as? String,
      !id.isEmpty
    else {
      return nil
    }
    return AgentID(rawValue: id)
  }

  private nonisolated static func request(of notification: UNNotification) -> RequestID? {
    guard
      let id = notification.request.content.userInfo[NotificationUserInfoKey.request] as? String,
      !id.isEmpty
    else {
      return nil
    }
    return RequestID(rawValue: id)
  }

  // UIKit asserts that the `didReceive` completion handler runs on the main thread. Using the
  // Swift `async` overload on a `nonisolated` delegate resumes the synthesized thunk on the
  // cooperative pool and invokes UIKit's completion handler off-main, crashing with
  // `NSInternalInconsistencyException`.
  private nonisolated func runOnMainActor(_ work: @escaping @MainActor () -> Void) {
    if Thread.isMainThread {
      MainActor.assumeIsolated(work)
    } else {
      DispatchQueue.main.async {
        MainActor.assumeIsolated(work)
      }
    }
  }
}

extension Data {
  /// The bytes as lowercase hexadecimal, the form APNs tokens are sent in.
  var hexString: String {
    map { String(format: "%02x", $0) }.joined()
  }
}
