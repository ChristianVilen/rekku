import Foundation

/// A string wrapper that encodes as the plain string.
protocol StringValue: RawRepresentable, Hashable, Codable, Sendable where RawValue == String {
  init(rawValue: String)
}

extension StringValue {
  public init(from decoder: any Decoder) throws {
    self.init(rawValue: try decoder.singleValueContainer().decode(String.self))
  }

  public func encode(to encoder: any Encoder) throws {
    var container = encoder.singleValueContainer()
    try container.encode(rawValue)
  }
}

/// The ID of an agent. The server chooses it, like the other IDs.
public struct AgentID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}

/// The ID of a project.
public struct ProjectID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}

/// The ID of the setup of a new worktree. For a setup from the phone, it is the action of its
/// `newAgent` message.
public struct SetupID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}

/// The ID of one try of a setup.
public struct AttemptID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}

/// The ID of a past chat in the history of Chasm. An open chat has one too, beside its `AgentID`.
public struct PastChatID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}

/// The ID of a chat item.
public struct ItemID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}

/// The ID of an image: the SHA-256 of its file in lowercase hexadecimal.
public struct ImageID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}

/// The ID of an attachment of a draft that the phone cannot show.
public struct FileID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}

/// The ID of an open request.
public struct RequestID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}

/// The ID of a turn.
public struct TurnID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}

/// The ID of a background command or a subagent that runs.
public struct TaskID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}

/// The ID of a turn in `Changes`. It is not a `TurnID`.
public struct ChangesTurnID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}

/// The ID of an automation.
public struct AutomationID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}

/// The ID of one run of an automation.
public struct AutomationRunID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}

/// The ULID that the phone makes at the time of a tap. Chasm runs each action one time. A queued
/// prompt is known by the action that sent it.
public struct ActionID: StringValue {
  public let rawValue: String
  public init(rawValue: String) { self.rawValue = rawValue }
}
