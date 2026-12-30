import Foundation
import RekkuProtocol

/// An action of the owner, with what it is for. Like `ActionContent`, it has no request number and
/// no action ID, so the app can send the same content again.
enum OutgoingAction: Equatable, Sendable {
  case agent(AgentID, ActionContent)
  case newAgent(NewAgentRequest)
  case setup(SetupAction)
  case markAutomationSeen(run: AutomationRunID)
  case openPastChat(PastChatAction)

  /// The agent in whose chat the action belongs.
  var agent: AgentID? {
    switch self {
    case .agent(let agent, _): agent
    case .newAgent, .markAutomationSeen, .openPastChat: nil
    case .setup(let action): action.agent
    }
  }

  /// What the action makes an agent do. `nil` when it is not for an agent.
  var content: ActionContent? {
    if case .agent(_, let content) = self { content } else { nil }
  }

  /// `true` when the agent list shows the failure. The chat of the agent shows the others, and the
  /// sheet **New agent** shows those of a new agent.
  var isListAction: Bool {
    switch self {
    case .agent(_, let content): content.isListAction
    case .newAgent, .markAutomationSeen: false
    case .setup(let action): action.agent == nil
    case .openPastChat: true
    }
  }

  var isUnarchive: Bool {
    if case .agent(_, .unarchive) = self { true } else { false }
  }

  /// The past chat that the action opens.
  var pastChat: PastChatID? {
    if case .openPastChat(let action) = self { action.chat } else { nil }
  }

  /// The title of what is not in the list as an agent.
  var title: String? {
    switch self {
    case .agent(_, let content): content.agentTitle
    case .newAgent(let request): request.projectName
    case .setup(let action): action.title
    case .markAutomationSeen: nil
    case .openPastChat(let action): action.title
    }
  }

  /// `true` when this action makes an earlier failure pointless.
  func replacesFailure(of other: OutgoingAction) -> Bool {
    switch (self, other) {
    case (.agent(let agent, let content), .agent(let otherAgent, let otherContent)):
      agent == otherAgent && content.replacesFailure(of: otherContent)
    case (.setup(let action), .setup(let otherAction)):
      action.setup == otherAction.setup
    case (.markAutomationSeen(let run), .markAutomationSeen(let otherRun)):
      run == otherRun
    case (.openPastChat(let action), .openPastChat(let otherAction)):
      action.chat == otherAction.chat
    default: false
    }
  }

  /// What the owner wrote or added for the agent.
  var ownContent: PromptContent? {
    switch self {
    case .agent(_, let content): content.ownContent
    case .newAgent(let request): request.prompt
    case .setup, .markAutomationSeen, .openPastChat: nil
    }
  }

  /// `false` when the screen offers the same action in another place.
  var canTryAgain: Bool {
    switch self {
    case .agent(_, let content): content.canTryAgain
    // The card of the setup has the button, and it knows the attempt that runs now.
    case .newAgent, .setup, .markAutomationSeen: false
    case .openPastChat: true
    }
  }

  /// What the action does, for a card that says that it failed.
  var summary: String {
    switch self {
    case .agent(_, let content): content.summary
    case .newAgent: String(localized: "New agent")
    case .setup(let action): action.summary
    case .markAutomationSeen: String(localized: "Mark as read")
    case .openPastChat(let action): action.operation.name
    }
  }

  func message(id: Int, action: ActionID) -> ClientMessage {
    switch self {
    case .agent(let agent, let content): content.message(id: id, action: action, agent: agent)
    case .newAgent(let request): .newAgent(request.message(id: id, action: action))
    case .setup(let change):
      .setup(
        SetupChange(
          id: id, action: action, setup: change.setup, attempt: change.attempt,
          operation: change.operation))
    case .markAutomationSeen(let run):
      .markAutomationSeen(MarkAutomationSeen(id: id, action: action, run: run))
    case .openPastChat(let open):
      switch open.operation {
      case .restore(let agent): .restoreChat(RestoreChat(id: id, action: action, agent: agent))
      case .continueChat:
        .continueChat(ContinueChat(id: id, action: action, chat: open.chat))
      }
    }
  }
}

/// Makes a chat that a search found live again.
struct PastChatAction: Equatable, Sendable {
  enum Operation: Equatable, Sendable {
    /// Brings an archived agent back to the list.
    case restore(AgentID)
    /// Starts a new agent with a chat of the history.
    case continueChat

    var name: String {
      switch self {
      case .restore: String(localized: "Restore")
      case .continueChat: String(localized: "Continue")
      }
    }
  }

  let chat: PastChatID
  /// Only for the texts of the app.
  let title: String
  let operation: Operation
}

/// One tap of the owner. `ActionOutbox` and `BackgroundActionSender` can send it again and again,
/// because Chasm runs an action ID only one time.
struct IdentifiedAction: Identifiable, Equatable, Sendable {
  let id = ActionID.makeULID()
  let action: OutgoingAction

  /// `number` is the number of the request on its socket.
  func message(number: Int) -> ClientMessage { action.message(id: number, action: id) }
}

extension ActionOutcome {
  /// The outcome of an action that ended with `error`. When the answer is not from the server, the
  /// action must go again.
  init(of error: any Error) {
    if case RequestFailure.server(let refusal) = error {
      self.init(refusal: refusal.code, message: refusal.message)
    } else {
      self = .tryAgain
    }
  }
}

/// The agent that the owner wants to start.
struct NewAgentRequest: Equatable, Sendable {
  let project: ProjectID
  let projectName: String
  let kind: AgentKind
  let place: AgentPlace
  let prompt: PromptContent
  /// `nil` for the agent's own default, also for the effort.
  let model: AgentModel?
  let effort: String?

  /// In the main checkout, the settings and the prompt go out as actions of their own when the
  /// agent is there.
  var sendsPromptLater: Bool { place != .worktree }

  /// The settings that go out before the prompt when `sendsPromptLater`.
  var settings: [ActionContent] {
    [
      model.map { .setModel($0.model, name: $0.name) },
      effort.map { .setEffort($0) },
    ].compactMap(\.self)
  }

  func message(id: Int, action: ActionID) -> NewAgent {
    guard !sendsPromptLater else {
      return NewAgent(id: id, action: action, project: project, kind: kind, place: place)
    }
    return NewAgent(
      id: id, action: action, project: project, kind: kind, place: place,
      text: prompt.text.isEmpty ? nil : prompt.text,
      images: prompt.images.isEmpty ? nil : prompt.images, model: model?.model, effort: effort)
  }
}

/// A change of the setup of a new worktree.
struct SetupAction: Equatable, Sendable {
  let setup: SetupID
  let attempt: AttemptID
  let agent: AgentID?
  /// Only for the texts of the app.
  let title: String
  let operation: SetupOperation

  init(_ operation: SetupOperation, _ setup: Setup) {
    self.setup = setup.setup
    attempt = setup.attempt
    agent = setup.agent
    title = setup.title
    self.operation = operation
  }

  var summary: String {
    switch operation {
    case .retry: String(localized: "Try the setup again")
    case .skip: String(localized: "Skip the step of the setup")
    case .stop: String(localized: "Stop the setup")
    case .dismiss: String(localized: "Remove the setup")
    case .unknown: String(localized: "Change the setup")
    }
  }
}

extension Setup {
  /// The branch, or what the setup makes when it has no branch yet.
  var title: String {
    guard let branch, !branch.isEmpty else { return String(localized: "New worktree") }
    return branch
  }
}
