import Foundation
import Observation
import RekkuProtocol

/// An archived chat or a chat of the history, to read. Only in memory. `openAsAgent` makes it a live
/// chat again.
@MainActor
@Observable
final class PastChatModel {
  private(set) var result: SearchResult
  let transcript = TranscriptModel()
  /// `true` after the first messages arrived.
  private(set) var hasLoaded = false
  /// Why the first messages did not load.
  private(set) var problem: String?
  /// `true` from the tap on **Restore** or **Continue** until the agent is there, or until it failed.
  private(set) var isOpening = false
  /// `true` when Chasm took the action, but the agent did not appear in time.
  private(set) var didNotAppear = false
  /// The live agent of the chat. The screen goes to it.
  private(set) var openedAgent: AgentID?
  /// Here for the same reason as in `ChatModel`.
  var openImage: ChatImage?

  @ObservationIgnored private let connection: ServerConnection
  @ObservationIgnored private let actions: ActionOutbox
  @ObservationIgnored private var isLoading = false

  /// The server can say `ok` before the agent is in the list, and then its chat does not open yet.
  private static let longestWait: Duration = .seconds(20)

  init(result: SearchResult, connection: ServerConnection, actions: ActionOutbox) {
    self.result = result
    self.connection = connection
    self.actions = actions
    transcript.onLoad = { [weak self] in self?.loadOlder(until: $0.until) }
  }

  // MARK: - Messages

  /// Loads the newest messages, and goes to the message that the search found.
  func load() async {
    guard !hasLoaded, !isLoading else { return }
    isLoading = true
    defer { isLoading = false }
    problem = nil
    do {
      let history = try await connection.loadHistory(
        of: result.chat, before: nil, until: result.snippet?.message)
      transcript.receive(history.items, older: history.older)
      hasLoaded = true
      goToFoundMessage()
    } catch {
      problem = error.localizedDescription
    }
  }

  /// Another search can find another message of the same chat.
  func show(_ result: SearchResult) {
    self.result = result
    if hasLoaded { goToFoundMessage() }
  }

  private func goToFoundMessage() {
    guard let position = result.snippet?.message else { return }
    transcript.jump(
      to: TranscriptSync.Place(id: ItemID(rawValue: String(position)), pos: position))
  }

  private func loadOlder(until position: Int?) {
    Task {
      do {
        let history = try await connection.loadHistory(
          of: result.chat, before: transcript.oldestPosition, until: position)
        transcript.receiveOlder(history.items, older: history.older)
      } catch {
        transcript.loadDidFail()
      }
    }
  }

  // MARK: - A live chat again

  /// How the chat becomes live again. `nil` when that is not possible.
  var operation: PastChatAction.Operation? {
    switch result.state {
    case .open, .archived: result.agent.map { .restore($0) }
    case .past, .unknown: result.canContinue ? .continueChat : nil
    }
  }

  /// `false` without a connection to the server and to Chasm.
  var canAct: Bool { connection.isReady }

  var failure: ActionOutbox.Entry? { actions.failure(of: result.chat) }

  func openAsAgent() {
    guard !isOpening, let operation else { return }
    isOpening = true
    didNotAppear = false
    let delivery = actions.send(
      .openPastChat(
        PastChatAction(chat: result.chat, title: result.shownTitle, operation: operation)))
    // Without the screen, nobody waits for the agent. The action itself still goes on.
    Task { [weak self] in
      let worked = await delivery.task.value
      guard let self else { return }
      let agent = worked ? await agent(of: delivery.id, after: operation) : nil
      isOpening = false
      openedAgent = agent
      didNotAppear = worked && agent == nil
    }
  }

  func dismissFailure() {
    if let failure { actions.dismiss(failure.id) }
  }

  private func agent(
    of action: ActionID, after operation: PastChatAction.Operation
  ) async -> AgentID? {
    let known: AgentID? =
      if case .restore(let agent) = operation { agent } else { actions.openedAgent(by: action) }
    let connection = connection
    return await withTaskGroup { group in
      group.addTask { await connection.waitForAgent(known, startedBy: action)?.agent }
      group.addTask {
        try? await Task.sleep(for: Self.longestWait)
        return nil
      }
      defer { group.cancelAll() }
      return await group.next() ?? nil
    }
  }
}
