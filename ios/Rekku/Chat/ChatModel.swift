import Foundation
import Observation
import RekkuProtocol
import os

private let logger = Logger(subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "chat")

/// The live chat of one agent, and the actions that the owner can do in it.
///
/// After `open()`, the model follows the chat until `close()`, also over reconnects. The old
/// items stay until the server sends the chat again.
@MainActor
@Observable
final class ChatModel {
  let agent: AgentID
  @ObservationIgnored let compose: ComposeModel
  /// The draft of the chat, also while the compose box shows an edit of a queued prompt.
  var draft: ChatDraft { compose.draft.box }

  // MARK: Content

  /// The items in the order of the chat. This array changes only when items come, go, or move.
  /// A view that shows one item reads its `ChatItemModel`.
  private(set) var items: [ChatItemModel] = []
  /// `true` after the first `chat` message. Before that, an empty `items` means "loading".
  private(set) var hasLoaded = false
  /// `true` when the server has items before the first one.
  private(set) var hasOlder = false
  private(set) var isLoadingOlder = false
  /// `true` after `loadOlder` failed, until the next try or the next `chat`.
  private(set) var hasOlderFailed = false
  /// Why the chat did not open, for example because the agent does not exist any more. `nil` while
  /// this device archives the agent: then the chat closes, and the error would show for a moment.
  var problem: String? { actions.isArchiving(agent) ? nil : openProblem }
  private var openProblem: String?

  // MARK: State

  /// The running turn. `nil` when no turn runs.
  private(set) var turn: TurnID?
  private(set) var turnSince: Date?
  /// The open requests, oldest first.
  private(set) var requests: [OpenRequest] = []
  /// Goes up each time a request opens, changes, or closes. A hold of the mic compares it, to see
  /// also a request that came and went during the hold.
  @ObservationIgnored private(set) var requestChanges = 0
  /// The prompts that the agent has not taken yet, in the order in which they go out.
  private(set) var queued: [QueuedPrompt] = []
  /// Why the queue waits, ready to show.
  private(set) var queueNote: String?
  /// `true` when the queue stands still until the owner acts.
  private(set) var queueStuck = false
  /// The background commands and the subagents that run now, in the order in which they started.
  private(set) var tasks: [RunningTask] = []
  /// The tasks that the owner stopped, until they are gone.
  private var stoppingTasks: Set<TaskID> = []
  /// The slash commands and skills of the agent.
  private(set) var commands: [Command] = []
  let settings: AgentSettingsModel

  /// The image that fills the screen. Not in the row of the image, because the row can go away while
  /// the owner looks at it.
  var openImage: ChatImage?

  // MARK: Private state

  @ObservationIgnored private let connection: ServerConnection
  @ObservationIgnored private let actions: ActionOutbox
  @ObservationIgnored private var itemsByID: [ItemID: ChatItemModel] = [:]
  /// `true` between `openChat` and the `chat` that answers it. Until then, changes belong to an
  /// old stream.
  @ObservationIgnored private var waitsForChat = true
  @ObservationIgnored private var lastResync: ContinuousClock.Instant?
  @ObservationIgnored private var lastTurn: TurnID?
  /// The last turn that this chat marked as read. When the owner marks it unread on the Mac, the
  /// open chat does not undo that. The next time that the owner opens the chat, it can.
  @ObservationIgnored private var markedTurn: TurnID?
  @ObservationIgnored private var isUnread = false
  @ObservationIgnored private var isEndVisible = false
  @ObservationIgnored private var isAppActive = false

  private static let firstCount = 60
  /// The most items that the server accepts in `openChat`.
  private static let maxCount = 200

  init(
    agent: AgentID, connection: ServerConnection, actions: ActionOutbox, compose: ComposeModel
  ) {
    self.agent = agent
    self.connection = connection
    self.actions = actions
    self.compose = compose
    settings = AgentSettingsModel(agent: agent, actions: actions)
  }

  // MARK: - Follow the chat

  func open() {
    openProblem = nil
    connection.openChat(self)
  }

  func close() {
    compose.saveNow()
    connection.closeChat(self)
  }

  /// How many items to ask for. After a reconnect it covers the older items that the owner
  /// loaded, so the place on the screen does not go away.
  var openCount: Int {
    min(max(items.count, Self.firstCount), Self.maxCount)
  }

  /// Returns `false` when it did not start to load.
  @discardableResult
  func loadOlder() -> Bool {
    guard hasOlder, !isLoadingOlder, !waitsForChat else { return false }
    isLoadingOlder = true
    hasOlderFailed = false
    Task {
      do {
        try await connection.loadOlder()
      } catch {
        logger.error("loadOlder failed: \(error.localizedDescription, privacy: .public)")
        isLoadingOlder = false
        hasOlderFailed = true
      }
    }
    return true
  }

  /// Loads the full content of an item into its `detail`.
  func loadDetail(of model: ChatItemModel) {
    switch model.detail {
    case .loading, .loaded: return
    case .failed, nil: break
    }
    model.detail = .loading
    let asked = model.item
    Task {
      do {
        let detail = try await connection.openItem(model.id)
        // The item can change while the answer is on its way. The new item needs its own answer.
        guard model.item == asked else { return }
        model.detail = .loaded(sections: detail.sections, isCut: detail.cut)
      } catch {
        guard model.item == asked else { return }
        model.detail = .failed(error.localizedDescription)
      }
    }
  }

  // MARK: - Actions

  /// `false` without a connection to the server and to Chasm. Turn off the action buttons.
  var canAct: Bool { connection.isReady }

  /// Sends a prompt. With `steer`, it goes into the running turn. With `queue`, it waits for the
  /// turn to end. When no turn runs, both start a turn. Returns `false` when it did not take the
  /// prompt, for example because a request is open.
  @discardableResult
  func sendPrompt(_ content: PromptContent, mode: PromptMode = .steer) -> Bool {
    guard !content.isBlank, requests.isEmpty else { return false }
    actions.send(.prompt(content.trimmed, mode: mode), to: agent)
    compose.notice = nil
    saveClearedBox()
    return true
  }

  /// The box clears after the send, in the same turn of the main actor. The Mac must not keep the
  /// sent text as a draft.
  private func saveClearedBox() {
    Task { [compose] in compose.saveNow() }
  }

  func changeQueued(_ prompt: QueuedPrompt, _ operation: QueuedOperation) {
    let content = ActionContent.queued(prompt: prompt.prompt, operation: operation)
    guard !actions.isSending(content, to: agent) else { return }
    let sent = actions.send(content, to: agent)
    guard operation == .edit else { return }
    Task { [compose] in
      if await sent.value { compose.beginEdit(of: prompt.prompt) }
    }
  }

  /// Ends the edit of a queued prompt. The prompt stays as it was.
  func cancelEdit() {
    guard let edit = compose.cancelEdit() else { return }
    let sent = actions.send(.cancelEdit(edit), to: agent)
    Task { [compose] in
      if await !sent.value { compose.cancelDidFail(edit) }
    }
  }

  @discardableResult
  func approve(_ request: OpenRequest, always: Bool = false) -> Bool {
    closeRequest(request, with: .approve(request: request.request, always: always))
  }

  /// Refuses a request. The reason goes out only when the agent gets it.
  @discardableResult
  func deny(_ request: OpenRequest, reason: String? = nil) -> Bool {
    let reason = reason?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    return closeRequest(
      request,
      with: .deny(
        request: request.request,
        reason: request.takesReason && !reason.isEmpty ? reason : nil))
  }

  /// Answers the questions of a request, with one answer for each question.
  @discardableResult
  func answer(_ request: OpenRequest, with answers: [QuestionAnswer]) -> Bool {
    closeRequest(request, with: .answer(request: request.request, answers: answers))
  }

  /// `true` after a tap on a button of the request. Turn off its buttons.
  func isClosing(_ request: OpenRequest) -> Bool {
    actions.isClosing(request.request, of: agent)
  }

  /// Sends the content of the compose box as what its button said. Only a prompt can have
  /// attachments. Returns `false` when that is not possible any more. Then the content must stay in
  /// the box.
  func send(_ content: PromptContent, as meaning: ComposeMeaning, mode: PromptMode) -> Bool {
    switch meaning {
    case .prompt: sendPrompt(content, mode: mode)
    case .edit: compose.finishEdit()
    case .denyReason(let request): deny(request, reason: content.text)
    case .ownAnswer(let request):
      // With several choices, the own words go together with the options that the owner chose.
      answer(
        request,
        with: [
          QuestionAnswer(
            labels: draft.forms[request.request]?.answers.first?.labels ?? [], text: content.text)
        ])
    case .blocked: false
    }
  }

  /// Returns `false` when the request is not open any more, or already has an answer on its way.
  private func closeRequest(_ request: OpenRequest, with content: ActionContent) -> Bool {
    guard requests.contains(request), !isClosing(request) else { return false }
    actions.send(content, to: agent)
    saveClearedBox()
    return true
  }

  /// Stops a turn. Returns `false` when it did nothing, for example because another turn runs by
  /// now.
  @discardableResult
  func interrupt(_ turn: TurnID) -> Bool {
    guard turn == self.turn, !isInterrupting else { return false }
    actions.send(.interrupt(turn: turn), to: agent)
    return true
  }

  /// `true` when a tap on **Stop** can do something.
  var canInterrupt: Bool {
    canAct && turn != nil && !isInterrupting
  }

  var isInterrupting: Bool {
    guard let turn else { return false }
    return actions.isSending(.interrupt(turn: turn), to: agent)
  }

  /// How long a task can take to end after the server took the stop.
  private static let longestTaskStop: Duration = .seconds(10)

  func stop(_ task: RunningTask) {
    guard tasks.contains(where: { $0.task == task.task }),
      stoppingTasks.insert(task.task).inserted
    else { return }
    let sent = actions.send(.stopTask(task.task, title: task.title), to: agent)
    Task { [weak self] in
      if await sent.value { try? await Task.sleep(for: Self.longestTaskStop) }
      self?.stoppingTasks.remove(task.task)
    }
  }

  func isStopping(_ task: RunningTask) -> Bool {
    stoppingTasks.contains(task.task)
  }

  /// The actions of this agent that failed.
  var failures: [ActionOutbox.Entry] {
    let failures = actions.failures(of: agent)
    return settings.isSheetOpen
      ? failures.filter { $0.action.content?.isSetting != true } : failures
  }

  /// A prompt cannot go out while a request is open, and an answer needs its request.
  func canRetry(_ failure: ActionOutbox.Entry) -> Bool {
    if case .prompt = failure.action.content { return canAct && requests.isEmpty }
    guard failure.action.content?.request != nil else { return canAct }
    return canAct && openRequest(of: failure).map { !isClosing($0) } ?? false
  }

  func retry(_ failure: ActionOutbox.Entry) {
    guard canRetry(failure) else { return }
    if let request = openRequest(of: failure), let content = failure.action.content {
      _ = closeRequest(request, with: content)
    } else {
      actions.retry(failure.id)
    }
  }

  private func openRequest(of failure: ActionOutbox.Entry) -> OpenRequest? {
    requests.first { $0.request == failure.action.content?.request }
  }

  func dismiss(_ failure: ActionOutbox.Entry) {
    actions.dismiss(failure.id)
  }

  // MARK: - Read state

  /// The view reports here if the end of the chat is on the screen, and if the app is active.
  func setVisibility(isEndVisible: Bool, isAppActive: Bool) {
    self.isEndVisible = isEndVisible
    self.isAppActive = isAppActive
    markSeenIfRead()
  }

  private func markSeenIfRead() {
    guard isUnread, isEndVisible, isAppActive, !waitsForChat, canAct, let lastTurn,
      lastTurn != markedTurn
    else { return }
    markedTurn = lastTurn
    let sent = actions.send(.markSeen(turn: lastTurn), to: agent)
    Task { [weak self] in
      let worked = await sent.value
      guard let self, !worked, markedTurn == lastTurn else { return }
      markedTurn = nil
    }
  }

  // MARK: - Messages from the connection

  /// No more changes come until the next `chat`.
  func streamDidEnd() {
    waitsForChat = true
    isLoadingOlder = false
  }

  func didFail(_ message: String) {
    openProblem = message
  }

  func receive(_ message: ServerMessage) {
    switch message {
    case .chat(let chat) where chat.agent == agent:
      waitsForChat = false
      isLoadingOlder = false
      hasOlderFailed = false
      show(chat.items, keepingOthers: false)
      hasOlder = chat.older
      hasLoaded = true
      markSeenIfRead()
    case .chatOlder(let older) where older.agent == agent && !waitsForChat:
      isLoadingOlder = false
      show(older.items, keepingOthers: true)
      hasOlder = older.older
    case .chatUpdate(let update) where update.agent == agent && !waitsForChat:
      show(update.items, removing: update.removed ?? [], keepingOthers: true)
    case .chatText(let text) where text.agent == agent && !waitsForChat:
      if itemsByID[text.item]?.append(text.text, at: text.offset) != true {
        resync()
      }
    case .chatState(let state) where state.agent == agent:
      show(state)
    case .compose(let compose) where compose.agent == agent:
      self.compose.receive(compose)
    case .settings(let settings) where settings.agent == agent:
      self.settings.receive(settings)
    case .commands(let list) where list.agent == agent:
      if list.commands != commands { commands = list.commands }
    default:
      break
    }
  }

  private func show(
    _ newItems: [ChatItem], removing removed: [ItemID] = [], keepingOthers: Bool
  ) {
    var models = keepingOthers ? itemsByID : [:]
    var listChanged = !keepingOthers
    for id in removed where models.removeValue(forKey: id) != nil {
      listChanged = true
    }
    for item in newItems {
      // The same object for the same item, so its row keeps its state.
      if let model = itemsByID[item.id] {
        if model.replace(with: item) { listChanged = true }
        models[item.id] = model
      } else {
        models[item.id] = ChatItemModel(item)
        listChanged = true
      }
    }
    itemsByID = models
    if listChanged {
      items = models.values.sorted { $0.item.pos < $1.item.pos }
    }
  }

  private func show(_ state: ChatState) {
    if state.turn != turn { turn = state.turn }
    let since = state.turnSince.map { Date(timeIntervalSince1970: TimeInterval($0)) }
    if since != turnSince { turnSince = since }
    if state.requests != requests {
      requests = state.requests
      requestChanges += 1
    }
    draft.updateForms(for: requests) { actions.isClosing($0, of: agent) }
    if state.queued != queued { queued = state.queued }
    compose.receive(queued)
    if state.queueNote != queueNote { queueNote = state.queueNote }
    if state.queueStuck != queueStuck { queueStuck = state.queueStuck }
    let tasks = state.tasks ?? []
    if tasks != self.tasks { self.tasks = tasks }
    lastTurn = state.lastTurn
    isUnread = state.unread
    markSeenIfRead()
  }

  /// Opens the chat again, because streamed text did not fit. At most one time in 2 seconds, so
  /// that a fault on the server cannot make a fast loop.
  private func resync() {
    logger.error("Streamed text does not fit. Opening the chat again.")
    waitsForChat = true
    let now = ContinuousClock.now
    let wait = lastResync.map { max(.zero, $0 + .seconds(2) - now) } ?? .zero
    lastResync = now + wait
    Task {
      if wait > .zero { try? await Task.sleep(for: wait) }
      guard connection.isFollowing(self) else { return }
      connection.openChat(self)
    }
  }
}
