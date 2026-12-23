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

  public init(waiting: Int, working: Int, done: Int, rows: [PanelRow], more: Int) {
    self.waiting = waiting
    self.working = working
    self.done = done
    self.rows = rows
    self.more = more
  }
}

/// One agent in the Live Activity panel. It has no title, because the lock screen is visible to
/// other persons.
public struct PanelRow: Codable, Hashable, Sendable {
  public var agent: AgentID
  public var project: String
  /// The git branch, or the worktree name when the agent has no branch.
  public var branch: String
  public var status: AgentStatus
  /// Unix seconds of the time when the agent got this status. An integer and not a `Date`,
  /// because ActivityKit decodes the `content-state` with a default `JSONDecoder`.
  public var since: Int?

  public init(
    agent: AgentID, project: String, branch: String, status: AgentStatus, since: Int? = nil
  ) {
    self.agent = agent
    self.project = project
    self.branch = branch
    self.status = status
    self.since = since
  }
}
