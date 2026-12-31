import Foundation
import Observation
import RekkuProtocol
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "connection")

enum ConnectionState: Equatable {
  /// Not started, or stopped while the app is in the background.
  case idle
  case connecting
  case connected
  /// The last try failed. The connection tries again after a short wait.
  case failed(String)
  /// The server does not accept this device any more. Pair again.
  case unauthorized
}

/// Keeps a socket to the server open, and tries again after each failure. It keeps the latest agent
/// list, sends requests, and passes the messages of the open chat to its `ChatModel`.
@MainActor
@Observable
final class ServerConnection {
  private(set) var state: ConnectionState = .idle {
    didSet { updateDisplayState() }
  }
  /// The state for the UI. It shows `.connecting` and `.failed` only after
  /// `displayGraceDuration`, so that a fast reconnect shows nothing.
  private(set) var displayState: ConnectionState = .idle
  /// The name of the Mac, from `welcome`.
  private(set) var hostname: String?
  /// The version of the Mac server, from `welcome`.
  private(set) var serverVersion: String?
  /// `true` when the server can search past chats and find the prompts of a chat, from `welcome`.
  private(set) var hasSearch = false
  /// `true` when the server can hand an agent over to another kind, from `welcome`.
  private(set) var hasHandOver = false
  /// How many times the server sent `welcome`. A new number means a new socket.
  private(set) var welcomeCount = 0
  /// The server's connection to Chasm. `nil` until the first `chasm` message.
  private(set) var chasm: Chasm?
  /// The agents, grouped for the list, without the snoozed ones. `nil` until the first `agents`
  /// message.
  private(set) var agentProjects: [AgentProject]?
  /// The agents that the owner snoozed, in the order of the server.
  private(set) var snoozedAgents: [Agent] = []
  /// The projects in which the owner can start an agent, in the order of the server.
  private(set) var projects: [Project] = []
  /// The setups of new worktrees that run or stopped, the oldest first.
  private(set) var setups: [Setup] = []
  /// The automation runs, in the order of the server.
  private(set) var automations: [AutomationRun] = []
  /// The keep-awake state of the Mac. `nil` until the first `awake` message.
  private(set) var awake: Awake?
  /// How much of the owner's plans is used. It has only windows that did not end yet, and only plans
  /// that have such a window.
  private(set) var plans: [PlanUsage] = []
  private var agentsByID: [AgentID: Agent] = [:]

  /// `true` when an action can reach Chasm. Buttons that send an action are off without it.
  var isReady: Bool {
    state == .connected && chasm?.state == .connected
  }

  func agent(for id: AgentID) -> Agent? {
    agentsByID[id] ?? automations.first(where: { $0.chat?.agent == id })?.chat
  }

  /// All agents of the list, in its order. Each shows one time.
  var listedAgents: [Agent] {
    let agents = (agentProjects?.agents ?? []) + snoozedAgents
    return agents + automations.compactMap(\.chat).filter { agentsByID[$0.agent] == nil }
  }

  func automation(for agent: AgentID) -> AutomationRun? {
    automations.first { $0.chat?.agent == agent }
  }

  /// The limits of the plan that agents of this kind use.
  func usage(of kind: AgentKind) -> PlanUsage? {
    plans.first { $0.kind == kind }
  }

  /// The branches of `project` when another project has the same name, as far as it has agents.
  func repeatedProjectDetail(for project: Project) -> String? {
    guard projects.count(where: { $0.name == project.name }) > 1 else { return nil }
    let agents = ((agentProjects?.agents ?? []) + snoozedAgents).filter {
      $0.projectId == project.project
    }
    guard let group = AgentProject.projects(for: agents).first, !group.branchList.isEmpty else {
      return nil
    }
    return group.branchList
  }

  /// The agent that this action started.
  func agent(startedBy action: ActionID) -> Agent? {
    agentsByID.values.first { $0.startedBy == action }
  }

  /// Waits until the agent `known` is in the list, or the one that `action` started if `known` is
  /// `nil`. The server can answer an action before that. Returns `nil` only when the task is
  /// cancelled.
  func waitForAgent(_ known: AgentID?, startedBy action: ActionID) async -> Agent? {
    let agents = Observations { @MainActor in
      if let known { self.agent(for: known) } else { self.agent(startedBy: action) }
    }
    for await case let agent? in agents { return agent }
    return nil
  }

  func setup(of agent: AgentID) -> Setup? {
    setups.first { $0.agent == agent }
  }

  /// The setups whose agent is not in the agent list. A setup can name its agent up to a second
  /// before the agent is there.
  var setupsWithoutAgent: [Setup] {
    setups.filter { $0.agent.flatMap(agent(for:)) == nil }
  }

  /// The agent whose chat this connection follows.
  var openAgent: AgentID? { chat?.agent }

  func isFollowing(_ chat: ChatModel) -> Bool {
    self.chat === chat
  }

  /// Called each time a connection completes its `hello`/`welcome` handshake.
  @ObservationIgnored var onConnected: (() -> Void)?
  /// Called after each `agents` and each `setups` message.
  @ObservationIgnored var onAgentsChanged: (() -> Void)?

  @ObservationIgnored private let makeTransport: @MainActor () async throws -> any ServerTransport
  /// The socket of this try, until it ends.
  @ObservationIgnored private var socket: ServerSocket?
  @ObservationIgnored private var runTask: Task<Void, Never>?
  /// The chats on the screen, the latest last. When the window becomes wide, SwiftUI can open a
  /// second screen of the same chat for a moment.
  @ObservationIgnored private var openChats: [OpenChatReference] = []
  /// The chat that this connection follows.
  private var chat: ChatModel? { openChats.last { $0.chat != nil }?.chat }
  /// Counts the `openChat` messages and the closed chats, so that a late failure of an older
  /// one does nothing.
  @ObservationIgnored private var chatGeneration = 0
  @ObservationIgnored private var displayStateTask: Task<Void, Never>?
  /// Waits for the end of the next window in `plans`.
  @ObservationIgnored private var usageTask: Task<Void, Never>?

  init(makeTransport: @escaping @MainActor () async throws -> any ServerTransport) {
    self.makeTransport = makeTransport
  }

  // MARK: - Connection

  /// Connects, and connects again after each failure, until `disconnect()`.
  func connect() {
    guard runTask == nil else { return }
    runTask = Task { await run() }
  }

  /// Connects when idle, tries again at once after a failure, and probes an open socket.
  func resume() {
    switch state {
    case .idle:
      connect()
    case .failed:
      reconnect()
    case .connected:
      verifyAlive()
    case .connecting, .unauthorized:
      break
    }
  }

  func disconnect() {
    runTask?.cancel()
    runTask = nil
    socket?.close()
    if state != .unauthorized { state = .idle }
  }

  /// Drops the socket and connects again at once, for example after a network change.
  func reconnect() {
    guard runTask != nil else { return }
    disconnect()
    connect()
  }

  /// After a time without network, connects again at once, because an earlier try can hang. When
  /// only the interfaces changed, it probes an open socket and leaves a running try alone.
  func networkDidChange(regainedConnectivity: Bool) {
    if regainedConnectivity {
      if runTask != nil {
        reconnect()
      } else {
        connect()
      }
      return
    }
    resume()
  }

  /// Sends one quick ping, for example when the app returns to the foreground on a socket that
  /// stayed open during the background grace period. If the ping fails or gets no answer in time,
  /// reconnects at once.
  func verifyAlive() {
    guard let socket else {
      reconnect()
      return
    }
    socket.verifyAlive { [weak self] in self?.reconnect() }
  }

  private static let displayGraceDuration: Duration = .milliseconds(500)

  private func updateDisplayState() {
    switch state {
    case .idle, .connected, .unauthorized:
      displayStateTask?.cancel()
      displayStateTask = nil
      if displayState != state { displayState = state }
    case .connecting, .failed:
      // Once reconnect chrome is visible, reflect subsequent state changes immediately.
      if displayState != .idle, displayState != .connected {
        displayStateTask?.cancel()
        displayStateTask = nil
        if displayState != state { displayState = state }
        return
      }
      guard displayStateTask == nil else { return }
      displayStateTask = Task { [weak self] in
        try? await Task.sleep(for: Self.displayGraceDuration)
        guard let self, !Task.isCancelled else { return }
        self.displayStateTask = nil
        if self.displayState != self.state {
          self.displayState = self.state
        }
      }
    }
  }

  private static let retryDelays: [Duration] = [.seconds(1), .seconds(2), .seconds(5)]

  private func run() async {
    var failures = 0
    while !Task.isCancelled {
      state = .connecting
      do {
        try await runSocket()
      } catch is Unauthorized {
        guard !Task.isCancelled else { return }
        state = .unauthorized
        runTask = nil
        return
      } catch {
        guard !Task.isCancelled else { return }
        if state == .connected { failures = 0 }
        logger.error("Connection failed: \(error.localizedDescription, privacy: .public)")
        state = .failed(Self.describe(error))
      }
      try? await Task.sleep(for: Self.retryDelays[min(failures, Self.retryDelays.count - 1)])
      failures += 1
    }
  }

  private func runSocket() async throws {
    let socket = ServerSocket(transport: try await makeTransport())
    defer { socket.close() }
    try Task.checkCancellation()
    self.socket = socket
    socket.onEnd = { [weak self] in
      self?.socket = nil
      self?.chat?.streamDidEnd()
    }

    do {
      let welcome = try await socket.connect(Hello(app: Self.appVersion))
      try Task.checkCancellation()
      hostname = welcome.hostname
      serverVersion = welcome.server
      hasSearch = welcome.hasSearch
      hasHandOver = welcome.hasHandOver
      state = .connected
      welcomeCount += 1
      logger.notice(
        "Socket connected (sinceLaunchMs=\(LaunchClock.elapsedMilliseconds(), privacy: .public))")
      onConnected?()
      sendOpenChat()
      while true {
        let message = try await socket.receive()
        try Task.checkCancellation()
        handle(message)
      }
    } catch {
      // A cancelled socket fails with a cancellation error, which does not tell why.
      throw socket.isSilent ? ServerSilent() : error
    }
  }

  private func handle(_ message: ServerMessage) {
    switch message {
    case .chasm(let state):
      if state != chasm { chasm = state }
    case .agents(let list):
      let byID = Dictionary(
        list.agents.map { ($0.agent, $0) }, uniquingKeysWith: { _, latest in latest })
      if byID != agentsByID { agentsByID = byID }
      let projects = AgentProject.projects(for: list.agents.filter { !$0.snoozed })
      if projects != agentProjects { agentProjects = projects }
      let snoozed = list.agents.filter(\.snoozed)
      if snoozed != snoozedAgents { snoozedAgents = snoozed }
      onAgentsChanged?()
    case .projects(let list):
      if list.projects != projects { projects = list.projects }
    case .automations(let list):
      if list.automations != automations { automations = list.automations }
      onAgentsChanged?()
    case .setups(let list):
      if list.setups != setups { setups = list.setups }
      onAgentsChanged?()
    case .awake(let state):
      if state != awake { awake = state }
    case .usage(let usage):
      show(usage.plans)
    case .chat, .chatOlder, .chatUpdate, .chatText, .chatState, .compose, .settings, .commands:
      chat?.receive(message)
    case .error(let error):
      logger.error(
        "Server error \(error.code.rawValue, privacy: .public): \(error.message, privacy: .public)"
      )
      // An error that answers no request means that the server cannot follow the open chat.
      if let chat { fail(chat, message: error.message) }
    case .welcome, .ok, .itemDetail, .preview, .changes, .diff, .models, .searchResults, .history,
      .prompts, .found, .unknown:
      break
    }
  }

  /// Leaves out the windows that ended, now and again each time when the next one ends.
  private func show(_ latest: [PlanUsage]) {
    let current = latest.compactMap { plan in
      var plan = plan
      plan.windows.removeAll { $0.span.name == nil || $0.endsDate <= .now }
      return plan.windows.isEmpty ? nil : plan
    }
    if current != plans { plans = current }
    usageTask?.cancel()
    guard let end = current.flatMap(\.windows).map(\.endsDate).min() else { return }
    usageTask = Task { [weak self] in
      try? await Task.sleep(for: .seconds(end.timeIntervalSinceNow))
      guard let self, !Task.isCancelled else { return }
      show(plans)
    }
  }

  // MARK: - Requests

  private func connectedSocket() throws -> ServerSocket {
    guard state == .connected, let socket else { throw RequestFailure.notConnected }
    return socket
  }

  private func startRequest(
    _ makeMessage: @escaping (_ id: Int) -> ClientMessage
  ) -> Task<Void, any Error> {
    do {
      return try connectedSocket().startRequest(makeMessage)
    } catch {
      return Task { throw error }
    }
  }

  /// Sends one action one time. Use `ActionOutbox`, which also sends it again.
  func send(_ action: IdentifiedAction) -> Task<Acknowledgement, any Error> {
    do {
      return try connectedSocket().startAction { action.message(number: $0) }
    } catch {
      return Task { throw error }
    }
  }

  /// Sends `saveDraft` or `finishEdit` one time. Use `SharedDraft`, which also sends it again.
  /// Returns the new revision, or `nil` when the edit has ended.
  func saveDraft(_ makeMessage: (_ id: Int) -> ClientMessage) async throws -> Int? {
    try await connectedSocket().saveDraft(makeMessage)
  }

  /// Opens a dev server of an agent for a web view.
  func openPreview(of agent: AgentID, port: Int) async throws -> PreviewAccess {
    try await connectedSocket().openPreview(of: agent, port: port)
  }

  /// Gets the files that changed in the worktree of an agent.
  func loadChanges(of agent: AgentID, _ choice: ChangesChoice) async throws -> Changes {
    try await connectedSocket().loadChanges(of: agent, scope: choice.scope, turn: choice.turn)
  }

  /// Gets the diff of a file that `loadChanges` with the same choice gave.
  func loadDiff(
    of agent: AgentID, _ choice: ChangesChoice, file: ChangedFile
  ) async throws -> FileDiff {
    try await connectedSocket().loadDiff(
      of: agent, scope: choice.scope, turn: choice.turn, path: file.path, oldPath: file.oldPath)
  }

  /// Gets the models that a new agent can start with.
  func loadModels(of project: ProjectID, kind: AgentKind) async throws -> [AgentModel] {
    try await connectedSocket().loadModels(of: project, kind: kind)
  }

  /// Searches the past chats of all profiles. An empty query gives the latest ones.
  func search(_ query: String) async throws -> SearchResults {
    try await connectedSocket().search(query)
  }

  /// Gets messages of a past chat before the position `before`, or its newest ones. They can stop
  /// before the position `until`.
  func loadHistory(of chat: PastChatID, before: Int?, until: Int?) async throws -> History {
    try await connectedSocket().loadHistory(of: chat, before: before, until: until)
  }

  /// Gets the owner's prompts in the chat of an agent.
  func loadPrompts(of agent: AgentID, before: Int?) async throws -> PromptList {
    try await connectedSocket().loadPrompts(of: agent, before: before)
  }

  /// Gets the chat item of a message that a search found.
  func findMessage(_ message: FoundChatMessage) async throws -> FoundMessage {
    try await connectedSocket().findMessage(message)
  }

  func setAwake(seconds: Int) -> Task<Void, any Error> {
    startRequest { .setAwake(SetAwake(id: $0, seconds: seconds)) }
  }

  @discardableResult
  func sendPushConfig(
    token: String?, sandbox: Bool, notifyAlways: Bool, notifyDone: Bool
  ) -> Task<Void, any Error> {
    startRequest {
      .pushConfig(
        PushConfig(
          id: $0, token: token, sandbox: sandbox, notifyAlways: notifyAlways,
          notifyDone: notifyDone))
    }
  }

  @discardableResult
  func sendAppState(active: Bool) -> Task<Void, any Error> {
    startRequest { .appState(AppState(id: $0, active: active)) }
  }

  /// Sends `appState(active: false, closed: true)` during app termination without waiting on
  /// the main actor. Returns `false` without calling `completion` if not connected.
  func sendAppClosedOnTerminate(completion: @escaping @Sendable () -> Void) -> Bool {
    guard state == .connected, let socket else { return false }
    return socket.sendAndFlush(
      { .appState(AppState(id: $0, active: false, closed: true)) }, completion: completion)
  }

  @discardableResult
  func sendLiveActivityConfig(
    token: String?, sandbox: Bool, enabled: Bool, panelShown: Bool
  ) -> Task<Void, any Error> {
    startRequest {
      .liveActivityConfig(
        LiveActivityConfig(
          id: $0, token: token, sandbox: sandbox, enabled: enabled, panelShown: panelShown))
    }
  }

  // MARK: - The open chat

  private static let reopenDelay: Duration = .seconds(2)

  /// Follows one chat, in place of the chat before. Sends `openChat` now when connected, and
  /// again after each reconnect.
  func openChat(_ chat: ChatModel) {
    forget(chat)
    openChats.append(OpenChatReference(chat: chat))
    sendOpenChat()
  }

  /// Stops following `chat`, and follows the one before it if that is still on the screen.
  func closeChat(_ chat: ChatModel) {
    let wasFollowing = isFollowing(chat)
    forget(chat)
    guard wasFollowing else { return }
    guard self.chat == nil else {
      sendOpenChat()
      return
    }
    chatGeneration += 1
    guard state == .connected else { return }
    let task = startRequest { .closeChat(CloseChat(id: $0)) }
    Task {
      do {
        try await task.value
      } catch {
        logger.error("closeChat failed: \(error.localizedDescription, privacy: .public)")
      }
    }
  }

  /// Asks for the items before the oldest item. They arrive with `chatOlder`, and can stop before the
  /// position `until`.
  func loadOlder(until: Int?) async throws {
    try await startRequest { .loadOlder(LoadOlder(id: $0, until: until)) }.value
  }

  /// Gets the full content of one item of the open chat.
  func openItem(_ item: ItemID) async throws -> ItemDetail {
    try await connectedSocket().openItem(item)
  }

  private func fail(_ chat: ChatModel, message: String) {
    chat.didFail(message)
    forget(chat)
    if self.chat != nil { sendOpenChat() }
  }

  private func forget(_ chat: ChatModel) {
    openChats.removeAll { $0.chat == nil || $0.chat === chat }
  }

  private func sendOpenChat() {
    chatGeneration += 1
    guard let chat, state == .connected else { return }
    let generation = chatGeneration
    chat.streamDidEnd()
    let task = startRequest {
      .openChat(OpenChat(id: $0, agent: chat.agent, count: chat.openCount))
    }
    Task { [weak self, weak chat] in
      do {
        try await task.value
      } catch {
        guard let self, let chat, chatGeneration == generation else { return }
        if case RequestFailure.server(let error) = error, error.code != .chasmUnavailable {
          fail(chat, message: error.message)
          return
        }
        logger.error("openChat failed: \(error.localizedDescription, privacy: .public)")
        try? await Task.sleep(for: Self.reopenDelay)
        guard chatGeneration == generation else { return }
        sendOpenChat()
      }
    }
  }

  // MARK: - Helpers

  private struct OpenChatReference {
    weak var chat: ChatModel?
  }

  private struct ServerSilent: LocalizedError {
    var errorDescription: String? { "The server does not answer." }
  }

  private static let appVersion: String = {
    let info = Bundle.main.infoDictionary
    let version = info?["CFBundleShortVersionString"] as? String ?? "?"
    let build = info?["CFBundleVersion"] as? String ?? "?"
    return "\(version) (\(build))"
  }()

  private static func describe(_ error: any Error) -> String {
    guard let refused = error as? UpgradeRefused else { return error.localizedDescription }
    if refused.status == 403 {
      return "The Mac does not accept the Tailscale login of this device."
    }
    return "The server answered with HTTP status \(refused.status)."
  }
}
