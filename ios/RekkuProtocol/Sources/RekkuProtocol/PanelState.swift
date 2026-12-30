import Foundation

/// The content of the Live Activity panel. The server sends it to APNs as the `content-state`
/// of an ActivityKit push. It is not a WebSocket message.
public struct PanelState: Codable, Hashable, Sendable {
  public var waiting: Int
  public var working: Int
  public var done: Int
  /// At most 3 rows, in the order that the panel shows them.
  public var rows: [PanelRow]
  /// The number of agents that have no row.
  public var more: Int
  /// Unix seconds of the time when keep-awake ends. An integer and not a `Date`, because
  /// ActivityKit decodes the `content-state` with a default `JSONDecoder`.
  public var awakeUntil: Int?

  public init(
    waiting: Int, working: Int, done: Int, rows: [PanelRow], more: Int, awakeUntil: Int? = nil
  ) {
    self.waiting = waiting
    self.working = working
    self.done = done
    self.rows = rows
    self.more = more
    self.awakeUntil = awakeUntil
  }

  public var awakeUntilDate: Date? {
    awakeUntil.map { Date(timeIntervalSince1970: TimeInterval($0)) }
  }
}

/// What the owner answered to the request of a row, on this phone. The row shows it in place of its
/// buttons until the next update from the server. The server never sends it.
public enum PanelAnswer: String, Codable, Hashable, Sendable {
  case allowing
  case denying
  case allowed
  case denied
  /// The request was closed before the answer arrived, for example on the Mac.
  case alreadyHandled
}

/// One agent in the Live Activity panel. It has no title, because the lock screen is visible to
/// other persons.
public struct PanelRow: Codable, Hashable, Sendable {
  public var agent: AgentID
  public var project: String
  /// The git branch, or the worktree name when the agent has no branch. `Automation` for an
  /// automation without a branch.
  public var branch: String
  public var status: AgentStatus
  public var reason: AgentReason?
  @OmittedWhenFalse public var automation: Bool
  /// Unix seconds of the time when the agent got this status. An integer and not a `Date`,
  /// because ActivityKit decodes the `content-state` with a default `JSONDecoder`.
  public var since: Int?
  /// Lines that the worktree adds, compared with its base. `nil` when there are none.
  public var added: Int?
  /// Lines that the worktree deletes, compared with its base. `nil` when there are none.
  public var deleted: Int?
  /// Number of subagents that work now. `nil` when there are none.
  public var subagents: Int?
  /// Set only on approval rows.
  public var request: RequestID?
  /// The view marks it `.privacySensitive()`, so iOS can hide it.
  public var requestSummary: String?
  /// Only on this phone. The server never sends it.
  public var answer: PanelAnswer?

  public init(
    agent: AgentID, project: String, branch: String, status: AgentStatus,
    reason: AgentReason? = nil, automation: Bool = false, since: Int? = nil,
    added: Int? = nil, deleted: Int? = nil, subagents: Int? = nil,
    request: RequestID? = nil, requestSummary: String? = nil, answer: PanelAnswer? = nil
  ) {
    self.agent = agent
    self.project = project
    self.branch = branch
    self.status = status
    self.reason = reason
    self.automation = automation
    self.since = since
    self.added = added
    self.deleted = deleted
    self.subagents = subagents
    self.request = request
    self.requestSummary = requestSummary
    self.answer = answer
  }
}
