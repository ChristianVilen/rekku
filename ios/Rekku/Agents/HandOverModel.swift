import Foundation
import Observation
import RekkuProtocol

/// Continues the conversation of an agent in a new agent of the other kind, and does what follows:
/// it writes the first prompt into the box of the new chat, opens that chat, and archives the old
/// one. It belongs to the paired Mac and not to a view, because the old chat can close before the
/// end.
@MainActor
@Observable
final class HandOverModel {
  struct HandOver: Identifiable, Equatable {
    let id: ActionID
    /// The old agent.
    let source: AgentID
    let title: String
    let target: AgentKind
    let archivesSource: Bool
    /// `false` after the owner went on with something else.
    fileprivate(set) var opensChat = true
    /// `true` when Chasm took the handover, but the new agent did not appear in time. The agent list
    /// then says so. When the agent appears after all, its box still gets the prompt.
    fileprivate(set) var isLate = false
    /// The new agent, while its chat opens.
    fileprivate var opening: AgentID?
  }

  struct NewChat: Equatable {
    let agent: AgentID
    let source: AgentID
  }

  /// The handovers from the tap until the new chat is open, oldest first.
  private(set) var handOvers: [HandOver] = []
  /// A new agent whose chat must open. The screen opens it and then resets this.
  var chatToOpen: NewChat?

  @ObservationIgnored private let connection: ServerConnection
  @ObservationIgnored private let outbox: ActionOutbox
  @ObservationIgnored private let drafts: DraftStore
  /// The time with a connection in which the new agent can still appear.
  @ObservationIgnored private var timeLeft: [ActionID: Duration] = [:]

  /// The new agent does nothing until its first prompt.
  private static let firstPrompt = "Continue where you left off."
  private static let longestWait: Duration = .seconds(20)
  private static let timeBetweenLooks: Duration = .milliseconds(200)
  private static let longestOpening: Duration = .seconds(2)

  init(connection: ServerConnection, outbox: ActionOutbox, drafts: DraftStore) {
    self.connection = connection
    self.outbox = outbox
    self.drafts = drafts
  }

  // MARK: - State for the UI

  /// The kind that can take over from `agent`. `nil` when no kind can: hide the button.
  func target(for agent: Agent) -> AgentKind? {
    guard connection.hasHandOver else { return nil }
    return switch agent.kind {
    case .claude: .agy
    case .agy: .claude
    case .unknown: nil
    }
  }

  func usage(of kind: AgentKind) -> PlanUsage? { connection.usage(of: kind) }

  /// `true` from the tap until the new chat is open, or until the handover failed.
  func isHandingOver(_ agent: AgentID) -> Bool {
    handOvers.contains { $0.source == agent }
  }

  /// Why the owner cannot hand `agent` over now. The server can still refuse it for another reason.
  func blocker(for agent: Agent) -> String? {
    isHandingOver(agent.agent) ? String(localized: "It is on its way") : agent.archiveBlocker
  }

  func canHandOver(_ agent: Agent) -> Bool {
    connection.isReady && blocker(for: agent) == nil && !outbox.isArchiving(agent.agent)
  }

  // MARK: - Hand over

  func handOver(_ agent: Agent, from place: ActionContent.HandOverPlace) {
    guard canHandOver(agent), let target = target(for: agent) else { return }
    ownerWentOn(to: agent.agent)
    let delivery = outbox.send(.agent(agent.agent, .handOver(to: target, place: place)))
    let id = delivery.id
    handOvers.append(
      HandOver(
        id: id, source: agent.agent, title: agent.chatTitle, target: target,
        archivesSource: agent.isAtUsageLimit))
    timeLeft[id] = Self.longestWait
    Task { [weak self] in
      guard await delivery.task.value else {
        self?.forget(id)
        return
      }
      while self?.lookForAgent(of: id) == false {
        try? await Task.sleep(for: Self.timeBetweenLooks)
      }
      // The new chat can stay closed, for example without a screen.
      try? await Task.sleep(for: Self.longestOpening)
      self?.finish(id)
    }
  }

  /// The archive must wait for this. The server tells the end of the open chat without its name, so
  /// the end of the old chat could close the new one.
  func chatDidOpen(_ agent: AgentID) {
    if let handOver = handOvers.first(where: { $0.opening == agent }) { finish(handOver.id) }
  }

  /// The owner opened a chat, so no earlier handover opens its chat. `agent` is `nil` for a past
  /// chat. A handover from the opened chat still opens the new one.
  func ownerWentOn(to agent: AgentID?) {
    for index in handOvers.indices where handOvers[index].source != agent {
      handOvers[index].opensChat = false
    }
  }

  func forget(_ id: ActionID) {
    handOvers.removeAll { $0.id == id }
    timeLeft[id] = nil
  }

  /// Returns `true` when there is nothing more to look for.
  private func lookForAgent(of id: ActionID) -> Bool {
    guard let index = handOvers.firstIndex(where: { $0.id == id }) else { return true }
    let handOver = handOvers[index]
    let agent =
      if let known = outbox.openedAgent(by: id) {
        connection.agent(for: known)
      } else {
        connection.agent(startedBy: id)
      }
    if let agent {
      writeFirstPrompt(for: agent)
      if handOver.isLate {
        forget(id)
      } else if handOver.opensChat {
        handOvers[index].opening = agent.agent
        chatToOpen = NewChat(agent: agent.agent, source: handOver.source)
      } else {
        finish(id)
      }
      return true
    }
    guard !handOver.isLate, connection.isReady else { return false }
    let left = timeLeft[id, default: .zero] - Self.timeBetweenLooks
    timeLeft[id] = left
    if left <= .zero {
      handOvers[index].isLate = true
      archiveSource(of: handOver)
    }
    return false
  }

  private func writeFirstPrompt(for agent: Agent) {
    let box = drafts.composer(for: agent.agent).draft.box
    guard agent.draftPreview == nil, !box.hasText else { return }
    box.restore(PromptContent(text: Self.firstPrompt))
  }

  private func finish(_ id: ActionID) {
    guard let handOver = handOvers.first(where: { $0.id == id }) else { return }
    forget(id)
    archiveSource(of: handOver)
  }

  /// Chasm continues an agent by itself when its limit resets. Without the archive, two agents would
  /// then change the same files.
  private func archiveSource(of handOver: HandOver) {
    guard handOver.archivesSource else { return }
    outbox.sendOnce(.archive(title: handOver.title), to: handOver.source)
  }
}
