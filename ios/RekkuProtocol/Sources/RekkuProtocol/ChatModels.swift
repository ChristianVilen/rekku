import Foundation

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

public struct QuestionOption: Codable, Equatable, Sendable {
  public var label: String
  public var description: String?

  public init(label: String, description: String? = nil) {
    self.label = label
    self.description = description
  }
}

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
  /// `true` when the owner can begin to edit it.
  @OmittedWhenFalse public var editable: Bool

  public var id: ActionID { prompt }

  public init(
    prompt: ActionID, text: String, images: [ChatImage]? = nil, mode: PromptMode,
    state: QueuedState, editable: Bool = false
  ) {
    self.prompt = prompt
    self.text = text
    self.images = images
    self.mode = mode
    self.state = state
    self.editable = editable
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
  /// Why the queue waits, ready to show.
  public var queueNote: String?
  /// `true` when the queue stands still until the owner acts.
  @OmittedWhenFalse public var queueStuck: Bool

  public init(
    agent: AgentID, turn: TurnID? = nil, turnSince: Int? = nil, lastTurn: TurnID? = nil,
    unread: Bool = false, requests: [OpenRequest], queued: [QueuedPrompt],
    tasks: [RunningTask]? = nil, queueNote: String? = nil, queueStuck: Bool = false
  ) {
    self.agent = agent
    self.turn = turn
    self.turnSince = turnSince
    self.lastTurn = lastTurn
    self.unread = unread
    self.requests = requests
    self.queued = queued
    self.tasks = tasks
    self.queueNote = queueNote
    self.queueStuck = queueStuck
  }
}

/// An attachment of a draft that the phone cannot show.
public struct DraftFile: Codable, Equatable, Identifiable, Sendable {
  public var file: FileID
  /// Ready to show.
  public var name: String

  public var id: FileID { file }

  public init(file: FileID, name: String) {
    self.file = file
    self.name = name
  }
}

/// The unsent text of a chat or of an edit, with its attachments.
public struct Draft: Codable, Equatable, Sendable {
  public var rev: Int
  public var text: String
  public var images: [ChatImage]?
  public var files: [DraftFile]?

  public init(rev: Int, text: String, images: [ChatImage]? = nil, files: [DraftFile]? = nil) {
    self.rev = rev
    self.text = text
    self.images = images
    self.files = files
  }
}

/// The open edit of a queued prompt.
public struct QueuedEdit: Codable, Equatable, Sendable {
  public var edit: ActionID
  public var prompt: ActionID
  /// `true` when the prompt waits for the edit.
  @OmittedWhenFalse public var holds: Bool
  public var draft: Draft

  public init(edit: ActionID, prompt: ActionID, holds: Bool = false, draft: Draft) {
    self.edit = edit
    self.prompt = prompt
    self.holds = holds
    self.draft = draft
  }
}

/// The unsent text of the open chat. It comes after the chat opens, and each time that `draft` or
/// `edit` changes.
public struct Compose: Codable, Equatable, Sendable {
  public var agent: AgentID
  public var draft: Draft?
  public var edit: QueuedEdit?

  public init(agent: AgentID, draft: Draft? = nil, edit: QueuedEdit? = nil) {
    self.agent = agent
    self.draft = draft
    self.edit = edit
  }
}
