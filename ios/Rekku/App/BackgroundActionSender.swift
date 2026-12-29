import ActivityKit
import Foundation
import RekkuProtocol
import UIKit
import UserNotifications
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "backgroundAction")

struct BackgroundActionRequest: Sendable {
  let agent: AgentID
  let label: String
  let failureVerb: String
  let message: ClientMessage
  let resolvesRequest: RequestID?
}

/// Sends a single user action over `POST /v1/action` from a lock-screen notification action or
/// Live Activity button without opening the app.
@MainActor
final class BackgroundActionSender {
  private static let totalBudget: Duration = .seconds(22)
  private static let maxTailnetWait: Duration = .seconds(18)
  private static let minHTTPTimeout: TimeInterval = 4
  private static let maxHTTPTimeout: TimeInterval = 15

  private let hosts: HostStore
  private let tailnet: Tailnet

  init(hosts: HostStore, tailnet: Tailnet) {
    self.hosts = hosts
    self.tailnet = tailnet
  }

  func sendFromNotification(_ request: BackgroundActionRequest) async {
    let state = NotificationBackgroundState()
    state.taskID = UIApplication.shared.beginBackgroundTask(withName: "RekkuBackgroundAction") {
      MainActor.assumeIsolated {
        state.workTask?.cancel()
        if !state.settled {
          state.settled = true
          Self.scheduleFailureNotification(
            title: request.label,
            body: "Could not \(request.failureVerb) — tap to open",
            agent: request.agent)
        }
        state.endBackgroundTaskIfNeeded()
      }
    }

    let task = Task { @MainActor in
      await self.perform(request, notificationState: state)
      state.settled = true
    }
    state.workTask = task
    await task.value
    state.settled = true
    state.endBackgroundTaskIfNeeded()
  }

  func sendFromLiveActivity(_ request: BackgroundActionRequest) async {
    await perform(request, notificationState: nil)
  }

  private func perform(
    _ request: BackgroundActionRequest,
    notificationState: NotificationBackgroundState?
  ) async {
    let startedAt = ContinuousClock.now
    let deadline = startedAt + Self.totalBudget
    let kind = Self.actionKind(of: request.message)

    logger.notice(
      "Background action starting (kind=\(kind, privacy: .public), sinceLaunchMs=\(LaunchClock.elapsedMilliseconds(), privacy: .public))"
    )

    let host: PairedHost
    let token: String
    do {
      guard let currentHost = hosts.hosts.first,
        let storedToken = try hosts.token(for: currentHost),
        !storedToken.isEmpty
      else {
        logger.error("Background action aborted: Rekku is not paired with a Mac.")
        await postFailureIfNeeded(
          "Rekku is not paired with a Mac — tap to open",
          for: request, notificationState: notificationState)
        return
      }
      host = currentHost
      token = storedToken
    } catch {
      logger.error(
        "Background action aborted: could not read device token: \(error.localizedDescription, privacy: .public)"
      )
      await postFailureIfNeeded(
        "Rekku is not paired with a Mac — tap to open",
        for: request, notificationState: notificationState)
      return
    }

    let tailnetTimeout = min(deadline - ContinuousClock.now, Self.maxTailnetWait)
    let session: URLSession
    do {
      session = try await tailnet.waitForProxySessionForBackground(timeout: tailnetTimeout)
    } catch {
      let elapsedMs = Self.durationMilliseconds(ContinuousClock.now - startedAt)
      logger.error(
        "Background action failed waiting for Tailscale (kind=\(kind, privacy: .public), elapsedMs=\(elapsedMs, privacy: .public)): \(error.localizedDescription, privacy: .public)"
      )
      await postFailureIfNeeded(
        "Could not \(request.failureVerb) — tap to open",
        for: request, notificationState: notificationState)
      return
    }

    let tailnetReadyMs = Self.durationMilliseconds(ContinuousClock.now - startedAt)
    logger.notice(
      "Background action Tailscale ready (kind=\(kind, privacy: .public), tailnetReadyMs=\(tailnetReadyMs, privacy: .public))"
    )

    guard let url = URL(string: "https://\(host.host)/v1/action") else {
      logger.error("Background action aborted: invalid host URL.")
      await postFailureIfNeeded(
        "Could not \(request.failureVerb) — tap to open",
        for: request, notificationState: notificationState)
      return
    }

    let remainingSeconds = Self.durationSeconds(deadline - ContinuousClock.now)
    let requestTimeout = min(max(remainingSeconds, Self.minHTTPTimeout), Self.maxHTTPTimeout)
    var urlRequest = URLRequest(url: url, timeoutInterval: requestTimeout)
    urlRequest.httpMethod = "POST"
    urlRequest.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
    urlRequest.setValue("application/json", forHTTPHeaderField: "Content-Type")
    do {
      urlRequest.httpBody = try JSONEncoder().encode(request.message)
    } catch {
      logger.error(
        "Background action failed encoding body: \(error.localizedDescription, privacy: .public)")
      await postFailureIfNeeded(
        "Could not \(request.failureVerb) — tap to open",
        for: request, notificationState: notificationState)
      return
    }

    let data: Data
    let response: URLResponse
    do {
      (data, response) = try await session.data(for: urlRequest)
    } catch {
      let totalMs = Self.durationMilliseconds(ContinuousClock.now - startedAt)
      logger.error(
        "Background action HTTP request failed (kind=\(kind, privacy: .public), totalMs=\(totalMs, privacy: .public)): \(error.localizedDescription, privacy: .public)"
      )
      await postFailureIfNeeded(
        "Could not \(request.failureVerb) — tap to open",
        for: request, notificationState: notificationState)
      return
    }

    let status = (response as? HTTPURLResponse)?.statusCode ?? 0
    let totalMs = Self.durationMilliseconds(ContinuousClock.now - startedAt)
    logger.notice(
      "Background action completed (kind=\(kind, privacy: .public), status=\(status, privacy: .public), totalMs=\(totalMs, privacy: .public))"
    )

    if (200..<300).contains(status) {
      if let resolvedRequest = request.resolvesRequest {
        await updateLocalLiveActivity(
          agent: request.agent, resolvedRequest: resolvedRequest, markWorking: true)
      }
      return
    }

    let actionError = try? JSONDecoder().decode(ActionError.self, from: data)
    if status == 409 || actionError?.code == .outdated {
      if let resolvedRequest = request.resolvesRequest {
        await updateLocalLiveActivity(
          agent: request.agent, resolvedRequest: resolvedRequest, markWorking: false)
      }
      await postFailureIfNeeded(
        "Already handled — tap to open",
        for: request, notificationState: notificationState)
      return
    }

    if let actionError {
      let trimmed = actionError.message.trimmingCharacters(in: .whitespacesAndNewlines)
      if status == 503 || actionError.code == .chasmUnavailable || trimmed.isEmpty {
        await postFailureIfNeeded(
          "Could not \(request.failureVerb) — tap to open",
          for: request, notificationState: notificationState)
      } else {
        await postFailureIfNeeded(
          "\(trimmed) Tap to open.",
          for: request, notificationState: notificationState)
      }
      return
    }

    await postFailureIfNeeded(
      "Could not \(request.failureVerb) — tap to open",
      for: request, notificationState: notificationState)
  }

  private func postFailureIfNeeded(
    _ body: String,
    for request: BackgroundActionRequest,
    notificationState: NotificationBackgroundState?
  ) async {
    guard notificationState?.settled != true else { return }
    await Self.postFailureNotification(
      title: request.label, body: body, agent: request.agent)
  }

  private func updateLocalLiveActivity(
    agent: AgentID,
    resolvedRequest: RequestID,
    markWorking: Bool
  ) async {
    for activity in Activity<AgentPanelAttributes>.activities {
      guard activity.activityState == .active else { continue }
      var updated = activity.content.state
      guard
        let index = updated.rows.firstIndex(where: {
          $0.agent == agent && $0.request == resolvedRequest
        })
      else { continue }

      updated.rows[index].request = nil
      updated.rows[index].requestSummary = nil
      if markWorking {
        updated.rows[index].status = .working
        updated.rows[index].reason = nil
        updated.rows[index].since = Int(Date.now.timeIntervalSince1970)
        updated.waiting = max(0, updated.waiting - 1)
        updated.working += 1
      }
      await activity.update(ActivityContent(state: updated, staleDate: activity.content.staleDate))
    }
  }

  private static func makeFailureNotificationRequest(
    title: String, body: String, agent: AgentID
  ) -> UNNotificationRequest {
    let content = UNMutableNotificationContent()
    content.title = title.isEmpty ? "Rekku" : title
    content.body = body
    content.sound = .default
    content.userInfo = ["agent": agent.rawValue]
    return UNNotificationRequest(
      identifier: "rekku-action-failed-\(agent.rawValue)",
      content: content,
      trigger: nil)
  }

  private static func postFailureNotification(title: String, body: String, agent: AgentID) async {
    let request = makeFailureNotificationRequest(title: title, body: body, agent: agent)
    do {
      try await UNUserNotificationCenter.current().add(request)
    } catch {
      logger.error(
        "Could not schedule fallback notification: \(error.localizedDescription, privacy: .public)")
    }
  }

  private static func scheduleFailureNotification(title: String, body: String, agent: AgentID) {
    let request = makeFailureNotificationRequest(title: title, body: body, agent: agent)
    UNUserNotificationCenter.current().add(request) { error in
      if let error {
        logger.error(
          "Could not schedule fallback notification: \(error.localizedDescription, privacy: .public)"
        )
      }
    }
  }

  private static func actionKind(of message: ClientMessage) -> String {
    switch message {
    case .approve: "approve"
    case .deny: "deny"
    case .answer: "answer"
    case .prompt: "prompt"
    default: "action"
    }
  }

  private static func durationSeconds(_ duration: Duration) -> TimeInterval {
    let (seconds, attoseconds) = duration.components
    return TimeInterval(seconds) + TimeInterval(attoseconds) / 1_000_000_000_000_000_000
  }

  private static func durationMilliseconds(_ duration: Duration) -> Int {
    let (seconds, attoseconds) = duration.components
    return Int(seconds * 1_000 + attoseconds / 1_000_000_000_000_000)
  }
}

@MainActor
private final class NotificationBackgroundState {
  var settled = false
  var taskID = UIBackgroundTaskIdentifier.invalid
  var workTask: Task<Void, Never>?

  func endBackgroundTaskIfNeeded() {
    guard taskID != .invalid else { return }
    let id = taskID
    taskID = .invalid
    UIApplication.shared.endBackgroundTask(id)
  }
}
