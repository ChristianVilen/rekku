import Foundation

/// A project in which the owner can start an agent.
public struct Project: Codable, Equatable, Identifiable, Sendable {
  public var project: ProjectID
  /// As in `Agent.project`. Two projects can have the same name.
  public var name: String
  public var profile: Profile?
  /// The kind of the last agent that the owner started in the project.
  public var kind: AgentKind?
  /// `true` when a new agent can get its own worktree.
  @OmittedWhenFalse public var worktrees: Bool

  public var id: ProjectID { project }

  public init(
    project: ProjectID, name: String, profile: Profile? = nil, kind: AgentKind? = nil,
    worktrees: Bool = false
  ) {
    self.project = project
    self.name = name
    self.profile = profile
    self.kind = kind
    self.worktrees = worktrees
  }
}

/// The full list of projects.
public struct ProjectList: Codable, Equatable, Sendable {
  public var projects: [Project]
  public init(projects: [Project]) { self.projects = projects }
}

/// One automation run of Chasm.
public struct AutomationRun: Codable, Equatable, Identifiable, Sendable {
  public var automation: AutomationID
  public var run: AutomationRunID?
  public var name: String
  public var project: String
  public var projectId: ProjectID?
  public var profile: Profile?
  public var kind: AutomationState
  public var summary: String
  public var detail: String?
  /// Unix seconds.
  public var at: Int?
  @OmittedWhenFalse public var seen: Bool
  public var chat: Agent?

  public var id: String { run?.rawValue ?? automation.rawValue }

  public init(
    automation: AutomationID, run: AutomationRunID? = nil, name: String, project: String,
    projectId: ProjectID? = nil, profile: Profile? = nil, kind: AutomationState, summary: String,
    detail: String? = nil, at: Int? = nil, seen: Bool = false, chat: Agent? = nil
  ) {
    self.automation = automation
    self.run = run
    self.name = name
    self.project = project
    self.projectId = projectId
    self.profile = profile
    self.kind = kind
    self.summary = summary
    self.detail = detail
    self.at = at
    self.seen = seen
    self.chat = chat
  }

  /// `at` as a `Date`.
  public var atDate: Date? {
    at.map { Date(timeIntervalSince1970: TimeInterval($0)) }
  }
}

/// The full list of automation runs.
public struct AutomationList: Codable, Equatable, Sendable {
  public var automations: [AutomationRun]
  public init(automations: [AutomationRun]) { self.automations = automations }
}

/// The setup of a new worktree that runs or stopped.
public struct Setup: Codable, Equatable, Identifiable, Sendable {
  public var setup: SetupID
  /// The current or last attempt.
  public var attempt: AttemptID
  /// The name of the project.
  public var project: String
  public var branch: String?
  /// `nil` until Chasm has made the agent, or when the setup is only for a worktree.
  public var agent: AgentID?
  public var state: SetupState
  /// What the setup does now, or the step at which it stopped.
  public var step: String?
  /// Why the setup stopped.
  public var message: String?
  /// The last lines that the step wrote. Only for a stopped setup.
  public var output: String?
  /// `true` when the setup can go on without the step at which it stopped.
  @OmittedWhenFalse public var canSkip: Bool
  /// Unix seconds of the time when the current or last attempt started.
  public var since: Int?

  public var id: SetupID { setup }

  public init(
    setup: SetupID, attempt: AttemptID, project: String, branch: String? = nil,
    agent: AgentID? = nil, state: SetupState, step: String? = nil, message: String? = nil,
    output: String? = nil, canSkip: Bool = false, since: Int? = nil
  ) {
    self.setup = setup
    self.attempt = attempt
    self.project = project
    self.branch = branch
    self.agent = agent
    self.state = state
    self.step = step
    self.message = message
    self.output = output
    self.canSkip = canSkip
    self.since = since
  }

  /// `since` as a `Date`.
  public var sinceDate: Date? {
    since.map { Date(timeIntervalSince1970: TimeInterval($0)) }
  }
}

/// The full list of setups, the oldest first.
public struct SetupList: Codable, Equatable, Sendable {
  public var setups: [Setup]
  public init(setups: [Setup]) { self.setups = setups }
}

/// One file that changed.
public struct ChangedFile: Codable, Equatable, Identifiable, Sendable {
  /// The path in the worktree. For a deleted file, the path that it had.
  public var path: String
  /// The path before a rename or a copy.
  public var oldPath: String?
  public var change: FileChange
  /// `nil` when there are none, and for a binary file.
  public var added: Int?
  /// `nil` when there are none, and for a binary file.
  public var deleted: Int?
  @OmittedWhenFalse public var binary: Bool

  public var id: String { path }

  public init(
    path: String, oldPath: String? = nil, change: FileChange, added: Int? = nil,
    deleted: Int? = nil, binary: Bool = false
  ) {
    self.path = path
    self.oldPath = oldPath
    self.change = change
    self.added = added
    self.deleted = deleted
    self.binary = binary
  }
}

/// A turn whose changes the app can load.
public struct ChangesTurn: Codable, Equatable, Identifiable, Sendable {
  public var turn: ChangesTurnID
  /// The start of the prompt.
  public var title: String
  /// Unix seconds of the time of the prompt.
  public var at: Int

  public var id: ChangesTurnID { turn }

  public init(turn: ChangesTurnID, title: String, at: Int) {
    self.turn = turn
    self.title = title
    self.at = at
  }

  /// `at` as a `Date`.
  public var date: Date { Date(timeIntervalSince1970: TimeInterval(at)) }
}

/// The answer to `loadChanges`.
public struct Changes: Codable, Equatable, Sendable {
  public var re: Int
  /// Sorted by path.
  public var files: [ChangedFile]
  /// The number of changed files that are not in `files`. `nil` when there are none.
  public var more: Int?
  /// Why there is nothing to compare.
  public var message: String?
  /// The latest first. `nil` when there are none.
  public var turns: [ChangesTurn]?

  public init(
    re: Int, files: [ChangedFile], more: Int? = nil, message: String? = nil,
    turns: [ChangesTurn]? = nil
  ) {
    self.re = re
    self.files = files
    self.more = more
    self.message = message
    self.turns = turns
  }
}

/// The answer to `loadDiff`.
public struct FileDiff: Codable, Equatable, Sendable {
  public var re: Int
  public var state: DiffState
  /// For each changed part a line `@@ -1,2 +1,3 @@`, and then its lines with `+`, `-`, or a space
  /// before each one.
  public var text: String?
  /// `true` when `text` is only the start of the diff.
  @OmittedWhenFalse public var cut: Bool

  public init(re: Int, state: DiffState, text: String? = nil, cut: Bool = false) {
    self.re = re
    self.state = state
    self.text = text
    self.cut = cut
  }
}
