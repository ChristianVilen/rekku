import Foundation
import RekkuProtocol
import UIKit
import UserNotifications
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "backgroundAction")

/// An action from a notification or from the Live Activity panel.
struct BackgroundActionRequest: Sendable {
  let agent: AgentID
  let content: ActionContent
  /// The title of the notification when the action fails.
  let label: String
  let action: IdentifiedAction

  init(_ content: ActionContent, for agent: AgentID, label: String) {
    self.agent = agent
    self.content = content
    self.label = label.isEmpty ? "Rekku" : label
    action = IdentifiedAction(action: .agent(agent, content))
  }

  fileprivate var verb: String {
    switch content {
    case .approve: "allow"
    case .deny: "deny"
    case .answer: "send answer"
    default: "send reply"
    }
  }

  /// What the panel shows on the way and after a success.
  fileprivate var panelAnswers: (onItsWay: PanelAnswer, done: PanelAnswer)? {
    switch content {
    case .approve: (.allowing, .allowed)
    case .deny: (.denying, .denied)
    default: nil
    }
  }
}

/// Sends an action over HTTP while the app is in the background and has no socket.
/// `ActionOutbox` does the same over the socket of the open app.
@MainActor
final class BackgroundActionSender {
  /// iOS gives about 30 seconds. The rest is for the panel and the notification.
  private static let totalBudget: Duration = .seconds(22)
  private static let maxTailnetWait: Duration = .seconds(18)
  private static let maxHTTPTimeout: Duration = .seconds(15)
  private static let retryDelay: Duration = .seconds(1)
  private static let noRedirectDelegate = NoRedirectDelegate()

  private struct InFlightRequestKey: Hashable {
    let agent: AgentID
    let request: RequestID
  }

  private let hosts: HostStore
  private let tailnet: Tailnet
  private let unsentTexts: UnsentTexts
  private var inFlightRequests: Set<InFlightRequestKey> = []

  init(hosts: HostStore, tailnet: Tailnet, unsentTexts: UnsentTexts) {
    self.hosts = hosts
    self.tailnet = tailnet
    self.unsentTexts = unsentTexts
  }

  func send(_ request: BackgroundActionRequest) async {
    if let text = request.content.ownContent?.text {
      unsentTexts.willSend(text, with: request.action.id, to: request.agent)
    }
    let key = request.content.request.map {
      InFlightRequestKey(agent: request.agent, request: $0)
    }
    if let key, !inFlightRequests.insert(key).inserted {
      logger.notice("Ignored a second answer to the same request.")
      unsentTexts.didEnd(request.action.id, worked: false)
      return
    }
    defer { if let key { inFlightRequests.remove(key) } }

    let work = Task { await deliver(request) }
    // When iOS takes the time back, the work ends at once with `tryAgain`. The report then takes
    // only a moment, so the background task can end after it.
    let backgroundTask = UIApplication.shared.beginBackgroundTask(withName: "RekkuAction") {
      work.cancel()
    }
    let outcome = await work.value
    unsentTexts.didEnd(request.action.id, worked: outcome == .done)
    await report(outcome, of: request)
    if backgroundTask != .invalid { UIApplication.shared.endBackgroundTask(backgroundTask) }
  }

  private func deliver(_ request: BackgroundActionRequest) async -> ActionOutcome {
    async let isInPanel: Void = showInPanel(request.panelAnswers?.onItsWay, for: request)
    let outcome = await post(request)
    await isInPanel
    return outcome
  }

  private func report(_ outcome: ActionOutcome, of request: BackgroundActionRequest) async {
    switch outcome {
    case .done:
      await showInPanel(request.panelAnswers?.done, for: request)
    case .outdated:
      await showInPanel(.alreadyHandled, for: request)
      await notify("Already handled — tap to open", about: request)
    case .failed(let message):
      await showInPanel(nil, for: request)
      let saysHow = message.range(of: "open rekku", options: .caseInsensitive) != nil
      await notify(saysHow ? message : "\(message) Tap to open.", about: request)
    case .tryAgain:
      await showInPanel(nil, for: request)
      await notify("Could not \(request.verb) — tap to open", about: request)
    }
  }

  private func showInPanel(_ answer: PanelAnswer?, for request: BackgroundActionRequest) async {
    guard let answered = request.content.request else { return }
    await AgentPanels.show(answer, to: answered, of: request.agent)
  }

  // MARK: - HTTP

  /// Gives `tryAgain` when the time is over.
  private func post(_ request: BackgroundActionRequest) async -> ActionOutcome {
    let start = ContinuousClock.now
    let deadline = start + Self.totalBudget
    logger.notice(
      "Background action starting (verb=\(request.verb, privacy: .public), sinceLaunchMs=\(LaunchClock.elapsedMilliseconds(), privacy: .public))"
    )
    do {
      guard let urlRequest = try makeURLRequest(for: request.action) else {
        logger.error("Background action aborted: Rekku is not paired with a Mac.")
        return .failed("Rekku is not paired with a Mac.")
      }
      while true {
        let session = try await tailnet.waitForProxySessionForBackground(
          timeout: min(deadline - .now, Self.maxTailnetWait))
        let outcome = await attempt(urlRequest, over: session, until: deadline)
        let elapsed = LaunchClock.milliseconds(in: .now - start)
        logger.notice(
          "Background action attempt ended (verb=\(request.verb, privacy: .public), outcome=\(outcome.logName, privacy: .public), elapsedMs=\(elapsed, privacy: .public))"
        )
        guard outcome == .tryAgain, .now + Self.retryDelay < deadline, !Task.isCancelled else {
          return outcome
        }
        try await Task.sleep(for: Self.retryDelay)
      }
    } catch {
      // Tailscale cannot run, for example without a sign-in, or the Keychain gave an error. The
      // device can still be paired, so do not send the owner to pair again.
      logger.error("Background action failed: \(error.localizedDescription)")
      return .tryAgain
    }
  }

  private func attempt(
    _ urlRequest: URLRequest, over session: URLSession, until deadline: ContinuousClock.Instant
  ) async -> ActionOutcome {
    var urlRequest = urlRequest
    let timeout = min(max(deadline - .now, .seconds(1)), Self.maxHTTPTimeout)
    urlRequest.timeoutInterval = TimeInterval(LaunchClock.milliseconds(in: timeout)) / 1000
    do {
      let (data, response) = try await session.data(
        for: urlRequest, delegate: Self.noRedirectDelegate)
      return ActionOutcome(status: (response as? HTTPURLResponse)?.statusCode ?? 0, body: data)
    } catch {
      logger.error("Background action HTTP request failed: \(error.localizedDescription)")
      return ActionOutcome(of: error)
    }
  }

  /// `nil` when no Mac is paired.
  private func makeURLRequest(for action: IdentifiedAction) throws -> URLRequest? {
    guard let host = hosts.hosts.first, let token = try hosts.token(for: host), !token.isEmpty
    else { return nil }
    guard let url = URL(string: "https://\(host.host)/v1/action") else {
      throw URLError(.badURL)
    }
    var urlRequest = URLRequest(url: url)
    urlRequest.httpMethod = "POST"
    urlRequest.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
    urlRequest.setValue("application/json", forHTTPHeaderField: "Content-Type")
    // The number is only for a socket.
    urlRequest.httpBody = try JSONEncoder().encode(action.message(number: 0))
    return urlRequest
  }

  // MARK: - Failure notification

  private func notify(_ body: String, about request: BackgroundActionRequest) async {
    let content = UNMutableNotificationContent()
    content.title = request.label
    content.body = body
    content.sound = .default
    content.userInfo = [NotificationUserInfoKey.agent: request.agent.rawValue]
    do {
      try await UNUserNotificationCenter.current().add(
        UNNotificationRequest(
          identifier: "rekku-action-failed-\(request.agent.rawValue)", content: content,
          trigger: nil))
    } catch {
      logger.error("Could not schedule fallback notification: \(error.localizedDescription)")
    }
  }
}

extension ActionOutcome {
  /// Without the message, which can have text of the owner's project.
  fileprivate var logName: String {
    switch self {
    case .done: "done"
    case .tryAgain: "tryAgain"
    case .outdated: "outdated"
    case .failed: "failed"
    }
  }
}

private final class NoRedirectDelegate: NSObject, URLSessionTaskDelegate, Sendable {
  func urlSession(
    _ session: URLSession,
    task: URLSessionTask,
    willPerformHTTPRedirection response: HTTPURLResponse,
    newRequest request: URLRequest,
    completionHandler: @escaping @Sendable (URLRequest?) -> Void
  ) {
    completionHandler(nil)
  }
}
