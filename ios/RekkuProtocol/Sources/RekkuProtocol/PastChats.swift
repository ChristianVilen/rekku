import Foundation

/// Search the past chats of all profiles.
public struct Search: Codable, Equatable, Sendable {
  public var id: Int
  /// Empty for the latest chats.
  public var query: String

  public init(id: Int, query: String) {
    self.id = id
    self.query = query
  }
}

/// The part of a text from the UTF-8 byte `start` to before the UTF-8 byte `end`. The JSON is
/// `[start, end]`.
public struct TextMatch: Codable, Hashable, Sendable {
  public var start: Int
  public var end: Int

  public init(start: Int, end: Int) {
    self.start = start
    self.end = end
  }

  public init(from decoder: any Decoder) throws {
    var container = try decoder.unkeyedContainer()
    start = try container.decode(Int.self)
    end = try container.decode(Int.self)
  }

  public func encode(to encoder: any Encoder) throws {
    var container = encoder.unkeyedContainer()
    try container.encode(start)
    try container.encode(end)
  }
}

/// The best message of a found chat.
public struct SearchSnippet: Codable, Equatable, Sendable {
  public var text: String
  /// Where `text` has the words of the search.
  public var matches: [TextMatch]?
  public var by: SnippetAuthor
  /// The `pos` of the message in `History`. `nil` when Chasm does not know the message.
  public var message: Int?
  /// Goes back in `FindMessage`.
  public var find: [String]?

  public init(
    text: String, matches: [TextMatch]? = nil, by: SnippetAuthor, message: Int? = nil,
    find: [String]? = nil
  ) {
    self.text = text
    self.matches = matches
    self.by = by
    self.message = message
    self.find = find
  }
}

/// One chat that a search found.
public struct SearchResult: Codable, Equatable, Identifiable, Sendable {
  public var chat: PastChatID
  public var kind: AgentKind
  /// It can be empty.
  public var title: String
  /// Where `title` has the words of the search.
  public var titleMatches: [TextMatch]?
  /// Unix seconds of the last message.
  public var at: Int
  /// The project and the branch, or a path. Ready to show.
  public var place: String?
  public var profile: Profile?
  public var state: PastChatState
  /// The agent of an `open` or `archived` chat.
  public var agent: AgentID?
  /// `true` when `continueChat` works for this `past` chat.
  @OmittedWhenFalse public var canContinue: Bool
  public var snippet: SearchSnippet?

  public var id: PastChatID { chat }

  public init(
    chat: PastChatID, kind: AgentKind, title: String, titleMatches: [TextMatch]? = nil, at: Int,
    place: String? = nil, profile: Profile? = nil, state: PastChatState, agent: AgentID? = nil,
    canContinue: Bool = false, snippet: SearchSnippet? = nil
  ) {
    self.chat = chat
    self.kind = kind
    self.title = title
    self.titleMatches = titleMatches
    self.at = at
    self.place = place
    self.profile = profile
    self.state = state
    self.agent = agent
    self.canContinue = canContinue
    self.snippet = snippet
  }

  public var atDate: Date { Date(timeIntervalSince1970: TimeInterval(at)) }
}

/// The answer to `search`. The best result is first, or the latest one for an empty query.
public struct SearchResults: Codable, Equatable, Sendable {
  public var re: Int
  public var results: [SearchResult]
  /// `true` while Chasm still reads old chats. The same search can find more later.
  @OmittedWhenFalse public var indexing: Bool

  public init(re: Int, results: [SearchResult], indexing: Bool = false) {
    self.re = re
    self.results = results
    self.indexing = indexing
  }
}

/// Ask for messages of a past chat.
public struct LoadHistory: Codable, Equatable, Sendable {
  public var id: Int
  public var chat: PastChatID
  /// Only messages before this `pos`. `nil` for the newest messages.
  public var before: Int?
  /// The `pos` that the messages must reach. The server can stop before it. Then ask again.
  public var until: Int?

  public init(id: Int, chat: PastChatID, before: Int? = nil, until: Int? = nil) {
    self.id = id
    self.chat = chat
    self.before = before
    self.until = until
  }
}

/// The answer to `loadHistory`, oldest first. The items have no `detail`.
public struct History: Codable, Equatable, Sendable {
  public var re: Int
  /// The `id` of an item is its `pos` as text.
  public var items: [ChatItem]
  /// `true` when the chat has messages before these.
  public var older: Bool

  public init(re: Int, items: [ChatItem], older: Bool) {
    self.re = re
    self.items = items
    self.older = older
  }
}

/// Ask for the list of the owner's prompts in a chat.
public struct LoadPrompts: Codable, Equatable, Sendable {
  public var id: Int
  public var agent: AgentID
  /// Only prompts before this `pos`. `nil` for the newest prompts.
  public var before: Int?

  public init(id: Int, agent: AgentID, before: Int? = nil) {
    self.id = id
    self.agent = agent
    self.before = before
  }
}

/// A prompt that is in a chat.
public struct SentPrompt: Codable, Equatable, Identifiable, Sendable {
  /// The chat item of the prompt.
  public var item: ItemID
  /// The `pos` of the chat item.
  public var pos: Int
  /// Unix seconds.
  public var at: Int
  /// The start of the text. It can be empty when the prompt has images.
  public var text: String
  public var images: [ChatImage]?

  public var id: ItemID { item }

  public init(item: ItemID, pos: Int, at: Int, text: String, images: [ChatImage]? = nil) {
    self.item = item
    self.pos = pos
    self.at = at
    self.text = text
    self.images = images
  }

  public var atDate: Date { Date(timeIntervalSince1970: TimeInterval(at)) }
}

/// The answer to `loadPrompts`, oldest first.
public struct PromptList: Codable, Equatable, Sendable {
  public var re: Int
  public var prompts: [SentPrompt]
  /// `true` when the chat has prompts before these.
  public var older: Bool

  public init(re: Int, prompts: [SentPrompt], older: Bool) {
    self.re = re
    self.prompts = prompts
    self.older = older
  }
}

/// Ask for the chat item of a message that a search found.
public struct FindMessage: Codable, Equatable, Sendable {
  public var id: Int
  /// The `agent` of the search result.
  public var agent: AgentID
  /// The `chat` of the search result.
  public var chat: PastChatID
  /// The `message` of the snippet.
  public var message: Int
  /// The `find` of the snippet.
  public var find: [String]?

  public init(
    id: Int, agent: AgentID, chat: PastChatID, message: Int, find: [String]? = nil
  ) {
    self.id = id
    self.agent = agent
    self.chat = chat
    self.message = message
    self.find = find
  }
}

/// The answer to `findMessage`.
public struct FoundMessage: Codable, Equatable, Sendable {
  public var re: Int
  public var item: ItemID
  public var pos: Int

  public init(re: Int, item: ItemID, pos: Int) {
    self.re = re
    self.item = item
    self.pos = pos
  }
}

/// Bring an archived agent back to the list.
public struct RestoreChat: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID

  public init(id: Int, action: ActionID, agent: AgentID) {
    self.id = id
    self.action = action
    self.agent = agent
  }
}

/// Open a past chat as a new agent, in the folder where it ran. The `agent` of the
/// `Acknowledgement` is the new agent, or the one that already has the chat.
public struct ContinueChat: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var chat: PastChatID

  public init(id: Int, action: ActionID, chat: PastChatID) {
    self.id = id
    self.action = action
    self.chat = chat
  }
}
