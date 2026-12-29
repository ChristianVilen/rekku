import Foundation

/// The answer to `hello`.
public struct Welcome: Codable, Equatable, Sendable {
  public var protocolVersion: Int
  public var server: String
  public var hostname: String

  public init(protocolVersion: Int = RekkuProtocol.version, server: String, hostname: String) {
    self.protocolVersion = protocolVersion
    self.server = server
    self.hostname = hostname
  }

  private enum CodingKeys: String, CodingKey {
    case protocolVersion = "protocol"
    case server, hostname
  }
}

/// The server's connection to Chasm.
public struct Chasm: Codable, Equatable, Sendable {
  public var state: ChasmState
  /// A sentence for the owner.
  public var message: String?

  public init(state: ChasmState, message: String? = nil) {
    self.state = state
    self.message = message
  }
}

/// A label and hex color that group projects and agents.
public struct Profile: Codable, Hashable, Sendable {
  public var label: String
  public var color: String

  public init(label: String, color: String) {
    self.label = label
    self.color = color
  }
}

/// When a rate-limited agent resets and whether it continues on its own.
public struct UsageLimit: Codable, Equatable, Sendable {
  public var resetsAt: Int?
  @OmittedWhenFalse public var continues: Bool

  public init(resetsAt: Int? = nil, continues: Bool = false) {
    self.resetsAt = resetsAt
    self.continues = continues
  }

  /// `resetsAt` as a `Date`.
  public var resetsAtDate: Date? {
    resetsAt.map { Date(timeIntervalSince1970: TimeInterval($0)) }
  }
}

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
  /// The action of the `newAgent` message that started the agent. The server forgets it when it
  /// restarts.
  public var startedBy: ActionID?
  public var usageLimit: UsageLimit?

  public var id: AgentID { agent }

  public init(
    agent: AgentID, project: String, projectId: ProjectID? = nil, profile: Profile? = nil,
    worktree: String, branch: String? = nil, status: AgentStatus, reason: AgentReason? = nil,
    openRequest: String? = nil, openRequestId: RequestID? = nil, since: Int? = nil,
    title: String? = nil, kind: AgentKind, model: String? = nil, uncommitted: Bool = false,
    commits: Int? = nil, main: Bool = false, added: Int? = nil, deleted: Int? = nil,
    subagents: [Subagent]? = nil, snoozed: Bool = false, snoozedUntil: Int? = nil,
    snoozedUntilWoken: Bool = false, previews: [DevServer]? = nil, startedBy: ActionID? = nil,
    usageLimit: UsageLimit? = nil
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
  }

  /// `since` as a `Date`.
  public var sinceDate: Date? {
    since.map { Date(timeIntervalSince1970: TimeInterval($0)) }
  }

  /// `snoozedUntil` as a `Date`.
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

  /// `since` as a `Date`.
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

/// One item of a chat.
public struct ChatItem: Codable, Equatable, Identifiable, Sendable {
  public var id: ItemID
  /// The place in the chat. Items sort by it, and the numbers have gaps.
  public var pos: Int
  /// Unix seconds.
  public var at: Int
  public var kind: ItemKind
  public var state: ItemState
  public var text: String
  /// `true` when `text` is only the start of a longer text.
  @OmittedWhenFalse public var cut: Bool
  /// `true` when a tap can open more content.
  @OmittedWhenFalse public var detail: Bool
  /// Who sent a `prompt` that the owner did not write.
  public var from: String?
  /// The images of a `prompt` or `tool` item.
  public var images: [ChatImage]?

  public init(
    id: ItemID, pos: Int, at: Int, kind: ItemKind, state: ItemState, text: String,
    cut: Bool = false, detail: Bool = false, from: String? = nil, images: [ChatImage]? = nil
  ) {
    self.id = id
    self.pos = pos
    self.at = at
    self.kind = kind
    self.state = state
    self.text = text
    self.cut = cut
    self.detail = detail
    self.from = from
    self.images = images
  }
}

/// The newest items of the open chat. They replace all items that the phone has for the agent.
public struct Chat: Codable, Equatable, Sendable {
  public var agent: AgentID
  public var items: [ChatItem]
  /// `true` when the chat has items before these.
  public var older: Bool

  public init(agent: AgentID, items: [ChatItem], older: Bool) {
    self.agent = agent
    self.items = items
    self.older = older
  }
}

/// The answer to `loadOlder`.
public struct ChatOlder: Codable, Equatable, Sendable {
  public var agent: AgentID
  public var items: [ChatItem]
  /// `true` when the chat has items before these.
  public var older: Bool

  public init(agent: AgentID, items: [ChatItem], older: Bool) {
    self.agent = agent
    self.items = items
    self.older = older
  }
}

/// Items of the open chat that are new, changed, or gone.
public struct ChatUpdate: Codable, Equatable, Sendable {
  public var agent: AgentID
  /// Whole items. Each one replaces the item with the same `id`, or is new.
  public var items: [ChatItem]
  public var removed: [ItemID]?

  public init(agent: AgentID, items: [ChatItem], removed: [ItemID]? = nil) {
    self.agent = agent
    self.items = items
    self.removed = removed
  }
}

/// More text for one item.
public struct ChatText: Codable, Equatable, Sendable {
  public var agent: AgentID
  public var item: ItemID
  /// The length of the item's `text` before this text, in UTF-8 bytes.
  public var offset: Int
  public var text: String

  public init(agent: AgentID, item: ItemID, offset: Int, text: String) {
    self.agent = agent
    self.item = item
    self.offset = offset
    self.text = text
  }
}

/// One part of the content of an item or a request.
public struct DetailSection: Codable, Equatable, Sendable {
  public var title: String?
  public var format: SectionFormat
  public var text: String
  /// `true` when `text` is only the start of a longer text. Only a section of a request has it.
  @OmittedWhenFalse public var cut: Bool

  public init(title: String? = nil, format: SectionFormat, text: String, cut: Bool = false) {
    self.title = title
    self.format = format
    self.text = text
    self.cut = cut
  }
}

/// The answer to `openItem`.
public struct ItemDetail: Codable, Equatable, Sendable {
  public var re: Int
  public var item: ItemID
  public var sections: [DetailSection]
  /// `true` when the server left out a part.
  @OmittedWhenFalse public var cut: Bool

  public init(re: Int, item: ItemID, sections: [DetailSection], cut: Bool = false) {
    self.re = re
    self.item = item
    self.sections = sections
    self.cut = cut
  }
}

/// One option of a question.
public struct QuestionOption: Codable, Equatable, Sendable {
  public var label: String
  public var description: String?

  public init(label: String, description: String? = nil) {
    self.label = label
    self.description = description
  }
}

/// One question of a request.
public struct Question: Codable, Equatable, Sendable {
  public var question: String
  public var header: String?
  public var options: [QuestionOption]
  /// `true` when the owner can choose more than one option.
  @OmittedWhenFalse public var multiple: Bool
  /// `true` when the owner can answer in their own words.
  @OmittedWhenFalse public var ownAnswer: Bool

  public init(
    question: String, header: String? = nil, options: [QuestionOption], multiple: Bool = false,
    ownAnswer: Bool = false
  ) {
    self.question = question
    self.header = header
    self.options = options
    self.multiple = multiple
    self.ownAnswer = ownAnswer
  }
}

/// An open request of an agent.
public struct OpenRequest: Codable, Equatable, Identifiable, Sendable {
  public var request: RequestID
  public var kind: RequestKind
  public var title: String
  /// For an `approval`, what the tool call does.
  public var sections: [DetailSection]?
  /// What the owner allows with `always`. `nil` when Chasm offers no such choice.
  public var always: String?
  /// `true` when the agent gets the `reason` of `deny`.
  @OmittedWhenFalse public var takesReason: Bool
  public var questions: [Question]?

  public var id: RequestID { request }

  public init(
    request: RequestID, kind: RequestKind, title: String, sections: [DetailSection]? = nil,
    always: String? = nil, takesReason: Bool = false, questions: [Question]? = nil
  ) {
    self.request = request
    self.kind = kind
    self.title = title
    self.sections = sections
    self.always = always
    self.takesReason = takesReason
    self.questions = questions
  }
}

/// A prompt that the agent has not taken yet.
public struct QueuedPrompt: Codable, Equatable, Identifiable, Sendable {
  /// The action of the `prompt` message that sent it.
  public var prompt: ActionID
  /// It can be empty when the prompt has images.
  public var text: String
  public var images: [ChatImage]?
  public var mode: PromptMode
  public var state: QueuedState

  public var id: ActionID { prompt }

  public init(
    prompt: ActionID, text: String, images: [ChatImage]? = nil, mode: PromptMode,
    state: QueuedState
  ) {
    self.prompt = prompt
    self.text = text
    self.images = images
    self.mode = mode
    self.state = state
  }
}

/// A background command or a subagent that runs now.
public struct RunningTask: Codable, Equatable, Identifiable, Sendable {
  public var task: TaskID
  public var kind: TaskKind
  /// What the task does, on one line.
  public var title: String
  /// Unix seconds of the time when the task started.
  public var since: Int?
  /// `true` when `stopTask` works for this task.
  @OmittedWhenFalse public var canStop: Bool

  public var id: TaskID { task }

  public init(
    task: TaskID, kind: TaskKind, title: String, since: Int? = nil, canStop: Bool = false
  ) {
    self.task = task
    self.kind = kind
    self.title = title
    self.since = since
    self.canStop = canStop
  }

  /// `since` as a `Date`.
  public var sinceDate: Date? {
    since.map { Date(timeIntervalSince1970: TimeInterval($0)) }
  }
}

/// What the open chat waits for.
public struct ChatState: Codable, Equatable, Sendable {
  public var agent: AgentID
  /// The running turn. `nil` when no turn runs.
  public var turn: TurnID?
  /// Unix seconds.
  public var turnSince: Int?
  /// The newest turn, running or not.
  public var lastTurn: TurnID?
  /// `true` when the owner has not read the last reply.
  @OmittedWhenFalse public var unread: Bool
  /// Oldest first.
  public var requests: [OpenRequest]
  /// In the order in which they go out.
  public var queued: [QueuedPrompt]
  /// In the order in which they started. `nil` when there are none.
  public var tasks: [RunningTask]?

  public init(
    agent: AgentID, turn: TurnID? = nil, turnSince: Int? = nil, lastTurn: TurnID? = nil,
    unread: Bool = false, requests: [OpenRequest], queued: [QueuedPrompt],
    tasks: [RunningTask]? = nil
  ) {
    self.agent = agent
    self.turn = turn
    self.turnSince = turnSince
    self.lastTurn = lastTurn
    self.unread = unread
    self.requests = requests
    self.queued = queued
    self.tasks = tasks
  }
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

/// One limit of a plan.
public struct UsageWindow: Codable, Equatable, Sendable {
  public var span: UsageSpan
  /// The used part in percent. It can be more than 100.
  public var used: Int
  /// Unix seconds of the time when the limit starts again from 0.
  public var ends: Int
  /// The models that the limit is for. `nil` when it is for all models.
  public var group: String?

  public init(span: UsageSpan, used: Int, ends: Int, group: String? = nil) {
    self.span = span
    self.used = used
    self.ends = ends
    self.group = group
  }

  /// `ends` as a `Date`.
  public var endsDate: Date { Date(timeIntervalSince1970: TimeInterval(ends)) }
}

/// How much of the plan for one kind of agent is used.
public struct PlanUsage: Codable, Equatable, Sendable {
  public var kind: AgentKind
  /// Unix seconds of the time of the report.
  public var at: Int
  public var windows: [UsageWindow]

  public init(kind: AgentKind, at: Int, windows: [UsageWindow]) {
    self.kind = kind
    self.at = at
    self.windows = windows
  }

  /// `at` as a `Date`.
  public var atDate: Date { Date(timeIntervalSince1970: TimeInterval(at)) }
}

/// How much of the owner's plans is used.
public struct Usage: Codable, Equatable, Sendable {
  public var plans: [PlanUsage]
  public init(plans: [PlanUsage]) { self.plans = plans }
}

/// The keep-awake state of the Mac.
public struct Awake: Codable, Equatable, Sendable {
  public var active: Bool
  public var activeAgents: Int
  /// Unix seconds when the manual keep-awake timer expires. `nil` when no manual timer is active.
  public var manualUntil: Int?

  public init(active: Bool, activeAgents: Int, manualUntil: Int? = nil) {
    self.active = active
    self.activeAgents = activeAgents
    self.manualUntil = manualUntil
  }

  /// `manualUntil` as a `Date`.
  public var manualUntilDate: Date? {
    manualUntil.map { Date(timeIntervalSince1970: TimeInterval($0)) }
  }
}

/// The request with this `re` worked.
public struct Acknowledgement: Codable, Equatable, Sendable {
  public var re: Int
  public init(re: Int) { self.re = re }
}

/// A request failed, or the connection has a problem.
public struct ServerError: Codable, Equatable, Sendable {
  /// The `id` of the request. `nil` when the error does not belong to one request.
  public var re: Int?
  public var code: ErrorCode
  public var message: String

  public init(re: Int? = nil, code: ErrorCode, message: String) {
    self.re = re
    self.code = code
    self.message = message
  }
}

/// A message from the server. The encoder writes the `type` field.
///
/// A receiver ignores a message with an unknown `type`. Decoding such a message gives
/// `.unknown(type:)` and does not throw. This way a `switch` over the message must
/// handle the case, and a new message type on the server cannot break the connection.
public enum ServerMessage: Equatable, Sendable {
  case welcome(Welcome)
  case chasm(Chasm)
  case agents(AgentList)
  case projects(ProjectList)
  case automations(AutomationList)
  case setups(SetupList)
  case usage(Usage)
  case chat(Chat)
  case chatOlder(ChatOlder)
  case chatUpdate(ChatUpdate)
  case chatText(ChatText)
  case itemDetail(ItemDetail)
  case chatState(ChatState)
  case settings(AgentSettings)
  case models(ModelList)
  case commands(CommandList)
  case preview(PreviewAccess)
  case changes(Changes)
  case diff(FileDiff)
  case awake(Awake)
  case ok(Acknowledgement)
  case error(ServerError)
  /// A message with a `type` that this version does not know. Never encoded.
  case unknown(type: String)
}

extension ServerMessage: Codable {
  private enum TypeKey: String, CodingKey { case type }

  public init(from decoder: any Decoder) throws {
    let container = try decoder.container(keyedBy: TypeKey.self)
    let type = try container.decode(String.self, forKey: .type)
    switch type {
    case "welcome": self = .welcome(try Welcome(from: decoder))
    case "chasm": self = .chasm(try Chasm(from: decoder))
    case "agents": self = .agents(try AgentList(from: decoder))
    case "projects": self = .projects(try ProjectList(from: decoder))
    case "automations": self = .automations(try AutomationList(from: decoder))
    case "setups": self = .setups(try SetupList(from: decoder))
    case "usage": self = .usage(try Usage(from: decoder))
    case "chat": self = .chat(try Chat(from: decoder))
    case "chatOlder": self = .chatOlder(try ChatOlder(from: decoder))
    case "chatUpdate": self = .chatUpdate(try ChatUpdate(from: decoder))
    case "chatText": self = .chatText(try ChatText(from: decoder))
    case "itemDetail": self = .itemDetail(try ItemDetail(from: decoder))
    case "chatState": self = .chatState(try ChatState(from: decoder))
    case "settings": self = .settings(try AgentSettings(from: decoder))
    case "models": self = .models(try ModelList(from: decoder))
    case "commands": self = .commands(try CommandList(from: decoder))
    case "preview": self = .preview(try PreviewAccess(from: decoder))
    case "changes": self = .changes(try Changes(from: decoder))
    case "diff": self = .diff(try FileDiff(from: decoder))
    case "awake": self = .awake(try Awake(from: decoder))
    case "ok": self = .ok(try Acknowledgement(from: decoder))
    case "error": self = .error(try ServerError(from: decoder))
    default: self = .unknown(type: type)
    }
  }

  /// Throws an `EncodingError` for `.unknown`.
  public func encode(to encoder: any Encoder) throws {
    var container = encoder.container(keyedBy: TypeKey.self)
    switch self {
    case .welcome(let m):
      try container.encode("welcome", forKey: .type)
      try m.encode(to: encoder)
    case .chasm(let m):
      try container.encode("chasm", forKey: .type)
      try m.encode(to: encoder)
    case .agents(let m):
      try container.encode("agents", forKey: .type)
      try m.encode(to: encoder)
    case .projects(let m):
      try container.encode("projects", forKey: .type)
      try m.encode(to: encoder)
    case .automations(let m):
      try container.encode("automations", forKey: .type)
      try m.encode(to: encoder)
    case .setups(let m):
      try container.encode("setups", forKey: .type)
      try m.encode(to: encoder)
    case .usage(let m):
      try container.encode("usage", forKey: .type)
      try m.encode(to: encoder)
    case .chat(let m):
      try container.encode("chat", forKey: .type)
      try m.encode(to: encoder)
    case .chatOlder(let m):
      try container.encode("chatOlder", forKey: .type)
      try m.encode(to: encoder)
    case .chatUpdate(let m):
      try container.encode("chatUpdate", forKey: .type)
      try m.encode(to: encoder)
    case .chatText(let m):
      try container.encode("chatText", forKey: .type)
      try m.encode(to: encoder)
    case .itemDetail(let m):
      try container.encode("itemDetail", forKey: .type)
      try m.encode(to: encoder)
    case .chatState(let m):
      try container.encode("chatState", forKey: .type)
      try m.encode(to: encoder)
    case .settings(let m):
      try container.encode("settings", forKey: .type)
      try m.encode(to: encoder)
    case .models(let m):
      try container.encode("models", forKey: .type)
      try m.encode(to: encoder)
    case .commands(let m):
      try container.encode("commands", forKey: .type)
      try m.encode(to: encoder)
    case .preview(let m):
      try container.encode("preview", forKey: .type)
      try m.encode(to: encoder)
    case .changes(let m):
      try container.encode("changes", forKey: .type)
      try m.encode(to: encoder)
    case .diff(let m):
      try container.encode("diff", forKey: .type)
      try m.encode(to: encoder)
    case .awake(let m):
      try container.encode("awake", forKey: .type)
      try m.encode(to: encoder)
    case .ok(let m):
      try container.encode("ok", forKey: .type)
      try m.encode(to: encoder)
    case .error(let m):
      try container.encode("error", forKey: .type)
      try m.encode(to: encoder)
    case .unknown(let type):
      throw EncodingError.invalidValue(
        self,
        EncodingError.Context(
          codingPath: encoder.codingPath,
          debugDescription: "An unknown message (\(type)) cannot be encoded"))
    }
  }
}
