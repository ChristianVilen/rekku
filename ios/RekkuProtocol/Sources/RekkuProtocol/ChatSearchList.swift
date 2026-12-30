/// What the search of the agent list shows: the open chats that the app knows, joined with the answer
/// of the server. Each chat shows one time.
public struct ChatSearchList: Equatable, Sendable {
  public enum Row: Equatable, Identifiable, Sendable {
    /// A chat of the agent list, with its result when the server found it too.
    case agent(Agent, found: SearchResult?)
    case chat(SearchResult)

    public enum ID: Hashable, Sendable {
      case agent(AgentID)
      case chat(PastChatID)
    }

    public var id: ID {
      switch self {
      case .agent(let agent, _): .agent(agent.agent)
      case .chat(let result): .chat(result.chat)
      }
    }
  }

  /// The open chats that match. Empty for an empty search with an answer.
  public let open: [Row]
  /// The archived and the past chats. For an empty search, the latest chats of all kinds.
  public let others: [Row]

  /// `results` is `nil` while the app cannot ask the server.
  public init(query: String, agents: [Agent], results: [SearchResult]?) {
    let words = SearchWords(query)
    var foundByAgent: [AgentID: SearchResult] = [:]
    var rows: [Row] = []
    var seen: Set<Row.ID> = []
    let agentsByID = Dictionary(
      agents.map { ($0.agent, $0) }, uniquingKeysWith: { first, _ in first })
    for result in results ?? [] {
      // The answer can be older than the agent list, so its `state` does not count here.
      let agent = result.agent.flatMap { agentsByID[$0] }
      let row = agent.map { Row.agent($0, found: result) } ?? .chat(result)
      guard seen.insert(row.id).inserted else { continue }
      if let agent { foundByAgent[agent.agent] = result }
      rows.append(row)
    }
    if words.isEmpty, results != nil {
      open = []
      others = rows
      return
    }

    let matching = agents.filter { words.areAll(in: $0.searchedTexts) }
    let matchingIDs = Set(matching.map { Row.ID.agent($0.agent) })
    open =
      matching.map { .agent($0, found: foundByAgent[$0.agent]) }
      + rows.filter { $0.isOpen && !matchingIDs.contains($0.id) }
    others = rows.filter { !$0.isOpen }
  }
}

extension ChatSearchList.Row {
  fileprivate var isOpen: Bool {
    switch self {
    case .agent: true
    case .chat(let result): result.state == .open
    }
  }
}

extension Agent {
  fileprivate var searchedTexts: [String] {
    [title, project, branch ?? worktree].compactMap(\.self)
  }
}
