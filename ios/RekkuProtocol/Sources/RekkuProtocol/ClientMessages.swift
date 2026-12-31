import Foundation

/// The first message on a connection. It has no `id`.
public struct Hello: Codable, Equatable, Sendable {
  public var protocolVersion: Int
  public var app: String

  public init(protocolVersion: Int = RekkuProtocol.version, app: String) {
    self.protocolVersion = protocolVersion
    self.app = app
  }

  private enum CodingKeys: String, CodingKey {
    case protocolVersion = "protocol"
    case app
  }
}

/// Follow the chat of one agent.
public struct OpenChat: Codable, Equatable, Sendable {
  public var id: Int
  public var agent: AgentID
  /// How many of the newest items the phone wants first, from 1 to 200.
  public var count: Int

  public init(id: Int, agent: AgentID, count: Int) {
    self.id = id
    self.agent = agent
    self.count = count
  }
}

/// Stop following the open chat.
public struct CloseChat: Codable, Equatable, Sendable {
  public var id: Int
  public init(id: Int) { self.id = id }
}

/// Ask for the items before the oldest item that the phone has.
public struct LoadOlder: Codable, Equatable, Sendable {
  public var id: Int
  /// The `pos` that the loaded items must reach. The server can stop before it. Then ask again.
  public var until: Int?

  public init(id: Int, until: Int? = nil) {
    self.id = id
    self.until = until
  }
}

/// Ask for the full content of one item of the open chat.
public struct OpenItem: Codable, Equatable, Sendable {
  public var id: Int
  public var item: ItemID

  public init(id: Int, item: ItemID) {
    self.id = id
    self.item = item
  }
}

/// Send a prompt to an agent.
public struct Prompt: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  public var text: String
  public var mode: PromptMode
  /// From 1 to 10 images, or `nil`.
  public var images: [ChatImage]?
  /// The attachments of the draft that the phone cannot show, or `nil`.
  public var files: [FileID]?

  public init(
    id: Int, action: ActionID, agent: AgentID, text: String, mode: PromptMode,
    images: [ChatImage]? = nil, files: [FileID]? = nil
  ) {
    self.id = id
    self.action = action
    self.agent = agent
    self.text = text
    self.mode = mode
    self.images = images
    self.files = files
  }
}

/// Save the draft of a chat, or the open edit of a queued prompt.
public struct SaveDraft: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  /// `nil` to save the draft of the chat.
  public var edit: ActionID?
  /// The revision that this message replaces.
  public var rev: Int
  public var text: String
  public var images: [ChatImage]?
  public var files: [FileID]?

  public init(
    id: Int, action: ActionID, agent: AgentID, edit: ActionID? = nil, rev: Int, text: String,
    images: [ChatImage]? = nil, files: [FileID]? = nil
  ) {
    self.id = id
    self.action = action
    self.agent = agent
    self.edit = edit
    self.rev = rev
    self.text = text
    self.images = images
    self.files = files
  }
}

/// Put the changed prompt into the queue and end the edit.
public struct FinishEdit: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  public var edit: ActionID
  /// The revision that this message replaces.
  public var rev: Int
  public var text: String
  public var images: [ChatImage]?
  public var files: [FileID]?

  public init(
    id: Int, action: ActionID, agent: AgentID, edit: ActionID, rev: Int, text: String,
    images: [ChatImage]? = nil, files: [FileID]? = nil
  ) {
    self.id = id
    self.action = action
    self.agent = agent
    self.edit = edit
    self.rev = rev
    self.text = text
    self.images = images
    self.files = files
  }
}

/// End the edit of a queued prompt without its changes.
public struct CancelEdit: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  public var edit: ActionID

  public init(id: Int, action: ActionID, agent: AgentID, edit: ActionID) {
    self.id = id
    self.action = action
    self.agent = agent
    self.edit = edit
  }
}

/// Change a prompt that the agent has not taken yet. The message type is `queued`.
public struct QueuedChange: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  /// The action of the `prompt` message that sent the queued prompt.
  public var prompt: ActionID
  public var operation: QueuedOperation

  public init(
    id: Int, action: ActionID, agent: AgentID, prompt: ActionID, operation: QueuedOperation
  ) {
    self.id = id
    self.action = action
    self.agent = agent
    self.prompt = prompt
    self.operation = operation
  }

  private enum CodingKeys: String, CodingKey {
    case id, action, agent, prompt
    case operation = "do"
  }
}

/// Allow the tool call that an agent waits on.
public struct Approve: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  public var request: RequestID
  /// `true` to allow calls like this one from now on.
  @OmittedWhenFalse public var always: Bool

  public init(
    id: Int, action: ActionID, agent: AgentID, request: RequestID, always: Bool = false
  ) {
    self.id = id
    self.action = action
    self.agent = agent
    self.request = request
    self.always = always
  }
}

/// Refuse a request of any kind.
public struct Deny: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  public var request: RequestID
  public var reason: String?

  public init(
    id: Int, action: ActionID, agent: AgentID, request: RequestID, reason: String? = nil
  ) {
    self.id = id
    self.action = action
    self.agent = agent
    self.request = request
    self.reason = reason
  }
}

/// The answer to one question.
public struct QuestionAnswer: Codable, Equatable, Sendable {
  /// The labels of the chosen options. It can be empty.
  public var labels: [String]
  /// An answer in the owner's own words.
  public var text: String?

  public init(labels: [String], text: String? = nil) {
    self.labels = labels
    self.text = text
  }
}

/// Answer the questions of a request.
public struct Answer: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  public var request: RequestID
  /// One answer for each question, in the order of the questions.
  public var answers: [QuestionAnswer]

  public init(
    id: Int, action: ActionID, agent: AgentID, request: RequestID, answers: [QuestionAnswer]
  ) {
    self.id = id
    self.action = action
    self.agent = agent
    self.request = request
    self.answers = answers
  }
}

/// Stop the running turn of an agent.
public struct Interrupt: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  public var turn: TurnID

  public init(id: Int, action: ActionID, agent: AgentID, turn: TurnID) {
    self.id = id
    self.action = action
    self.agent = agent
    self.turn = turn
  }
}

/// Tell Chasm that the owner has read an agent's reply.
public struct MarkSeen: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  public var turn: TurnID

  public init(id: Int, action: ActionID, agent: AgentID, turn: TurnID) {
    self.id = id
    self.action = action
    self.agent = agent
    self.turn = turn
  }
}

/// Tell Chasm that the owner has read an automation run.
public struct MarkAutomationSeen: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var run: AutomationRunID

  public init(id: Int, action: ActionID, run: AutomationRunID) {
    self.id = id
    self.action = action
    self.run = run
  }
}

/// Set an agent aside for a time.
public struct Snooze: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  /// Unix seconds of the time when the snooze ends. `nil` to snooze the agent until it needs the
  /// owner.
  public var until: Int?

  public init(id: Int, action: ActionID, agent: AgentID, until: Int? = nil) {
    self.id = id
    self.action = action
    self.agent = agent
    self.until = until
  }
}

/// End the snooze of an agent.
public struct Wake: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID

  public init(id: Int, action: ActionID, agent: AgentID) {
    self.id = id
    self.action = action
    self.agent = agent
  }
}

/// Archive an agent. Chasm stops its process, and the agent leaves the list.
public struct Archive: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID

  public init(id: Int, action: ActionID, agent: AgentID) {
    self.id = id
    self.action = action
    self.agent = agent
  }
}

/// Undo one `archive`.
public struct Unarchive: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  /// The action of the `archive` message to undo.
  public var archive: ActionID

  public init(id: Int, action: ActionID, agent: AgentID, archive: ActionID) {
    self.id = id
    self.action = action
    self.agent = agent
    self.archive = archive
  }
}

/// Give an agent's chat a title.
public struct Rename: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  /// At most 200 characters. An empty title brings back the title that the agent gave.
  public var title: String

  public init(id: Int, action: ActionID, agent: AgentID, title: String) {
    self.id = id
    self.action = action
    self.agent = agent
    self.title = title
  }
}

/// Choose the model of an agent, from its next turn on.
public struct SetModel: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  /// The `model` of an entry in `AgentSettings.models`.
  public var model: String

  public init(id: Int, action: ActionID, agent: AgentID, model: String) {
    self.id = id
    self.action = action
    self.agent = agent
    self.model = model
  }
}

/// Choose the reasoning effort of an agent, from its next turn on.
public struct SetEffort: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  /// One of the efforts of `AgentSettings.modelOfNextTurn`.
  public var effort: String

  public init(id: Int, action: ActionID, agent: AgentID, effort: String) {
    self.id = id
    self.action = action
    self.agent = agent
    self.effort = effort
  }
}

/// Choose the permission mode of an agent.
public struct SetMode: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  public var mode: PermissionMode

  public init(id: Int, action: ActionID, agent: AgentID, mode: PermissionMode) {
    self.id = id
    self.action = action
    self.agent = agent
    self.mode = mode
  }
}

/// Stop one background command or one subagent. It cannot continue.
public struct StopTask: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  public var task: TaskID

  public init(id: Int, action: ActionID, agent: AgentID, task: TaskID) {
    self.id = id
    self.action = action
    self.agent = agent
    self.task = task
  }
}

/// Ask for the models that a new agent can start with.
public struct LoadModels: Codable, Equatable, Sendable {
  public var id: Int
  public var project: ProjectID
  public var kind: AgentKind

  public init(id: Int, project: ProjectID, kind: AgentKind) {
    self.id = id
    self.project = project
    self.kind = kind
  }
}

/// Start a new agent.
public struct NewAgent: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var project: ProjectID
  public var kind: AgentKind
  public var place: AgentPlace
  /// The first prompt. Only for `worktree`, which needs it or `images`.
  public var text: String?
  /// From 1 to 10 images, or `nil`. Only for `worktree`.
  public var images: [ChatImage]?
  /// The `model` of an entry in `ModelList`, or `nil` for the agent's own default. Only for
  /// `worktree`.
  public var model: String?
  /// One of the efforts of the model, or `nil` for the agent's own default. Only for `worktree`.
  public var effort: String?

  public init(
    id: Int, action: ActionID, project: ProjectID, kind: AgentKind, place: AgentPlace,
    text: String? = nil, images: [ChatImage]? = nil, model: String? = nil, effort: String? = nil
  ) {
    self.id = id
    self.action = action
    self.project = project
    self.kind = kind
    self.place = place
    self.text = text
    self.images = images
    self.model = model
    self.effort = effort
  }
}

/// Continue the conversation of an agent in a new agent of another kind, in the same worktree.
/// The `agent` of the `Acknowledgement` is the new agent.
public struct HandOver: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var agent: AgentID
  public var to: AgentKind

  public init(id: Int, action: ActionID, agent: AgentID, to: AgentKind) {
    self.id = id
    self.action = action
    self.agent = agent
    self.to = to
  }
}

/// Change the setup of a new worktree.
public struct SetupChange: Codable, Equatable, Sendable {
  public var id: Int
  public var action: ActionID
  public var setup: SetupID
  /// The attempt that the owner sees. The server refuses the message when another one runs.
  public var attempt: AttemptID
  public var operation: SetupOperation

  public init(
    id: Int, action: ActionID, setup: SetupID, attempt: AttemptID, operation: SetupOperation
  ) {
    self.id = id
    self.action = action
    self.setup = setup
    self.attempt = attempt
    self.operation = operation
  }

  private enum CodingKeys: String, CodingKey {
    case id, action, setup, attempt
    case operation = "do"
  }
}

/// Set or cancel the server's manual keep-awake timer.
public struct SetAwake: Codable, Equatable, Sendable {
  public var id: Int
  /// How long to keep the Mac awake from now, in seconds. `0` cancels the manual timer.
  public var seconds: Int

  public init(id: Int, seconds: Int) {
    self.id = id
    self.seconds = seconds
  }
}

/// Register the device's APNs token and notification preferences.
public struct PushConfig: Codable, Equatable, Sendable {
  public var id: Int
  /// The APNs device token in lowercase hexadecimal. `nil` if push notifications are not registered.
  public var token: String?
  /// `true` when the app uses the APNs sandbox environment (debug builds).
  @OmittedWhenFalse public var sandbox: Bool
  /// `true` to send pushes even while the owner is active at the Mac.
  public var notifyAlways: Bool
  /// `true` to send pushes when an agent finishes, in addition to `needs you` pushes.
  public var notifyDone: Bool

  public init(
    id: Int, token: String? = nil, sandbox: Bool = false, notifyAlways: Bool, notifyDone: Bool
  ) {
    self.id = id
    self.token = token
    self.sandbox = sandbox
    self.notifyAlways = notifyAlways
    self.notifyDone = notifyDone
  }
}

/// Tell the server if the app is active on the screen.
public struct AppState: Codable, Equatable, Sendable {
  public var id: Int
  /// `true` while the app is active on the screen. `false` after it leaves the screen, also during the background grace period.
  public var active: Bool
  /// `true` when the user closed the app while it was running.
  @OmittedWhenFalse public var closed: Bool

  public init(id: Int, active: Bool, closed: Bool = false) {
    self.id = id
    self.active = active
    self.closed = closed
  }
}

/// Register the device for the Live Activity panel.
public struct LiveActivityConfig: Codable, Equatable, Sendable {
  public var id: Int
  /// The ActivityKit push-to-start token in lowercase hexadecimal. `nil` if iOS gave no token.
  public var token: String?
  /// `true` when the app uses the APNs sandbox environment (debug builds).
  @OmittedWhenFalse public var sandbox: Bool
  /// `true` when the Live Activity setting is on and iOS lets the app show Live Activities.
  public var enabled: Bool
  /// Whether the Live Activity panel is on the phone now. `nil` when the app does not report it (an
  /// older app).
  public var panelShown: Bool?

  public init(
    id: Int, token: String? = nil, sandbox: Bool = false, enabled: Bool, panelShown: Bool? = nil
  ) {
    self.id = id
    self.token = token
    self.sandbox = sandbox
    self.enabled = enabled
    self.panelShown = panelShown
  }
}

/// Open a dev server of an agent for a web view.
public struct OpenPreview: Codable, Equatable, Sendable {
  public var id: Int
  public var agent: AgentID
  public var port: Int

  public init(id: Int, agent: AgentID, port: Int) {
    self.id = id
    self.agent = agent
    self.port = port
  }
}

/// Ask for the files that changed in the worktree of an agent.
public struct LoadChanges: Codable, Equatable, Sendable {
  public var id: Int
  public var agent: AgentID
  public var scope: ChangesScope
  /// Only for the scope `turn`.
  public var turn: ChangesTurnID?

  public init(id: Int, agent: AgentID, scope: ChangesScope, turn: ChangesTurnID? = nil) {
    self.id = id
    self.agent = agent
    self.scope = scope
    self.turn = turn
  }
}

/// Ask for the diff of one file of `Changes`.
public struct LoadDiff: Codable, Equatable, Sendable {
  public var id: Int
  public var agent: AgentID
  public var scope: ChangesScope
  /// Only for the scope `turn`.
  public var turn: ChangesTurnID?
  public var path: String
  /// The `oldPath` of the file in `Changes`.
  public var oldPath: String?

  public init(
    id: Int, agent: AgentID, scope: ChangesScope, turn: ChangesTurnID? = nil, path: String,
    oldPath: String? = nil
  ) {
    self.id = id
    self.agent = agent
    self.scope = scope
    self.turn = turn
    self.path = path
    self.oldPath = oldPath
  }
}

/// A message from the phone. The encoder writes the `type` field.
public enum ClientMessage: Equatable, Sendable {
  case hello(Hello)
  case openChat(OpenChat)
  case closeChat(CloseChat)
  case loadOlder(LoadOlder)
  case openItem(OpenItem)
  case prompt(Prompt)
  case queued(QueuedChange)
  case approve(Approve)
  case deny(Deny)
  case answer(Answer)
  case interrupt(Interrupt)
  case markSeen(MarkSeen)
  case markAutomationSeen(MarkAutomationSeen)
  case snooze(Snooze)
  case wake(Wake)
  case archive(Archive)
  case unarchive(Unarchive)
  case rename(Rename)
  case setModel(SetModel)
  case setEffort(SetEffort)
  case setMode(SetMode)
  case stopTask(StopTask)
  case loadModels(LoadModels)
  case newAgent(NewAgent)
  case setup(SetupChange)
  case openPreview(OpenPreview)
  case loadChanges(LoadChanges)
  case loadDiff(LoadDiff)
  case setAwake(SetAwake)
  case pushConfig(PushConfig)
  case appState(AppState)
  case liveActivityConfig(LiveActivityConfig)
  case saveDraft(SaveDraft)
  case finishEdit(FinishEdit)
  case cancelEdit(CancelEdit)
  case search(Search)
  case loadHistory(LoadHistory)
  case loadPrompts(LoadPrompts)
  case findMessage(FindMessage)
  case restoreChat(RestoreChat)
  case continueChat(ContinueChat)
  case handOver(HandOver)
}

extension ClientMessage: Codable {
  private enum TypeKey: String, CodingKey { case type }

  /// Throws a `DecodingError` for an unknown `type`. Only the tests and the demo server decode
  /// client messages.
  public init(from decoder: any Decoder) throws {
    let container = try decoder.container(keyedBy: TypeKey.self)
    let type = try container.decode(String.self, forKey: .type)
    switch type {
    case "hello": self = .hello(try Hello(from: decoder))
    case "openChat": self = .openChat(try OpenChat(from: decoder))
    case "closeChat": self = .closeChat(try CloseChat(from: decoder))
    case "loadOlder": self = .loadOlder(try LoadOlder(from: decoder))
    case "openItem": self = .openItem(try OpenItem(from: decoder))
    case "prompt": self = .prompt(try Prompt(from: decoder))
    case "queued": self = .queued(try QueuedChange(from: decoder))
    case "approve": self = .approve(try Approve(from: decoder))
    case "deny": self = .deny(try Deny(from: decoder))
    case "answer": self = .answer(try Answer(from: decoder))
    case "interrupt": self = .interrupt(try Interrupt(from: decoder))
    case "markSeen": self = .markSeen(try MarkSeen(from: decoder))
    case "markAutomationSeen": self = .markAutomationSeen(try MarkAutomationSeen(from: decoder))
    case "snooze": self = .snooze(try Snooze(from: decoder))
    case "wake": self = .wake(try Wake(from: decoder))
    case "archive": self = .archive(try Archive(from: decoder))
    case "unarchive": self = .unarchive(try Unarchive(from: decoder))
    case "rename": self = .rename(try Rename(from: decoder))
    case "setModel": self = .setModel(try SetModel(from: decoder))
    case "setEffort": self = .setEffort(try SetEffort(from: decoder))
    case "setMode": self = .setMode(try SetMode(from: decoder))
    case "stopTask": self = .stopTask(try StopTask(from: decoder))
    case "loadModels": self = .loadModels(try LoadModels(from: decoder))
    case "newAgent": self = .newAgent(try NewAgent(from: decoder))
    case "setup": self = .setup(try SetupChange(from: decoder))
    case "openPreview": self = .openPreview(try OpenPreview(from: decoder))
    case "loadChanges": self = .loadChanges(try LoadChanges(from: decoder))
    case "loadDiff": self = .loadDiff(try LoadDiff(from: decoder))
    case "setAwake": self = .setAwake(try SetAwake(from: decoder))
    case "pushConfig": self = .pushConfig(try PushConfig(from: decoder))
    case "appState": self = .appState(try AppState(from: decoder))
    case "liveActivityConfig": self = .liveActivityConfig(try LiveActivityConfig(from: decoder))
    case "saveDraft": self = .saveDraft(try SaveDraft(from: decoder))
    case "finishEdit": self = .finishEdit(try FinishEdit(from: decoder))
    case "cancelEdit": self = .cancelEdit(try CancelEdit(from: decoder))
    case "search": self = .search(try Search(from: decoder))
    case "loadHistory": self = .loadHistory(try LoadHistory(from: decoder))
    case "loadPrompts": self = .loadPrompts(try LoadPrompts(from: decoder))
    case "findMessage": self = .findMessage(try FindMessage(from: decoder))
    case "restoreChat": self = .restoreChat(try RestoreChat(from: decoder))
    case "continueChat": self = .continueChat(try ContinueChat(from: decoder))
    case "handOver": self = .handOver(try HandOver(from: decoder))
    default:
      throw DecodingError.dataCorruptedError(
        forKey: .type, in: container, debugDescription: "Unknown type \(type)")
    }
  }

  public func encode(to encoder: any Encoder) throws {
    var container = encoder.container(keyedBy: TypeKey.self)
    switch self {
    case .hello(let m):
      try container.encode("hello", forKey: .type)
      try m.encode(to: encoder)
    case .openChat(let m):
      try container.encode("openChat", forKey: .type)
      try m.encode(to: encoder)
    case .closeChat(let m):
      try container.encode("closeChat", forKey: .type)
      try m.encode(to: encoder)
    case .loadOlder(let m):
      try container.encode("loadOlder", forKey: .type)
      try m.encode(to: encoder)
    case .openItem(let m):
      try container.encode("openItem", forKey: .type)
      try m.encode(to: encoder)
    case .prompt(let m):
      try container.encode("prompt", forKey: .type)
      try m.encode(to: encoder)
    case .queued(let m):
      try container.encode("queued", forKey: .type)
      try m.encode(to: encoder)
    case .approve(let m):
      try container.encode("approve", forKey: .type)
      try m.encode(to: encoder)
    case .deny(let m):
      try container.encode("deny", forKey: .type)
      try m.encode(to: encoder)
    case .answer(let m):
      try container.encode("answer", forKey: .type)
      try m.encode(to: encoder)
    case .interrupt(let m):
      try container.encode("interrupt", forKey: .type)
      try m.encode(to: encoder)
    case .markSeen(let m):
      try container.encode("markSeen", forKey: .type)
      try m.encode(to: encoder)
    case .markAutomationSeen(let m):
      try container.encode("markAutomationSeen", forKey: .type)
      try m.encode(to: encoder)
    case .snooze(let m):
      try container.encode("snooze", forKey: .type)
      try m.encode(to: encoder)
    case .wake(let m):
      try container.encode("wake", forKey: .type)
      try m.encode(to: encoder)
    case .archive(let m):
      try container.encode("archive", forKey: .type)
      try m.encode(to: encoder)
    case .unarchive(let m):
      try container.encode("unarchive", forKey: .type)
      try m.encode(to: encoder)
    case .rename(let m):
      try container.encode("rename", forKey: .type)
      try m.encode(to: encoder)
    case .setModel(let m):
      try container.encode("setModel", forKey: .type)
      try m.encode(to: encoder)
    case .setEffort(let m):
      try container.encode("setEffort", forKey: .type)
      try m.encode(to: encoder)
    case .setMode(let m):
      try container.encode("setMode", forKey: .type)
      try m.encode(to: encoder)
    case .stopTask(let m):
      try container.encode("stopTask", forKey: .type)
      try m.encode(to: encoder)
    case .loadModels(let m):
      try container.encode("loadModels", forKey: .type)
      try m.encode(to: encoder)
    case .newAgent(let m):
      try container.encode("newAgent", forKey: .type)
      try m.encode(to: encoder)
    case .setup(let m):
      try container.encode("setup", forKey: .type)
      try m.encode(to: encoder)
    case .openPreview(let m):
      try container.encode("openPreview", forKey: .type)
      try m.encode(to: encoder)
    case .loadChanges(let m):
      try container.encode("loadChanges", forKey: .type)
      try m.encode(to: encoder)
    case .loadDiff(let m):
      try container.encode("loadDiff", forKey: .type)
      try m.encode(to: encoder)
    case .setAwake(let m):
      try container.encode("setAwake", forKey: .type)
      try m.encode(to: encoder)
    case .pushConfig(let m):
      try container.encode("pushConfig", forKey: .type)
      try m.encode(to: encoder)
    case .appState(let m):
      try container.encode("appState", forKey: .type)
      try m.encode(to: encoder)
    case .liveActivityConfig(let m):
      try container.encode("liveActivityConfig", forKey: .type)
      try m.encode(to: encoder)
    case .saveDraft(let m):
      try container.encode("saveDraft", forKey: .type)
      try m.encode(to: encoder)
    case .finishEdit(let m):
      try container.encode("finishEdit", forKey: .type)
      try m.encode(to: encoder)
    case .cancelEdit(let m):
      try container.encode("cancelEdit", forKey: .type)
      try m.encode(to: encoder)
    case .search(let m):
      try container.encode("search", forKey: .type)
      try m.encode(to: encoder)
    case .loadHistory(let m):
      try container.encode("loadHistory", forKey: .type)
      try m.encode(to: encoder)
    case .loadPrompts(let m):
      try container.encode("loadPrompts", forKey: .type)
      try m.encode(to: encoder)
    case .findMessage(let m):
      try container.encode("findMessage", forKey: .type)
      try m.encode(to: encoder)
    case .restoreChat(let m):
      try container.encode("restoreChat", forKey: .type)
      try m.encode(to: encoder)
    case .continueChat(let m):
      try container.encode("continueChat", forKey: .type)
      try m.encode(to: encoder)
    case .handOver(let m):
      try container.encode("handOver", forKey: .type)
      try m.encode(to: encoder)
    }
  }
}
