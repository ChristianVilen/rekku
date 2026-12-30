import Foundation

/// The protocol version that this package implements.
public enum RekkuProtocol {
  public static let version = 2
}

/// A flag that the protocol leaves out of the JSON when it is `false`.
@propertyWrapper
public struct OmittedWhenFalse: Codable, Hashable, Sendable {
  public var wrappedValue: Bool

  public init(wrappedValue: Bool) { self.wrappedValue = wrappedValue }

  public init(from decoder: any Decoder) throws {
    wrappedValue = try decoder.singleValueContainer().decode(Bool.self)
  }

  public func encode(to encoder: any Encoder) throws {
    var container = encoder.singleValueContainer()
    try container.encode(wrappedValue)
  }
}

// The synthesized `Codable` code of a type calls these more specific overloads for its flags.
extension KeyedDecodingContainer {
  func decode(_ type: OmittedWhenFalse.Type, forKey key: Key) throws -> OmittedWhenFalse {
    try decodeIfPresent(type, forKey: key) ?? OmittedWhenFalse(wrappedValue: false)
  }
}

extension KeyedEncodingContainer {
  mutating func encode(_ value: OmittedWhenFalse, forKey key: Key) throws {
    if value.wrappedValue {
      try encode(true, forKey: key)
    }
  }
}

/// The status of an agent. An unknown value keeps its raw value, so the app can show it.
public enum AgentStatus: StringValue {
  case waiting, working, done, idle
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "waiting": self = .waiting
    case "working": self = .working
    case "done": self = .done
    case "idle": self = .idle
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .waiting: "waiting"
    case .working: "working"
    case .done: "done"
    case .idle: "idle"
    case .unknown(let value): value
    }
  }
}

/// Why an agent is waiting. The app shows an unknown reason like `other`.
public enum AgentReason: StringValue {
  case approval, question, turnFailed, runLost, rateLimited, signedOut, setupStopped, other
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "approval": self = .approval
    case "question": self = .question
    case "turnFailed": self = .turnFailed
    case "runLost": self = .runLost
    case "rateLimited": self = .rateLimited
    case "signedOut": self = .signedOut
    case "setupStopped": self = .setupStopped
    case "other": self = .other
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .approval: "approval"
    case .question: "question"
    case .turnFailed: "turnFailed"
    case .runLost: "runLost"
    case .rateLimited: "rateLimited"
    case .signedOut: "signedOut"
    case .setupStopped: "setupStopped"
    case .other: "other"
    case .unknown(let value): value
    }
  }
}

/// The program that an agent runs.
public enum AgentKind: StringValue {
  case claude, agy
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "claude": self = .claude
    case "agy": self = .agy
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .claude: "claude"
    case .agy: "agy"
    case .unknown(let value): value
    }
  }
}

/// Where a new agent starts.
public enum AgentPlace: StringValue {
  /// A new worktree, or the project's main checkout.
  case worktree, main
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "worktree": self = .worktree
    case "main": self = .main
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .worktree: "worktree"
    case .main: "main"
    case .unknown(let value): value
    }
  }
}

/// The state of a setup. The app shows an unknown state like `running`.
public enum SetupState: StringValue {
  case running, stopping, stopped
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "running": self = .running
    case "stopping": self = .stopping
    case "stopped": self = .stopped
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .running: "running"
    case .stopping: "stopping"
    case .stopped: "stopped"
    case .unknown(let value): value
    }
  }
}

/// The state of an automation run.
public enum AutomationState: StringValue {
  case asks, failed, changes, finding, working
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "asks": self = .asks
    case "failed": self = .failed
    case "changes": self = .changes
    case "finding": self = .finding
    case "working": self = .working
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .asks: "asks"
    case .failed: "failed"
    case .changes: "changes"
    case .finding: "finding"
    case .working: "working"
    case .unknown(let value): value
    }
  }
}

/// What a `setup` message does.
public enum SetupOperation: StringValue {
  case retry, skip, stop, dismiss
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "retry": self = .retry
    case "skip": self = .skip
    case "stop": self = .stop
    case "dismiss": self = .dismiss
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .retry: "retry"
    case .skip: "skip"
    case .stop: "stop"
    case .dismiss: "dismiss"
    case .unknown(let value): value
    }
  }
}

/// When a prompt reaches the agent.
public enum PromptMode: StringValue {
  case steer, queue
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "steer": self = .steer
    case "queue": self = .queue
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .steer: "steer"
    case .queue: "queue"
    case .unknown(let value): value
    }
  }
}

/// What a `queued` message does with a prompt.
public enum QueuedOperation: StringValue {
  case sendNow, remove, resend, discard
  /// Begin to edit the queued prompt.
  case edit
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "sendNow": self = .sendNow
    case "remove": self = .remove
    case "resend": self = .resend
    case "discard": self = .discard
    case "edit": self = .edit
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .sendNow: "sendNow"
    case .remove: "remove"
    case .resend: "resend"
    case .discard: "discard"
    case .edit: "edit"
    case .unknown(let value): value
    }
  }
}

/// The state of a prompt that the agent has not taken yet.
public enum QueuedState: StringValue {
  case queued, sending, unsure, failed
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "queued": self = .queued
    case "sending": self = .sending
    case "unsure": self = .unsure
    case "failed": self = .failed
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .queued: "queued"
    case .sending: "sending"
    case .unsure: "unsure"
    case .failed: "failed"
    case .unknown(let value): value
    }
  }
}

/// The state of the server's connection to Chasm.
public enum ChasmState: StringValue {
  case connected, connecting, outdated
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "connected": self = .connected
    case "connecting": self = .connecting
    case "outdated": self = .outdated
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .connected: "connected"
    case .connecting: "connecting"
    case .outdated: "outdated"
    case .unknown(let value): value
    }
  }
}

/// The kind of a chat item. The app shows an unknown kind as a `notice`.
public enum ItemKind: StringValue {
  case prompt, reply, reasoning, tool, subagent, plan, todos, notice
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "prompt": self = .prompt
    case "reply": self = .reply
    case "reasoning": self = .reasoning
    case "tool": self = .tool
    case "subagent": self = .subagent
    case "plan": self = .plan
    case "todos": self = .todos
    case "notice": self = .notice
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .prompt: "prompt"
    case .reply: "reply"
    case .reasoning: "reasoning"
    case .tool: "tool"
    case .subagent: "subagent"
    case .plan: "plan"
    case .todos: "todos"
    case .notice: "notice"
    case .unknown(let value): value
    }
  }
}

/// The state of a chat item.
public enum ItemState: StringValue {
  case running, complete, failed, interrupted
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "running": self = .running
    case "complete": self = .complete
    case "failed": self = .failed
    case "interrupted": self = .interrupted
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .running: "running"
    case .complete: "complete"
    case .failed: "failed"
    case .interrupted: "interrupted"
    case .unknown(let value): value
    }
  }
}

/// How to show the text of a section. The app shows an unknown format as `code`.
public enum SectionFormat: StringValue {
  case markdown, code, diff
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "markdown": self = .markdown
    case "code": self = .code
    case "diff": self = .diff
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .markdown: "markdown"
    case .code: "code"
    case .diff: "diff"
    case .unknown(let value): value
    }
  }
}

/// The kind of an open request. The app shows an unknown kind as `unsupported`.
public enum RequestKind: StringValue {
  case approval, question, unsupported
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "approval": self = .approval
    case "question": self = .question
    case "unsupported": self = .unsupported
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .approval: "approval"
    case .question: "question"
    case .unsupported: "unsupported"
    case .unknown(let value): value
    }
  }
}

/// The kind of a task that runs in the background. The app shows an unknown kind as `other`.
public enum TaskKind: StringValue {
  case command, subagent, other
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "command": self = .command
    case "subagent": self = .subagent
    case "other": self = .other
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .command: "command"
    case .subagent: "subagent"
    case .other: "other"
    case .unknown(let value): value
    }
  }
}

/// What an agent can do without asking. An unknown value is the agent's own name for a mode.
public enum PermissionMode: StringValue {
  case `default`, acceptEdits, plan, auto, bypass
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "default": self = .default
    case "acceptEdits": self = .acceptEdits
    case "plan": self = .plan
    case "auto": self = .auto
    case "bypass": self = .bypass
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .default: "default"
    case .acceptEdits: "acceptEdits"
    case .plan: "plan"
    case .auto: "auto"
    case .bypass: "bypass"
    case .unknown(let value): value
    }
  }
}

/// When an agent takes a setting that the owner chose. The app shows an unknown value as `nextTurn`.
public enum SettingTime: StringValue {
  case nextTurn
  /// The agent changes to it now.
  case soon
  /// The agent restarts after the running turn.
  case turnEnd
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "nextTurn": self = .nextTurn
    case "soon": self = .soon
    case "turnEnd": self = .turnEnd
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .nextTurn: "nextTurn"
    case .soon: "soon"
    case .turnEnd: "turnEnd"
    case .unknown(let value): value
    }
  }
}

/// What `loadChanges` and `loadDiff` compare.
public enum ChangesScope: StringValue {
  /// Everything since the base of the worktree, everything since the last commit, or one turn.
  case branch, uncommitted, turn
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "branch": self = .branch
    case "uncommitted": self = .uncommitted
    case "turn": self = .turn
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .branch: "branch"
    case .uncommitted: "uncommitted"
    case .turn: "turn"
    case .unknown(let value): value
    }
  }
}

/// How long a limit of a plan lasts. The app leaves out a window with an unknown value.
public enum UsageSpan: StringValue {
  case fiveHours, sevenDays
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "fiveHours": self = .fiveHours
    case "sevenDays": self = .sevenDays
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .fiveHours: "fiveHours"
    case .sevenDays: "sevenDays"
    case .unknown(let value): value
    }
  }
}

/// What happened to a file. The app shows an unknown value as `modified`.
public enum FileChange: StringValue {
  case added, modified, deleted, renamed, copied
  /// The kind of the file changed, for example from a file to a link.
  case type
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "added": self = .added
    case "modified": self = .modified
    case "deleted": self = .deleted
    case "renamed": self = .renamed
    case "copied": self = .copied
    case "type": self = .type
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .added: "added"
    case .modified: "modified"
    case .deleted: "deleted"
    case .renamed: "renamed"
    case .copied: "copied"
    case .type: "type"
    case .unknown(let value): value
    }
  }
}

/// What a `diff` message has. The app shows an unknown state as `tooLarge`.
public enum DiffState: StringValue {
  case text, binary, tooLarge
  /// The content is the same, for example after a rename.
  case unchanged
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "text": self = .text
    case "binary": self = .binary
    case "tooLarge": self = .tooLarge
    case "unchanged": self = .unchanged
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .text: "text"
    case .binary: "binary"
    case .tooLarge: "tooLarge"
    case .unchanged: "unchanged"
    case .unknown(let value): value
    }
  }
}

/// Where a found chat is. The app shows an unknown value like `past`.
public enum PastChatState: StringValue {
  /// In the agent list, archived, or only in the history.
  case open, archived, past
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "open": self = .open
    case "archived": self = .archived
    case "past": self = .past
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .open: "open"
    case .archived: "archived"
    case .past: "past"
    case .unknown(let value): value
    }
  }
}

/// Who wrote the message of a search result.
public enum SnippetAuthor: StringValue {
  case prompt, reply
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "prompt": self = .prompt
    case "reply": self = .reply
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .prompt: "prompt"
    case .reply: "reply"
    case .unknown(let value): value
    }
  }
}

/// The media type of an image.
public enum ImageType: StringValue {
  case jpeg, png, gif, webp
  case unknown(String)

  public init(rawValue: String) {
    switch rawValue {
    case "image/jpeg": self = .jpeg
    case "image/png": self = .png
    case "image/gif": self = .gif
    case "image/webp": self = .webp
    default: self = .unknown(rawValue)
    }
  }

  public var rawValue: String {
    switch self {
    case .jpeg: "image/jpeg"
    case .png: "image/png"
    case .gif: "image/gif"
    case .webp: "image/webp"
    case .unknown(let value): value
    }
  }
}

/// An error code. An unknown value stays usable, so the app can show it with its message.
public struct ErrorCode: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }

  public static let protocolVersion = ErrorCode(rawValue: "protocol_version")
  public static let badMessage = ErrorCode(rawValue: "bad_message")
  public static let pairCodeInvalid = ErrorCode(rawValue: "pair_code_invalid")
  public static let unknownAgent = ErrorCode(rawValue: "unknown_agent")
  public static let unknownProject = ErrorCode(rawValue: "unknown_project")
  public static let unknownItem = ErrorCode(rawValue: "unknown_item")
  public static let unknownImage = ErrorCode(rawValue: "unknown_image")
  public static let unknownPreview = ErrorCode(rawValue: "unknown_preview")
  public static let noOpenChat = ErrorCode(rawValue: "no_open_chat")
  public static let serverError = ErrorCode(rawValue: "server_error")
  public static let chasmUnavailable = ErrorCode(rawValue: "chasm_unavailable")
  public static let outdated = ErrorCode(rawValue: "outdated")
  public static let rejected = ErrorCode(rawValue: "rejected")
  /// The draft or the edit changed elsewhere since the `rev` that the phone gave.
  public static let draftConflict = ErrorCode(rawValue: "draft_conflict")
  /// The history of Chasm does not have the past chat.
  public static let unknownChat = ErrorCode(rawValue: "unknown_chat")
}
