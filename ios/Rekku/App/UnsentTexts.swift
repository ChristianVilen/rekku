import Foundation
import Observation
import RekkuProtocol

/// The text that the owner wrote in a notification: a reply, an own answer, or the reason of a
/// **Deny**. It is on disk from the start of its action until the Mac took it, because iOS can end
/// the app in the background at any time. After a failure, the open chat of the agent takes it into
/// its draft.
@MainActor
@Observable
final class UnsentTexts {
  enum Backing {
    case persistent(UserDefaults)
    case memory
  }

  struct Item: Codable, Equatable, Identifiable {
    let id: ActionID
    let agent: AgentID
    let text: String
  }

  private var items: [Item] = [] {
    didSet {
      guard case .persistent(let defaults) = backing else { return }
      defaults.set(try? JSONEncoder().encode(items), forKey: Self.defaultsKey)
    }
  }
  /// Not on disk: when the app starts, no action of an earlier process is on its way.
  private var sending: Set<ActionID> = []

  @ObservationIgnored private let backing: Backing

  private static let defaultsKey = "rekku.unsentTexts"

  init(backing: Backing) {
    self.backing = backing
    if case .persistent(let defaults) = backing,
      let data = defaults.data(forKey: Self.defaultsKey)
    {
      items = (try? JSONDecoder().decode([Item].self, from: data)) ?? []
    }
  }

  func willSend(_ text: String, with action: ActionID, to agent: AgentID) {
    sending.insert(action)
    items.append(Item(id: action, agent: agent, text: text))
  }

  /// With `worked`, forgets the text. Else the text waits for the draft of its agent.
  func didEnd(_ action: ActionID, worked: Bool) {
    if worked { remove(action) }
    sending.remove(action)
  }

  /// The texts whose action failed, oldest first.
  func failed(for agents: [AgentID]) -> [Item] {
    items.filter { agents.contains($0.agent) && !sending.contains($0.id) }
  }

  func remove(_ action: ActionID) {
    guard items.contains(where: { $0.id == action }) else { return }
    items.removeAll { $0.id == action }
  }

  func removeAll() {
    items = []
  }
}
