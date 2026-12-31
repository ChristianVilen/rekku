import Foundation

/// The answer to `hello`.
public struct Welcome: Codable, Equatable, Sendable {
  public var protocolVersion: Int
  public var server: String
  public var hostname: String
  /// The parts that a server of an older version does not have.
  public var features: [String]?

  public init(
    protocolVersion: Int = RekkuProtocol.version, server: String, hostname: String,
    features: [String]? = nil
  ) {
    self.protocolVersion = protocolVersion
    self.server = server
    self.hostname = hostname
    self.features = features
  }

  /// `true` when the server takes `search`, `loadHistory`, `loadPrompts`, `findMessage`,
  /// `restoreChat`, `continueChat`, and the `until` of `loadOlder`.
  public var hasSearch: Bool { features?.contains("search") ?? false }

  /// `true` when the server takes `handOver`.
  public var hasHandOver: Bool { features?.contains("handOver") ?? false }

  private enum CodingKeys: String, CodingKey {
    case protocolVersion = "protocol"
    case server, hostname, features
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

/// When the usage limit of an agent ends, and if the agent then continues on its own.
public struct UsageLimit: Codable, Equatable, Sendable {
  public var resetsAt: Int?
  @OmittedWhenFalse public var continues: Bool

  public init(resetsAt: Int? = nil, continues: Bool = false) {
    self.resetsAt = resetsAt
    self.continues = continues
  }

  public var resetsAtDate: Date? {
    resetsAt.map { Date(timeIntervalSince1970: TimeInterval($0)) }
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

  public var manualUntilDate: Date? {
    manualUntil.map { Date(timeIntervalSince1970: TimeInterval($0)) }
  }
}

/// The request with this `re` worked.
public struct Acknowledgement: Codable, Equatable, Sendable {
  public var re: Int
  /// The new revision after `saveDraft`.
  public var rev: Int?
  /// The agent of the chat after `continueChat`, or the new agent after `handOver`. `nil` when
  /// the server does not know it yet.
  public var agent: AgentID?

  public init(re: Int, rev: Int? = nil, agent: AgentID? = nil) {
    self.re = re
    self.rev = rev
    self.agent = agent
  }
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
  case compose(Compose)
  case settings(AgentSettings)
  case models(ModelList)
  case commands(CommandList)
  case preview(PreviewAccess)
  case changes(Changes)
  case diff(FileDiff)
  case searchResults(SearchResults)
  case history(History)
  case prompts(PromptList)
  case found(FoundMessage)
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
    case "compose": self = .compose(try Compose(from: decoder))
    case "settings": self = .settings(try AgentSettings(from: decoder))
    case "models": self = .models(try ModelList(from: decoder))
    case "commands": self = .commands(try CommandList(from: decoder))
    case "preview": self = .preview(try PreviewAccess(from: decoder))
    case "changes": self = .changes(try Changes(from: decoder))
    case "diff": self = .diff(try FileDiff(from: decoder))
    case "searchResults": self = .searchResults(try SearchResults(from: decoder))
    case "history": self = .history(try History(from: decoder))
    case "prompts": self = .prompts(try PromptList(from: decoder))
    case "found": self = .found(try FoundMessage(from: decoder))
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
    case .compose(let m):
      try container.encode("compose", forKey: .type)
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
    case .searchResults(let m):
      try container.encode("searchResults", forKey: .type)
      try m.encode(to: encoder)
    case .history(let m):
      try container.encode("history", forKey: .type)
      try m.encode(to: encoder)
    case .prompts(let m):
      try container.encode("prompts", forKey: .type)
      try m.encode(to: encoder)
    case .found(let m):
      try container.encode("found", forKey: .type)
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
