import Foundation
import Observation
import RekkuProtocol

/// Continues the conversation of an agent in a new agent of the other kind, and does what follows
/// when the new agent is in the list: it writes the first prompt into the box of the new chat, asks
/// the screen to open that chat, and archives the old agent, but only if a usage limit stopped it. It
/// belongs to the paired Mac and not to a view, because the old chat can close before the end.
@MainActor
@Observable
final class HandOverModel {
  struct HandOver: Identifiable, Equatable {
    enum Stage {
      case onItsWay
      /// Chasm took the handover, but the new agent did not appear in time. The agent list says so.
      case late
      /// The owner dismissed the card of a late handover, or the Mac did not answer. The new agent
      /// can still appear.
      case hidden
    }

    let id: ActionID
    let source: AgentID
    let title: String
    let target: AgentKind
    let archivesSource: Bool
    fileprivate(set) var stage = Stage.onItsWay
  }

  struct NewChat: Equatable {
    let handOver: ActionID
    let agent: AgentID
    let source: AgentID
  }

  /// The handovers from the tap until the new agent is in the list, oldest first.
  private(set) var handOvers: [HandOver] = []
  /// The new agents whose chats must open. The screen opens them and then resets this.
  var chatsToOpen: [NewChat] = []

  @ObservationIgnored private let connection: ServerConnection
  @ObservationIgnored private let outbox: ActionOutbox
  @ObservationIgnored private let drafts: DraftStore
  @ObservationIgnored private var tasks: [ActionID: Task<Void, Never>] = [:]

  /// The new agent does nothing until its first prompt.
  private static let firstPrompt = "Continue where you left off."
  /// The seconds with a connection after which a handover is late.
  private static let longestWait = 20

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

  func isHandingOver(_ agent: AgentID) -> Bool {
    handOvers.contains { $0.source == agent && $0.stage != .hidden }
  }

  /// Why the owner cannot hand `agent` over now. Only an open chat knows all prompts in `queued`, so
  /// the server can still refuse it.
  func blocker(for agent: Agent, queued: [QueuedPrompt] = []) -> String? {
    if isHandingOver(agent.agent) { return String(localized: "It is on its way") }
    if let blocker = agent.archiveBlocker { return blocker }
    let hasWaitingPrompt =
      agent.stuckPrompts ?? 0 > 0
      || queued.contains { $0.state == .queued || $0.state == .sending }
    return hasWaitingPrompt ? String(localized: "A prompt still waits in the queue") : nil
  }

  func canHandOver(_ agent: Agent, queued: [QueuedPrompt] = []) -> Bool {
    connection.isReady && blocker(for: agent, queued: queued) == nil
      && !outbox.isArchiving(agent.agent)
  }

  // MARK: - Hand over

  func handOver(_ agent: Agent, from place: ActionContent.HandOverPlace) {
    guard canHandOver(agent), let target = target(for: agent) else { return }
    let delivery = outbox.send(.agent(agent.agent, .handOver(to: target, place: place)))
    let handOver = HandOver(
      id: delivery.id, source: agent.agent, title: agent.chatTitle, target: target,
      archivesSource: Self.isStillLimited(agent))
    handOvers.append(handOver)
    outbox.lastStart = handOver.id
    tasks[handOver.id] = Task {
      if let agent = await newAgent(after: delivery) { finish(handOver, with: agent) }
      handOvers.removeAll { $0.id == handOver.id }
      tasks[handOver.id] = nil
    }
  }

  /// Hides the card of a late handover.
  func hide(_ id: ActionID) {
    setStage(.hidden, of: id)
  }

  /// Stops all handovers, because the app does not use this Mac any more.
  func cancelAll() {
    for task in tasks.values { task.cancel() }
  }

  /// `false` after the reset of the limit, except when Chasm then continues the agent by itself.
  private static func isStillLimited(_ agent: Agent) -> Bool {
    guard agent.isAtUsageLimit else { return false }
    guard let resetsAt = agent.usageLimit?.resetsAtDate, resetsAt <= .now else { return true }
    return agent.usageLimit?.continues == true
  }

  /// Returns `nil` when the handover failed.
  private func newAgent(after delivery: ActionOutbox.Delivery) async -> Agent? {
    if await !delivery.task.value {
      // Without an answer, the handover can still have run. The card of the failure stays until the
      // new agent is there.
      let failure = outbox.entries.first { $0.id == delivery.id }
      guard failure?.problem == .notSent else { return nil }
      setStage(.hidden, of: delivery.id)
    }
    async let _ = becomeLate(delivery.id)
    return await connection.waitForAgent(
      outbox.openedAgent(by: delivery.id), startedBy: delivery.id)
  }

  private func becomeLate(_ id: ActionID) async {
    var secondsLeft = Self.longestWait
    while secondsLeft > 0 {
      guard (try? await Task.sleep(for: .seconds(1))) != nil else { return }
      if connection.isReady { secondsLeft -= 1 }
    }
    if handOvers.contains(where: { $0.id == id && $0.stage == .onItsWay }) {
      setStage(.late, of: id)
    }
  }

  private func setStage(_ stage: HandOver.Stage, of id: ActionID) {
    guard let index = handOvers.firstIndex(where: { $0.id == id }) else { return }
    handOvers[index].stage = stage
  }

  private func finish(_ handOver: HandOver, with agent: Agent) {
    outbox.dismiss(handOver.id)
    let box = drafts.composer(for: agent.agent).draft.box
    if agent.status == .idle, agent.draftPreview == nil, !box.hasText, !box.hasAttachments {
      box.typed = Self.firstPrompt
      if handOver.archivesSource {
        box.addCopy(of: drafts.composer(for: handOver.source).draft.box)
      }
    }
    chatsToOpen.append(
      NewChat(handOver: handOver.id, agent: agent.agent, source: handOver.source))
    // Chasm can continue an agent by itself after its limit resets, but never an archived one.
    // Without the archive, two agents could change the same files.
    if handOver.archivesSource, let source = connection.agent(for: handOver.source),
      !outbox.isArchiving(source.agent)
    {
      outbox.send(.archive(title: source.chatTitle), to: source.agent)
    }
  }
}
