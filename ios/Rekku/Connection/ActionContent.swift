import Foundation
import RekkuProtocol

/// What an action makes an agent do. It has no request number and no action ID, so the app can
/// send the same content again.
enum ActionContent: Equatable, Sendable {
  case prompt(PromptContent, mode: PromptMode)
  case queued(prompt: ActionID, operation: QueuedOperation)
  case cancelEdit(ActionID)
  case approve(request: RequestID, always: Bool)
  case deny(request: RequestID, reason: String?)
  case answer(request: RequestID, answers: [QuestionAnswer])
  case interrupt(turn: TurnID)
  case markSeen(turn: TurnID)
  /// Without `until`, the agent sleeps until it needs the owner.
  case snooze(until: Date?)
  case wake
  /// `title` is only for the texts of the app, because an archived agent is not in the list.
  case archive(title: String)
  case unarchive(archive: ActionID, title: String)
  /// An empty `title` brings back the title that the agent gave.
  case rename(title: String)
  /// `name` is only for the texts of the app.
  case setModel(String, name: String)
  case setEffort(String)
  case setMode(PermissionMode)
  /// `title` is only for the texts of the app.
  case stopTask(TaskID, title: String)
  /// Send it with `HandOverModel`, which also opens the new chat. `place` is where the owner tapped,
  /// and the failure shows there.
  case handOver(to: AgentKind, place: HandOverPlace)

  enum HandOverPlace: Equatable, Sendable {
    case chat, list
  }

  /// The open request that this action closes.
  var request: RequestID? {
    switch self {
    case .approve(let request, _), .deny(let request, _), .answer(let request, _): request
    case .prompt, .queued, .cancelEdit, .interrupt, .markSeen, .snooze, .wake, .archive, .unarchive,
      .rename, .setModel, .setEffort, .setMode, .stopTask, .handOver:
      nil
    }
  }

  /// `true` for the model, the effort, and the mode.
  var isSetting: Bool {
    switch self {
    case .setModel, .setEffort, .setMode: true
    default: false
    }
  }

  /// `true` when the action must wait for the ones before it of the same agent. A prompt must run
  /// with the settings that the owner chose before it.
  var keepsOrder: Bool {
    if case .prompt = self { true } else { isSetting }
  }

  /// `true` when the task of `ActionOutbox.send` must end with `false` after an `outdated` answer: a
  /// prompt waits for the setting, or `HandOverModel` waits for the new agent. For the other actions,
  /// `ActionOutbox.drop` decides if the owner sees a failure.
  var failsWhenOutdated: Bool {
    if case .handOver = self { true } else { isSetting }
  }

  /// `true` for an action of the agent list. The list shows its failure, because the chat of the
  /// agent can be closed.
  var isListAction: Bool {
    switch self {
    case .snooze, .wake, .archive, .unarchive, .rename: true
    case .handOver(_, let place): place == .list
    case .prompt, .queued, .cancelEdit, .approve, .deny, .answer, .interrupt, .markSeen, .setModel,
      .setEffort, .setMode, .stopTask:
      false
    }
  }

  /// The title of an agent that is not in the list any more.
  var agentTitle: String? {
    switch self {
    case .archive(let title), .unarchive(_, let title): title
    default: nil
    }
  }

  /// `true` when this action makes an earlier failure of the same agent pointless.
  func replacesFailure(of other: ActionContent) -> Bool {
    switch (self, other) {
    case (.snooze, .snooze), (.snooze, .wake), (.wake, .snooze), (.wake, .wake),
      (.archive, .archive), (.unarchive, .unarchive), (.rename, .rename),
      (.setModel, .setModel), (.setEffort, .setEffort), (.setMode, .setMode),
      (.handOver, .handOver):
      return true
    case (.stopTask(let task, _), .stopTask(let otherTask, _)):
      return task == otherTask
    default:
      // An answer to a request, except when the failed one has text that this one does not have.
      guard let request, request == other.request else { return false }
      return other.ownContent == nil || other.ownContent == ownContent
    }
  }

  /// What the owner wrote or added for the agent. A failure card can put it back in the compose
  /// box, so a new title is not here.
  var ownContent: PromptContent? {
    switch self {
    case .prompt(let content, _): return content
    case .deny(_, let reason): return reason.map { PromptContent(text: $0) }
    case .answer(_, let answers):
      let texts = answers.compactMap(\.text)
      return texts.isEmpty ? nil : PromptContent(text: texts.joined(separator: "\n"))
    case .queued, .cancelEdit, .approve, .interrupt, .markSeen, .snooze, .wake, .archive,
      .unarchive, .rename, .setModel, .setEffort, .setMode, .stopTask, .handOver:
      return nil
    }
  }

  /// `false` when the request card offers the same action again. A second button for it could send
  /// an old **Allow** against a new **Deny**. Also `false` when the time of a snooze is over, and for
  /// a handover, because `ActionOutbox.retry` sends only the action, and the new chat would not open.
  var canTryAgain: Bool {
    switch self {
    case .approve, .deny(_, reason: nil), .handOver: false
    case .snooze(let until?): until > .now
    case .prompt, .queued, .cancelEdit, .deny, .answer, .interrupt, .markSeen, .snooze, .wake,
      .archive, .unarchive, .rename, .setModel, .setEffort, .setMode, .stopTask:
      true
    }
  }

  /// What the action does, for a card that says that it failed.
  var summary: String {
    switch self {
    case .prompt: return String(localized: "Send the prompt")
    case .queued(_, let operation):
      switch operation {
      case .sendNow: return String(localized: "Send the queued prompt now")
      case .resend: return String(localized: "Send the queued prompt again")
      case .remove, .discard: return String(localized: "Remove the queued prompt")
      case .edit: return String(localized: "Edit the queued prompt")
      case .unknown: return String(localized: "Change the queued prompt")
      }
    case .cancelEdit: return String(localized: "Cancel the edit")
    case .approve(_, let always):
      return always ? String(localized: "Always allow") : String(localized: "Allow")
    case .deny: return String(localized: "Deny")
    case .answer(_, let answers):
      let labels = answers.flatMap(\.labels)
      return labels.isEmpty
        ? String(localized: "Answer")
        : String(localized: "Answer: \(labels.formatted(.list(type: .and)))")
    case .interrupt: return String(localized: "Stop the turn")
    case .markSeen: return String(localized: "Mark as read")
    case .snooze: return String(localized: "Snooze")
    case .wake: return String(localized: "Wake")
    case .archive: return String(localized: "Archive")
    case .unarchive: return String(localized: "Undo the archive")
    case .rename(let title):
      return title.isEmpty
        ? String(localized: "Use the agent's own title")
        : String(localized: "Rename to \(title)")
    case .setModel(_, let name): return String(localized: "Change the model to \(name)")
    case .setEffort(let effort):
      return String(localized: "Change the effort to \(EffortName.text(for: effort))")
    case .setMode(let mode): return String(localized: "Change the mode to \(mode.name)")
    case .stopTask(_, let title): return String(localized: "Stop the task \(title)")
    case .handOver(let kind, .chat): return String(localized: "Continue in \(kind.displayName)")
    case .handOver(let kind, .list): return String(localized: "Hand over to \(kind.displayName)")
    }
  }

  func message(id: Int, action: ActionID, agent: AgentID) -> ClientMessage {
    switch self {
    case .prompt(let content, let mode):
      .prompt(
        Prompt(
          id: id, action: action, agent: agent, text: content.text, mode: mode,
          images: content.images.isEmpty ? nil : content.images,
          files: content.files.isEmpty ? nil : content.files.map(\.file)))
    case .queued(let prompt, let operation):
      .queued(
        QueuedChange(id: id, action: action, agent: agent, prompt: prompt, operation: operation))
    case .cancelEdit(let edit):
      .cancelEdit(CancelEdit(id: id, action: action, agent: agent, edit: edit))
    case .approve(let request, let always):
      .approve(Approve(id: id, action: action, agent: agent, request: request, always: always))
    case .deny(let request, let reason):
      .deny(Deny(id: id, action: action, agent: agent, request: request, reason: reason))
    case .answer(let request, let answers):
      .answer(Answer(id: id, action: action, agent: agent, request: request, answers: answers))
    case .interrupt(let turn):
      .interrupt(Interrupt(id: id, action: action, agent: agent, turn: turn))
    case .markSeen(let turn):
      .markSeen(MarkSeen(id: id, action: action, agent: agent, turn: turn))
    case .snooze(let until):
      .snooze(
        Snooze(
          id: id, action: action, agent: agent,
          until: until.map { Int($0.timeIntervalSince1970) }))
    case .wake:
      .wake(Wake(id: id, action: action, agent: agent))
    case .archive:
      .archive(Archive(id: id, action: action, agent: agent))
    case .unarchive(let archive, _):
      .unarchive(Unarchive(id: id, action: action, agent: agent, archive: archive))
    case .rename(let title):
      .rename(Rename(id: id, action: action, agent: agent, title: title))
    case .setModel(let model, _):
      .setModel(SetModel(id: id, action: action, agent: agent, model: model))
    case .setEffort(let effort):
      .setEffort(SetEffort(id: id, action: action, agent: agent, effort: effort))
    case .setMode(let mode):
      .setMode(SetMode(id: id, action: action, agent: agent, mode: mode))
    case .stopTask(let task, _):
      .stopTask(StopTask(id: id, action: action, agent: agent, task: task))
    case .handOver(let kind, _):
      .handOver(HandOver(id: id, action: action, agent: agent, to: kind))
    }
  }
}

extension ActionID {
  private static let crockfordDigits = Array("0123456789ABCDEFGHJKMNPQRSTVWXYZ")

  /// A new ULID: 48 bits of Unix time in milliseconds, then 80 random bits.
  static func makeULID(at date: Date = .now) -> ActionID {
    let milliseconds = UInt64(max(0, date.timeIntervalSince1970 * 1000))
    let time = (0..<10).reversed().map { index in
      crockfordDigits[Int((milliseconds >> (UInt64(index) * 5)) & 31)]
    }
    let random = (0..<16).map { _ in crockfordDigits[Int.random(in: 0..<32)] }
    return ActionID(rawValue: String(time + random))
  }
}
