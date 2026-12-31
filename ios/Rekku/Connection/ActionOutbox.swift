import Foundation
import Observation
import RekkuProtocol
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "actions")

/// Sends the owner's actions, and keeps each one until the server took it.
///
/// Each call of `send` makes one action ID, so a tap is one action even when the message goes out
/// more than one time: Chasm runs an action ID only once. The outbox belongs to the paired Mac and
/// not to a chat screen, so an action goes on after the owner leaves the chat.
@MainActor
@Observable
final class ActionOutbox {
  struct Entry: Identifiable, Equatable {
    fileprivate let identified: IdentifiedAction
    /// `nil` while the app tries to send the action.
    fileprivate(set) var problem: Problem?

    var id: ActionID { identified.id }
    var action: OutgoingAction { identified.action }
  }

  /// An action on its way.
  struct Delivery {
    let id: ActionID
    /// The value is `false` when the action failed.
    let task: Task<Bool, Never>
  }

  enum Problem: Equatable {
    /// The server did not take the action within 60 seconds. It can still have run, if only the
    /// answer got lost.
    case notSent
    /// The server refused the action, for the reason in the message.
    case refused(String)
    /// The prompt did not go out, because a setting that the owner chose before it failed.
    case settingFailed
    case tooLong

    var message: String {
      switch self {
      case .settingFailed:
        "Not sent, because the agent did not get the model, the effort, or the mode that you chose."
      case .tooLong: "Not sent, because the text is longer than 256 KiB. Make it shorter."
      case .notSent: "No answer from the Mac. It may not have arrived."
      case .refused(let message): message
      }
    }
  }

  /// The actions on their way and the ones that failed, oldest first. An action that worked goes
  /// away. A failed one stays until `retry` or `dismiss`, so its text and images are not lost.
  private(set) var entries: [Entry] = []
  /// The last archive that worked, for as long as the app offers to undo it.
  private(set) var undoableArchive: Entry?
  /// The last `newAgent` or `handOver`, until the owner goes to another chat. Only this one can
  /// bring its new chat to the screen from somewhere else.
  @ObservationIgnored var lastStart: ActionID?
  /// Requests that an action closed. The next `chatState` removes them from the chat, and until
  /// then a second tap must not answer them again.
  private var closedRequests: Set<ClosedRequest> = []

  /// A request ID is unique only inside one agent.
  private struct ClosedRequest: Hashable {
    let agent: AgentID
    let request: RequestID
  }

  @ObservationIgnored private let connection: ServerConnection
  /// The value is `false` when the action failed.
  @ObservationIgnored private var tasks: [ActionID: Task<Bool, Never>] = [:]
  /// The last action of each agent that `keepsOrder`.
  @ObservationIgnored private var lastInOrder: [AgentID: ActionID] = [:]
  /// The last change of each setup that did not fail.
  @ObservationIgnored private var lastChanges: [SetupID: SetupOperation] = [:]
  /// The agents that the server named in its answers to `openPastChat` and `handOver`.
  @ObservationIgnored private var openedAgents: [ActionID: AgentID] = [:]

  /// The protocol allows no new try after this time.
  private static let lifetime: Duration = .seconds(60)

  init(connection: ServerConnection) {
    self.connection = connection
  }

  // MARK: - Send

  /// The value of the task is `false` when the action failed.
  @discardableResult
  func send(_ content: ActionContent, to agent: AgentID) -> Task<Bool, Never> {
    send(.agent(agent, content)).task
  }

  /// A prompt fails too when a setting of its agent that is still on its way fails.
  @discardableResult
  func send(_ action: OutgoingAction) -> Delivery {
    let settings = settingsOnTheirWay(before: action)
    let entry = Entry(identified: IdentifiedAction(action: action))
    removeFailures(replacedBy: entry)
    entries.append(entry)
    // The server has no such limit for the reason of **Deny** and for an own answer, but it closes
    // the socket after a message of more than 1 MiB.
    if action.ownContent?.isTooLong == true {
      fail(entry, with: .tooLong)
      return Delivery(id: entry.id, task: Task { false })
    }

    // These actions of one agent wait for each other. Otherwise a retry could put the second one
    // before the first.
    var previous: Task<Bool, Never>?
    if case .agent(let agent, let content) = action, content.keepsOrder {
      previous = lastInOrder[agent].flatMap { tasks[$0] }
      lastInOrder[agent] = entry.id
    }
    let deadline = ContinuousClock.now + Self.lifetime
    let task = Task { [weak self] in
      _ = await previous?.value
      for setting in settings {
        guard await setting.value else {
          self?.fail(entry, with: .settingFailed)
          return false
        }
      }
      return await self?.deliver(entry, until: deadline) ?? false
    }
    tasks[entry.id] = task
    return Delivery(id: entry.id, task: task)
  }

  private func settingsOnTheirWay(before action: OutgoingAction) -> [Task<Bool, Never>] {
    guard case .agent(let agent, .prompt) = action else { return [] }
    return entries.compactMap { entry in
      guard entry.problem == nil, entry.action.agent == agent,
        entry.action.content?.isSetting == true
      else { return nil }
      return tasks[entry.id]
    }
  }

  private func removeFailures(replacedBy entry: Entry) {
    entries.removeAll { $0.problem != nil && entry.action.replacesFailure(of: $0.action) }
  }

  /// Sends an action of the agent list. Does nothing while the same action is on its way.
  func sendOnce(_ content: ActionContent, to agent: AgentID) {
    guard !isSending(content, to: agent) else { return }
    send(content, to: agent)
  }

  /// Marks an automation run as seen. Returns the in-flight delivery task when the same action is
  /// already on its way, or starts a new one. The task value is `false` when the action fails.
  @discardableResult
  func markAutomationSeen(_ run: AutomationRunID) -> Task<Bool, Never>? {
    let action = OutgoingAction.markAutomationSeen(run: run)
    if let existing = entries.first(where: { $0.problem == nil && $0.action == action }) {
      return tasks[existing.id]
    }
    return send(action).task
  }

  /// Changes a setup. Does nothing while another change of it is on its way.
  func change(_ setup: Setup, _ operation: SetupOperation) {
    guard !isChanging(setup.setup) else { return }
    lastChanges[setup.setup] = operation
    send(.setup(SetupAction(operation, setup)))
  }

  /// `true` after the owner stopped or removed `setup` on this device.
  func hasEnded(_ setup: SetupID) -> Bool {
    lastChanges[setup] == .stop || lastChanges[setup] == .dismiss
  }

  /// Brings back the agent of `undoableArchive`.
  func undoArchive() {
    guard let archive = undoableArchive,
      case .agent(let agent, .archive(let title)) = archive.action
    else { return }
    undoableArchive = nil
    sendOnce(.unarchive(archive: archive.id, title: title), to: agent)
  }

  /// Ends the time in which the owner can undo the archive `id`.
  func forgetArchive(_ id: ActionID) {
    if undoableArchive?.id == id { undoableArchive = nil }
  }

  /// Sends the content of a failed action again, as a new action. Not for an action that closes a
  /// request: `ChatModel` must check first that no other answer is on its way.
  func retry(_ id: ActionID) {
    guard let entry = entries.first(where: { $0.id == id }), entry.problem != nil else { return }
    remove(id)
    send(entry.action)
  }

  /// Forgets a failed action.
  func dismiss(_ id: ActionID) {
    guard entries.contains(where: { $0.id == id && $0.problem != nil }) else { return }
    remove(id)
  }

  /// Stops all actions, because the app does not use this Mac any more.
  func cancelAll() {
    for task in tasks.values { task.cancel() }
    tasks.removeAll()
    entries.removeAll()
    undoableArchive = nil
  }

  /// `true` while the app still tries to send an action.
  var isSendingAny: Bool { entries.contains { $0.problem == nil } }

  // MARK: - State for the UI

  /// The actions of the agent list that failed.
  var listFailures: [Entry] {
    entries.filter { $0.action.isListAction && $0.problem != nil }
  }

  /// The agent that the server gave as the answer to the `openPastChat` or `handOver` action `id`.
  func openedAgent(by id: ActionID) -> AgentID? { openedAgents[id] }

  /// The action that did not open `chat`.
  func failure(of chat: PastChatID) -> Entry? {
    entries.last { $0.problem != nil && $0.action.pastChat == chat }
  }

  /// The change of `setup` that failed.
  func failure(of setup: SetupID) -> Entry? {
    entries.last {
      guard case .setup(let action) = $0.action else { return false }
      return $0.problem != nil && action.setup == setup
    }
  }

  /// `true` while a change of `setup` is on its way. Turn off its buttons.
  func isChanging(_ setup: SetupID) -> Bool {
    entries.contains {
      guard case .setup(let action) = $0.action else { return false }
      return $0.problem == nil && action.setup == setup
    }
  }

  /// The actions of `agent` that failed, for a "not sent" card in its chat. Those of the agent list
  /// are in `listFailures`, because on iPad the list and the chat are on the screen together.
  func failures(of agent: AgentID) -> [Entry] {
    entries.filter {
      $0.action.agent == agent && $0.problem != nil && !$0.action.isListAction
    }
  }

  /// `true` from the tap until the action failed. Turn off the buttons of the request.
  func isClosing(_ request: RequestID, of agent: AgentID) -> Bool {
    closedRequests.contains(ClosedRequest(agent: agent, request: request))
      || entries.contains {
        $0.problem == nil && $0.action.agent == agent && $0.action.content?.request == request
      }
  }

  /// `true` from the tap on **Archive** until the owner cannot undo it any more, or until it failed.
  func isArchiving(_ agent: AgentID) -> Bool {
    undoableArchive?.action.agent == agent
      || entries.contains {
        guard case .agent(agent, .archive) = $0.action else { return false }
        return $0.problem == nil
      }
  }

  /// `true` while an action with this content is on its way, for example an interrupt.
  func isSending(_ content: ActionContent, to agent: AgentID) -> Bool {
    entries.contains { $0.problem == nil && $0.action == .agent(agent, content) }
  }

  // MARK: - Delivery

  private func deliver(_ entry: Entry, until deadline: ContinuousClock.Instant) async -> Bool {
    while !Task.isCancelled {
      guard ContinuousClock.now < deadline else {
        fail(entry, with: .notSent)
        return false
      }
      guard connection.isReady else {
        await waitForConnection(until: deadline)
        continue
      }
      switch await attempt(entry) {
      case .done:
        succeed(entry)
        return true
      case .tryAgain:
        // Without a connection, the next round waits for one.
        try? await Task.sleep(for: connection.isReady ? .seconds(1) : .milliseconds(100))
      case .outdated(let message) where entry.action.content?.failsWhenOutdated != true:
        drop(entry, message: message)
        return true
      case .outdated(let message), .failed(let message):
        fail(entry, with: .refused(message))
        return false
      }
    }
    return false
  }

  private func attempt(_ entry: Entry) async -> ActionOutcome {
    do {
      let answer = try await connection.send(entry.identified).value
      if let agent = answer.agent { openedAgents[entry.id] = agent }
      return .done
    } catch {
      // The socket can be dead. The probe replaces a dead one.
      if case RequestFailure.timedOut = error { connection.verifyAlive() }
      return ActionOutcome(of: error)
    }
  }

  private func waitForConnection(until deadline: ContinuousClock.Instant) async {
    let connection = connection
    await withTaskGroup { group in
      group.addTask {
        for await isReady in Observations({ @MainActor in connection.isReady }) where isReady {
          return
        }
      }
      group.addTask { try? await Task.sleep(until: deadline) }
      await group.next()
      group.cancelAll()
    }
  }

  private func succeed(_ entry: Entry) {
    guard !Task.isCancelled else { return }
    markClosed(by: entry)
    remove(entry.id)
    if case .agent(_, .archive) = entry.action { undoableArchive = entry }
    // There is nothing to undo any more.
    if case .openPastChat(let open) = entry.action, case .restore(let agent) = open.operation,
      undoableArchive?.action.agent == agent
    {
      undoableArchive = nil
    }
  }

  /// The request, the turn, the queued prompt, the task, or the attempt of a setup is not open any
  /// more.
  private func drop(_ entry: Entry, message: String) {
    // The card of the setup shows the new attempt.
    if case .setup = entry.action {
      succeed(entry)
      return
    }
    // A prompt, a reason, or an own answer must not disappear. An action of the list did not do what
    // the owner sees in the list, for example a snooze until a time that is over.
    if entry.action.ownContent != nil || entry.action.isListAction {
      markClosed(by: entry)
      fail(entry, with: .refused(message))
      return
    }
    succeed(entry)
  }

  private func markClosed(by entry: Entry) {
    guard case .agent(let agent, let content) = entry.action, let request = content.request
    else { return }
    closedRequests.insert(ClosedRequest(agent: agent, request: request))
  }

  private func fail(_ entry: Entry, with problem: Problem) {
    guard !Task.isCancelled else { return }
    logger.error("An action failed: \(problem.message, privacy: .public)")
    if case .agent(_, .markSeen) = entry.action {
      remove(entry.id)
      return
    }
    if case .markAutomationSeen = entry.action {
      remove(entry.id)
      return
    }
    // The owner chose another value in the meantime.
    if entry.action.content?.isSetting == true,
      entries.contains(where: {
        $0.problem == nil && $0.id != entry.id && $0.action.replacesFailure(of: entry.action)
      })
    {
      remove(entry.id)
      return
    }
    if case .setup(let action) = entry.action { lastChanges[action.setup] = nil }
    tasks[entry.id] = nil
    guard let index = entries.firstIndex(where: { $0.id == entry.id }) else { return }
    entries[index].problem = problem
  }

  private func remove(_ id: ActionID) {
    tasks[id] = nil
    entries.removeAll { $0.id == id }
  }
}
