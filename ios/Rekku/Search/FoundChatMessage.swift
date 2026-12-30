import Foundation
import RekkuProtocol

/// The message of a search result in an open chat. Each tap on a result makes a new one, so that the
/// chat goes there again.
struct FoundChatMessage: Identifiable, Equatable {
  let id = UUID()
  let agent: AgentID
  let chat: PastChatID
  let message: Int
  let find: [String]?

  /// `nil` when the search found the chat but no message that the server knows.
  init?(_ result: SearchResult, in agent: AgentID) {
    guard let snippet = result.snippet, let message = snippet.message else { return nil }
    self.agent = agent
    chat = result.chat
    self.message = message
    find = snippet.find
  }
}

/// A past chat on the screen. Each tap on a result makes a new one.
struct OpenPastChat: Identifiable, Hashable {
  let id = UUID()
  let result: SearchResult

  static func == (lhs: OpenPastChat, rhs: OpenPastChat) -> Bool { lhs.id == rhs.id }

  func hash(into hasher: inout Hasher) { hasher.combine(id) }
}
