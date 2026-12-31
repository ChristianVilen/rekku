import Foundation

/// One agent of Chasm.
public struct Agent: Codable, Equatable, Identifiable, Sendable {
  public var agent: AgentID
  public var project: String
  /// As `Project.project`. `nil` when Chasm has no project for the agent.
  public var projectId: ProjectID?
  public var profile: Profile?
  public var worktree: String
  public var branch: String?
  public var status: AgentStatus
  /// Why the agent is `waiting`.
  public var reason: AgentReason?
  public var openRequest: String?
  public var openRequestId: RequestID?
  /// Unix seconds of the time when the agent got this status, or of the last activity of an idle
  /// agent.
  public var since: Int?
  public var title: String?
  public var kind: AgentKind
  public var model: String?
  /// `true` when the worktree has changes that are not committed.
  @OmittedWhenFalse public var uncommitted: Bool
  /// Commits that the branch has and its base branch does not have. `nil` when there are none.
  public var commits: Int?
  /// `true` when the worktree is the project's main checkout.
  @OmittedWhenFalse public var main: Bool
  /// Lines that the worktree adds, compared with its base. `nil` when there are none.
  public var added: Int?
  /// Lines that the worktree deletes, compared with its base. `nil` when there are none.
  public var deleted: Int?
  /// The subagents that work now, in the order in which they started. `nil` when there are none.
  public var subagents: [Subagent]?
  /// `true` when the owner snoozed the agent.
  @OmittedWhenFalse public var snoozed: Bool
  /// Unix seconds of the time when the snooze ends. `nil` when the agent is not snoozed, or when
  /// the snooze has no end time.
  public var snoozedUntil: Int?
  /// `true` when the snooze ends only when the owner wakes the agent.
  @OmittedWhenFalse public var snoozedUntilWoken: Bool
  /// The dev servers that show a web page, sorted by port. `nil` when there are none.
  public var previews: [DevServer]?
  /// The action of the `newAgent`, `continueChat`, or `handOver` message that started the agent.
  /// The server forgets it when it restarts.
  public var startedBy: ActionID?
  public var usageLimit: UsageLimit?
  /// The start of the unsent text of the chat.
  public var draft: String?
  /// How many queued prompts stand still until the owner acts. `nil` when there are none.
  public var stuckPrompts: Int?

  public var id: AgentID { agent }

  public init(
    agent: AgentID, project: String, projectId: ProjectID? = nil, profile: Profile? = nil,
    worktree: String, branch: String? = nil, status: AgentStatus, reason: AgentReason? = nil,
    openRequest: String? = nil, openRequestId: RequestID? = nil, since: Int? = nil,
    title: String? = nil, kind: AgentKind, model: String? = nil, uncommitted: Bool = false,
    commits: Int? = nil, main: Bool = false, added: Int? = nil, deleted: Int? = nil,
    subagents: [Subagent]? = nil, snoozed: Bool = false, snoozedUntil: Int? = nil,
    snoozedUntilWoken: Bool = false, previews: [DevServer]? = nil, startedBy: ActionID? = nil,
    usageLimit: UsageLimit? = nil, draft: String? = nil, stuckPrompts: Int? = nil
  ) {
    self.agent = agent
    self.project = project
    self.projectId = projectId
    self.profile = profile
    self.worktree = worktree
    self.branch = branch
    self.status = status
    self.reason = reason
    self.openRequest = openRequest
    self.openRequestId = openRequestId
    self.since = since
    self.title = title
    self.kind = kind
    self.model = model
    self.uncommitted = uncommitted
    self.commits = commits
    self.main = main
    self.added = added
    self.deleted = deleted
    self.subagents = subagents
    self.snoozed = snoozed
    self.snoozedUntil = snoozedUntil
    self.snoozedUntilWoken = snoozedUntilWoken
    self.previews = previews
    self.startedBy = startedBy
    self.usageLimit = usageLimit
    self.draft = draft
    self.stuckPrompts = stuckPrompts
  }

  public var sinceDate: Date? {
    since.map { Date(timeIntervalSince1970: TimeInterval($0)) }
  }

  public var snoozedUntilDate: Date? {
    snoozedUntil.map { Date(timeIntervalSince1970: TimeInterval($0)) }
  }
}

/// A subagent that works now.
public struct Subagent: Codable, Equatable, Sendable {
  /// What the subagent does, in a few words.
  public var title: String
  /// Unix seconds of the time when the subagent started.
  public var since: Int?
  /// `true` when a tool call of the subagent waits for approval.
  @OmittedWhenFalse public var approval: Bool

  public init(title: String, since: Int? = nil, approval: Bool = false) {
    self.title = title
    self.since = since
    self.approval = approval
  }

  public var sinceDate: Date? {
    since.map { Date(timeIntervalSince1970: TimeInterval($0)) }
  }
}

/// A dev server on the Mac that shows a web page.
public struct DevServer: Codable, Hashable, Identifiable, Sendable {
  public var port: Int
  /// The command that runs, for example `npm run dev`.
  public var command: String?

  public var id: Int { port }

  public init(port: Int, command: String? = nil) {
    self.port = port
    self.command = command
  }
}

/// The full list of agents.
public struct AgentList: Codable, Equatable, Sendable {
  public var agents: [Agent]
  public init(agents: [Agent]) { self.agents = agents }
}

/// A model that an agent can use.
public struct AgentModel: Codable, Equatable, Identifiable, Sendable {
  public var model: String
  /// The name to show.
  public var name: String
  /// What the model is for, on one line.
  public var description: String?
  /// The lowest first. `nil` when the model has none.
  public var efforts: [String]?
  /// The effort that the model uses when the owner chooses none, if Chasm knows it.
  public var defaultEffort: String?
  /// `true` for the model that a new agent uses when the owner chooses none.
  @OmittedWhenFalse public var isDefault: Bool

  public var id: String { model }

  public init(
    model: String, name: String, description: String? = nil, efforts: [String]? = nil,
    defaultEffort: String? = nil, isDefault: Bool = false
  ) {
    self.model = model
    self.name = name
    self.description = description
    self.efforts = efforts
    self.defaultEffort = defaultEffort
    self.isDefault = isDefault
  }

  private enum CodingKeys: String, CodingKey {
    case model, name, description, efforts, defaultEffort
    case isDefault = "default"
  }
}

/// The answer to `loadModels`.
public struct ModelList: Codable, Equatable, Sendable {
  public var re: Int
  /// In the order of the agent.
  public var models: [AgentModel]

  public init(re: Int, models: [AgentModel]) {
    self.re = re
    self.models = models
  }
}

/// One setting of an agent.
public struct AgentSetting<Value: Codable & Equatable & Sendable>: Codable, Equatable, Sendable {
  /// The value that the agent uses now, or starts with, if Chasm knows it.
  public var now: Value?
  /// The value that the owner chose and that the agent does not use yet.
  public var next: Value?
  /// When the agent takes `next`.
  public var when: SettingTime?

  public init(now: Value? = nil, next: Value? = nil, when: SettingTime? = nil) {
    self.now = now
    self.next = next
    self.when = when
  }
}

/// A mode that the owner can choose.
public struct ModeChoice: Codable, Equatable, Identifiable, Sendable {
  public var mode: PermissionMode
  /// Why the owner cannot choose this mode now.
  public var off: String?

  public var id: PermissionMode { mode }

  public init(mode: PermissionMode, off: String? = nil) {
    self.mode = mode
    self.off = off
  }
}

/// The settings of the open chat's agent, and what the owner can choose.
public struct AgentSettings: Codable, Equatable, Sendable {
  public var agent: AgentID
  /// Its values are the `model` of an entry in `models`, or the agent's own name for another model.
  public var model: AgentSetting<String>
  public var effort: AgentSetting<String>
  public var mode: AgentSetting<PermissionMode>
  /// Empty until the agent has listed its models.
  public var models: [AgentModel]
  public var modes: [ModeChoice]

  public init(
    agent: AgentID, model: AgentSetting<String> = .init(), effort: AgentSetting<String> = .init(),
    mode: AgentSetting<PermissionMode> = .init(), models: [AgentModel], modes: [ModeChoice]
  ) {
    self.agent = agent
    self.model = model
    self.effort = effort
    self.mode = mode
    self.models = models
    self.modes = modes
  }

  /// The model whose efforts the owner can choose. `nil` when it is not in `models`.
  public var modelOfNextTurn: AgentModel? {
    guard let value = model.next ?? model.now else { return models.first(where: \.isDefault) }
    return models.first { $0.model == value }
  }
}

/// One slash command or skill.
public struct Command: Codable, Equatable, Hashable, Identifiable, Sendable {
  /// The name after `/`.
  public var name: String
  public var description: String?
  public var arguments: String?

  public var id: String { name }

  public init(name: String, description: String? = nil, arguments: String? = nil) {
    self.name = name
    self.description = description
    self.arguments = arguments
  }
}

/// The slash commands and skills of the open chat's agent.
public struct CommandList: Codable, Equatable, Sendable {
  public var agent: AgentID
  public var commands: [Command]

  public init(agent: AgentID, commands: [Command]) {
    self.agent = agent
    self.commands = commands
  }
}

/// The answer to `openPreview`.
public struct PreviewAccess: Codable, Equatable, Sendable {
  public var re: Int
  /// The address of the page.
  public var url: String
  /// The value of the cookie `rekku_preview`. It is secret.
  public var token: String

  public init(re: Int, url: String, token: String) {
    self.re = re
    self.url = url
    self.token = token
  }
}
