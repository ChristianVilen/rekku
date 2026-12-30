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
  let marksWorkingOnSuccess: Bool
  let pendingPanelAction: PanelPendingAction?

  static func approve(agent: AgentID, request: RequestID, label: String) -> Self {
    BackgroundActionRequest(
      agent: agent,
      label: normalizedLabel(label),
      failureVerb: "allow",
      message: .approve(Approve(id: 0, action: .makeULID(), agent: agent, request: request)),
      resolvesRequest: request,
      marksWorkingOnSuccess: true,
      pendingPanelAction: .allowing)
  }

  static func deny(
    agent: AgentID, request: RequestID, label: String, reason: String? = nil
  ) -> Self {
    BackgroundActionRequest(
      agent: agent,
      label: normalizedLabel(label),
      failureVerb: "deny",
      message: .deny(
        Deny(id: 0, action: .makeULID(), agent: agent, request: request, reason: reason)),
      resolvesRequest: request,
      marksWorkingOnSuccess: false,
      pendingPanelAction: .denying)
  }

  static func answer(agent: AgentID, request: RequestID, label: String, text: String) -> Self {
    BackgroundActionRequest(
      agent: agent,
      label: normalizedLabel(label),
      failureVerb: "send answer",
      message: .answer(
        Answer(
          id: 0, action: .makeULID(), agent: agent, request: request,
          answers: [QuestionAnswer(labels: [], text: text)])),
      resolvesRequest: nil,
      marksWorkingOnSuccess: false,
      pendingPanelAction: nil)
  }

  static func reply(agent: AgentID, label: String, text: String) -> Self {
    BackgroundActionRequest(
      agent: agent,
      label: normalizedLabel(label),
      failureVerb: "send reply",
      message: .prompt(
        Prompt(id: 0, action: .makeULID(), agent: agent, text: text, mode: .steer)),
      resolvesRequest: nil,
      marksWorkingOnSuccess: false,
      pendingPanelAction: nil)
  }

  private static func normalizedLabel(_ label: String) -> String {
    label.isEmpty ? "Rekku" : label
  }
}

@MainActor
final class BackgroundActionSender {
  private static let totalBudget: Duration = .seconds(22)
  private static let maxTailnetWait: Duration = .seconds(18)
  private static let maxHTTPTimeout: TimeInterval = 15
  private static let noRedirectDelegate = NoRedirectDelegate()

  private struct InFlightRequestKey: Hashable {
    let agent: AgentID
    let request: RequestID
  }

  private let hosts: HostStore
  private let tailnet: Tailnet
  private var inFlightRequests: Set<InFlightRequestKey> = []

  init(hosts: HostStore, tailnet: Tailnet) {
    self.hosts = hosts
    self.tailnet = tailnet
  }

  func sendFromNotification(_ request: BackgroundActionRequest) async {
    await sendInBackground(request, taskName: "RekkuBackgroundAction")
  }

  func sendFromLiveActivity(_ request: BackgroundActionRequest) async {
    await sendInBackground(request, taskName: "RekkuLiveActivityAction")
  }

  private enum ActionOutcome {
    case succeeded
    case alreadyHandled
    case failed(String)
  }

  private func sendInBackground(_ request: BackgroundActionRequest, taskName: String) async {
    let dedupeKey = request.resolvesRequest.map {
      InFlightRequestKey(agent: request.agent, request: $0)
    }
    if let dedupeKey {
      guard inFlightRequests.insert(dedupeKey).inserted else {
        logger.notice(
          "Ignoring duplicate background action (kind=\(Self.actionKind(of: request.message), privacy: .public), agent=\(request.agent.rawValue, privacy: .public))"
        )
        return
      }
    }
    defer {
      if let dedupeKey {
        inFlightRequests.remove(dedupeKey)
      }
    }

    let state = BackgroundTaskState()
    state.taskID = UIApplication.shared.beginBackgroundTask(withName: taskName) {
      MainActor.assumeIsolated {
        state.workTask?.cancel()
        state.expired = true
        if !state.settled {
          state.settled = true
          state.failureAddInFlight = true
          state.failureTask = Task { @MainActor in
            if let resolvedRequest = request.resolvesRequest, request.pendingPanelAction != nil {
              await self.clearLocalLiveActivityPending(
                agent: request.agent, request: resolvedRequest)
            }
            await Self.postFailureNotification(
              title: request.label,
              body: "Could not \(request.failureVerb) — tap to open",
              agent: request.agent)
            state.failureAddInFlight = false
            state.endBackgroundTaskIfNeeded()
          }
        } else if !state.failureAddInFlight {
          state.endBackgroundTaskIfNeeded()
        }
      }
    }

    let task = Task { @MainActor in
      await self.perform(request, state: state)
      state.settled = true
    }
    state.workTask = task
    await task.value
    state.settled = true
    await state.failureTask?.value
    state.endBackgroundTaskIfNeeded()
  }

  private func perform(
    _ request: BackgroundActionRequest,
    state: BackgroundTaskState
  ) async {
    async let pendingUpdate: Void = startPendingLiveActivityUpdate(for: request)
    let outcome = await executeAction(request)
    await pendingUpdate

    switch outcome {
    case .succeeded:
      state.settled = true
      if let resolvedRequest = request.resolvesRequest {
        await updateLocalLiveActivity(
          agent: request.agent,
          resolvedRequest: resolvedRequest,
          markWorking: request.marksWorkingOnSuccess)
      }
    case .alreadyHandled:
      await postFailureIfNeeded(
        "Already handled — tap to open",
        for: request, state: state)
      if let resolvedRequest = request.resolvesRequest {
        await updateLocalLiveActivity(
          agent: request.agent, resolvedRequest: resolvedRequest, markWorking: false)
      }
    case .failed(let message):
      if let resolvedRequest = request.resolvesRequest, request.pendingPanelAction != nil {
        await clearLocalLiveActivityPending(agent: request.agent, request: resolvedRequest)
      }
      await postFailureIfNeeded(message, for: request, state: state)
    }
  }

  private func startPendingLiveActivityUpdate(for request: BackgroundActionRequest) async {
    guard let resolvedRequest = request.resolvesRequest, let pending = request.pendingPanelAction
    else { return }
    await setLocalLiveActivityPending(
      agent: request.agent, request: resolvedRequest, pending: pending)
  }

  private func executeAction(_ request: BackgroundActionRequest) async -> ActionOutcome {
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
        return .failed("Rekku is not paired with a Mac — tap to open")
      }
      host = currentHost
      token = storedToken
    } catch {
      logger.error(
        "Background action aborted: could not read device token: \(error.localizedDescription)"
      )
      return .failed("Rekku is not paired with a Mac — tap to open")
    }

    let remainingForTailnet = deadline - ContinuousClock.now
    guard remainingForTailnet > .milliseconds(500) else {
      logger.error(
        "Background action timed out before waiting for Tailscale (kind=\(kind, privacy: .public))"
      )
      return .failed("Could not \(request.failureVerb) — tap to open")
    }

    let tailnetTimeout = min(remainingForTailnet, Self.maxTailnetWait)
    let session: URLSession
    do {
      session = try await tailnet.waitForProxySessionForBackground(timeout: tailnetTimeout)
    } catch {
      let elapsedMs = LaunchClock.milliseconds(in: ContinuousClock.now - startedAt)
      logger.error(
        "Background action failed waiting for Tailscale (kind=\(kind, privacy: .public), elapsedMs=\(elapsedMs, privacy: .public)): \(error.localizedDescription)"
      )
      return .failed("Could not \(request.failureVerb) — tap to open")
    }

    let tailnetReadyMs = LaunchClock.milliseconds(in: ContinuousClock.now - startedAt)
    logger.notice(
      "Background action Tailscale ready (kind=\(kind, privacy: .public), tailnetReadyMs=\(tailnetReadyMs, privacy: .public))"
    )

    guard let url = URL(string: "https://\(host.host)/v1/action") else {
      logger.error("Background action aborted: invalid host URL.")
      return .failed("Could not \(request.failureVerb) — tap to open")
    }

    let remainingSeconds = Self.durationSeconds(deadline - ContinuousClock.now)
    guard remainingSeconds > 0.5 else {
      let totalMs = LaunchClock.milliseconds(in: ContinuousClock.now - startedAt)
      logger.error(
        "Background action timed out before HTTP request (kind=\(kind, privacy: .public), totalMs=\(totalMs, privacy: .public))"
      )
      return .failed("Could not \(request.failureVerb) — tap to open")
    }

    let requestTimeout = min(remainingSeconds, Self.maxHTTPTimeout)
    var urlRequest = URLRequest(url: url, timeoutInterval: requestTimeout)
    urlRequest.httpMethod = "POST"
    urlRequest.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
    urlRequest.setValue("application/json", forHTTPHeaderField: "Content-Type")
    do {
      urlRequest.httpBody = try JSONEncoder().encode(request.message)
    } catch {
      logger.error("Background action failed encoding body: \(error.localizedDescription)")
      return .failed("Could not \(request.failureVerb) — tap to open")
    }

    let data: Data
    let response: URLResponse
    do {
      (data, response) = try await Self.sendActionRequest(
        urlRequest, session: session, deadline: deadline, kind: kind)
    } catch {
      let totalMs = LaunchClock.milliseconds(in: ContinuousClock.now - startedAt)
      logger.error(
        "Background action HTTP request failed (kind=\(kind, privacy: .public), totalMs=\(totalMs, privacy: .public)): \(error.localizedDescription)"
      )
      return .failed("Could not \(request.failureVerb) — tap to open")
    }

    let status = (response as? HTTPURLResponse)?.statusCode ?? 0
    let totalMs = LaunchClock.milliseconds(in: ContinuousClock.now - startedAt)
    logger.notice(
      "Background action completed (kind=\(kind, privacy: .public), status=\(status, privacy: .public), totalMs=\(totalMs, privacy: .public))"
    )

    if (200..<300).contains(status) {
      return .succeeded
    }

    if status == 401 {
      return .failed("Device is not paired — tap to open")
    }

    let actionError = try? JSONDecoder().decode(ActionError.self, from: data)
    if status == 409 || actionError?.code == .outdated {
      return .alreadyHandled
    }

    if let actionError {
      let trimmed = actionError.message.trimmingCharacters(in: .whitespacesAndNewlines)
      if status == 503 || actionError.code == .chasmUnavailable || trimmed.isEmpty {
        return .failed("Could not \(request.failureVerb) — tap to open")
      }
      let body =
        trimmed.range(of: "open rekku", options: .caseInsensitive) != nil
        ? trimmed
        : "\(trimmed) Tap to open."
      return .failed(body)
    }

    return .failed("Could not \(request.failureVerb) — tap to open")
  }

  private func postFailureIfNeeded(
    _ body: String,
    for request: BackgroundActionRequest,
    state: BackgroundTaskState
  ) async {
    guard !state.settled else { return }
    state.settled = true
    state.failureAddInFlight = true
    await Self.postFailureNotification(
      title: request.label, body: body, agent: request.agent)
    state.failureAddInFlight = false
    if state.expired {
      state.endBackgroundTaskIfNeeded()
    }
  }

  private func setLocalLiveActivityPending(
    agent: AgentID,
    request: RequestID,
    pending: PanelPendingAction
  ) async {
    for activity in Activity<AgentPanelAttributes>.activities {
      guard activity.activityState == .active else { continue }
      var updated = activity.content.state
      guard
        let index = updated.rows.firstIndex(where: {
          $0.agent == agent && $0.request == request
        })
      else { continue }
      updated.rows[index].pendingAction = pending
      await activity.update(ActivityContent(state: updated, staleDate: activity.content.staleDate))
    }
  }

  private func clearLocalLiveActivityPending(
    agent: AgentID,
    request: RequestID
  ) async {
    for activity in Activity<AgentPanelAttributes>.activities {
      guard activity.activityState == .active else { continue }
      var updated = activity.content.state
      guard
        let index = updated.rows.firstIndex(where: {
          $0.agent == agent && $0.request == request && $0.pendingAction != nil
        })
      else { continue }
      updated.rows[index].pendingAction = nil
      await activity.update(ActivityContent(state: updated, staleDate: activity.content.staleDate))
    }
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
      updated.rows[index].pendingAction = nil
      if markWorking {
        updated.rows[index].status = .working
        updated.rows[index].reason = nil
        updated.rows[index].since = Int(Date.now.timeIntervalSince1970)
        updated.waiting = max(0, updated.waiting - 1)
        updated.working += 1
        updated.rows = updated.rows
          .enumerated()
          .sorted { lhs, rhs in
            let lhsOrder = Self.statusSortOrder(lhs.element.status)
            let rhsOrder = Self.statusSortOrder(rhs.element.status)
            if lhsOrder != rhsOrder { return lhsOrder < rhsOrder }
            if lhs.element.status == .working {
              let lhsSince = lhs.element.since ?? 0
              let rhsSince = rhs.element.since ?? 0
              if (lhsSince == 0) != (rhsSince == 0) { return lhsSince != 0 }
              if lhsSince != rhsSince { return lhsSince < rhsSince }
            }
            return lhs.offset < rhs.offset
          }
          .map(\.element)
      } else if updated.rows[index].reason == .approval {
        updated.rows[index].reason = nil
      }
      await activity.update(ActivityContent(state: updated, staleDate: activity.content.staleDate))
    }
  }

  private static func statusSortOrder(_ status: AgentStatus) -> Int {
    switch status {
    case .waiting: 0
    case .working: 1
    case .done: 2
    case .idle, .unknown: 3
    }
  }

  private static func makeFailureNotificationRequest(
    title: String, body: String, agent: AgentID
  ) -> UNNotificationRequest {
    let content = UNMutableNotificationContent()
    content.title = title.isEmpty ? "Rekku" : title
    content.body = body
    content.sound = .default
    content.userInfo = [NotificationUserInfoKey.agent: agent.rawValue]
    return UNNotificationRequest(
      identifier: "rekku-action-failed-\(agent.rawValue)",
      content: content,
      trigger: nil)
  }

  private static func sendActionRequest(
    _ urlRequest: URLRequest,
    session: URLSession,
    deadline: ContinuousClock.Instant,
    kind: String
  ) async throws -> (Data, URLResponse) {
    do {
      return try await session.data(for: urlRequest, delegate: noRedirectDelegate)
    } catch let error as URLError
      where (error.code == .networkConnectionLost || error.code == .cannotConnectToHost)
      && !Task.isCancelled && deadline - ContinuousClock.now > .seconds(1)
    {
      logger.notice(
        "Retrying background action after \(error.code.rawValue, privacy: .public) (kind=\(kind, privacy: .public))"
      )
      var retryRequest = urlRequest
      let remainingSeconds = durationSeconds(deadline - ContinuousClock.now)
      retryRequest.timeoutInterval = min(remainingSeconds, maxHTTPTimeout)
      return try await session.data(for: retryRequest, delegate: noRedirectDelegate)
    }
  }

  private static func postFailureNotification(title: String, body: String, agent: AgentID) async {
    let request = makeFailureNotificationRequest(title: title, body: body, agent: agent)
    do {
      try await UNUserNotificationCenter.current().add(request)
    } catch {
      logger.error("Could not schedule fallback notification: \(error.localizedDescription)")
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

@MainActor
private final class BackgroundTaskState {
  var settled = false
  var expired = false
  var failureAddInFlight = false
  var taskID = UIBackgroundTaskIdentifier.invalid
  var workTask: Task<Void, Never>?
  var failureTask: Task<Void, Never>?

  func endBackgroundTaskIfNeeded() {
    guard taskID != .invalid else { return }
    let id = taskID
    taskID = .invalid
    UIApplication.shared.endBackgroundTask(id)
  }
}
