import Foundation
import RekkuProtocol
import os

private let logger = Logger(
  subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "connection")

/// Why a request to the server failed.
enum RequestFailure: LocalizedError {
  case server(ServerError)
  case timedOut
  case notConnected
  /// The app dropped the connection while the request waited for its answer, because the
  /// server did not answer.
  case connectionLost

  var errorDescription: String? {
    switch self {
    case .server(let error): error.message
    case .timedOut: "The server did not answer in time."
    case .notConnected: "There is no connection to the server."
    case .connectionLost: "The connection to the server was lost."
    }
  }
}

/// One socket to the server, with the state that must not outlive it: the requests that wait, the
/// order of the sends, and the pings. `ServerConnection` makes a new one for each try.
@MainActor
final class ServerSocket {
  /// Called one time, at the moment when the socket ends, for any reason.
  var onEnd: (() -> Void)?
  /// `true` when the app dropped the socket because the server did not answer.
  private(set) var isSilent = false

  private let transport: any ServerTransport
  private var isOpen = true
  private var nextRequestID = 1
  /// The requests without a final answer, by their number.
  private var pending: [Int: PendingRequest] = [:]
  /// Requests that wait for the transport, in the order of the calls.
  private var queue: [(id: Int, text: String)] = []
  private var sender: Task<Void, Never>?
  /// Drops the socket when the server does not answer: the connect deadline, then the pings.
  private var watchdog: Task<Void, Never>?
  /// The ping of `verifyAlive`.
  private var probe: Task<Void, Never>?
  /// When the last frame or pong arrived.
  private var lastSignOfLife = ContinuousClock.now

  init(transport: any ServerTransport) {
    self.transport = transport
  }

  // MARK: - Life of the socket

  /// Sends `hello` and waits for `welcome`.
  func connect(_ hello: Hello) async throws -> Welcome {
    watchdog = Task { [weak self] in await self?.dropUnlessWelcomed() }
    try await transport.send(Self.encode(.hello(hello)))
    while true {
      switch try await nextMessage() {
      case .welcome(let welcome):
        watchdog?.cancel()
        watchdog = Task { [weak self] in await self?.keepAlive() }
        return welcome
      case .error(let error): throw HandshakeError(message: error.message)
      default: continue
      }
    }
  }

  /// Waits for the next message that does not answer a request. The answers go to their requests.
  func receive() async throws -> ServerMessage {
    while true {
      do {
        let message = try await nextMessage()
        if !takeAnswer(message) { return message }
      } catch let error as DecodingError {
        logger.error("Ignored a message: \(error.localizedDescription, privacy: .public)")
      }
    }
  }

  /// Closes the socket. The requests that wait fail with `notConnected`.
  func close() {
    transport.close()
    end(failing: .notConnected)
  }

  /// Ends the socket at once, because the server does not answer. The requests that wait fail
  /// with `connectionLost`.
  private func drop() {
    guard isOpen else { return }
    isSilent = true
    transport.cancel()
    end(failing: .connectionLost)
  }

  private func end(failing failure: RequestFailure) {
    guard isOpen else { return }
    isOpen = false
    probe?.cancel()
    watchdog?.cancel()
    onEnd?()
    // A request that did not go out is dropped, not sent on the next socket. `ActionOutbox` sends
    // the actions again.
    for id in pending.keys { finishRequest(id, with: .failure(failure)) }
  }

  private func nextMessage() async throws -> ServerMessage {
    let text = try await transport.receive()
    lastSignOfLife = .now
    let message = try await Self.decode(text)
    // The socket can end while the text is decoded.
    guard isOpen else { throw RequestFailure.connectionLost }
    return message
  }

  // MARK: - Pings

  private static let connectTimeout: Duration = .seconds(10)
  private static let pingInterval: Duration = .seconds(10)
  private static let pongTimeout: Duration = .seconds(5)
  private static let probeTimeout: Duration = .milliseconds(1500)

  /// Sends one quick ping. Calls `onDead` when it fails, or when nothing arrives in time.
  func verifyAlive(onDead: @escaping @MainActor () -> Void) {
    probe?.cancel()
    let start = ContinuousClock.now
    probe = Task { [weak self, transport] in
      let ping = Task { [weak self] in
        do {
          try await transport.ping()
          guard let self, isOpen else { return }
          lastSignOfLife = .now
          logger.notice(
            "Socket verified alive (sinceLaunchMs=\(LaunchClock.elapsedMilliseconds(), privacy: .public))"
          )
        } catch {
          guard let self, !Task.isCancelled, isOpen else { return }
          logger.info("Wake ping failed. Reconnecting.")
          onDead()
        }
      }
      defer { ping.cancel() }
      try? await Task.sleep(for: Self.probeTimeout)
      guard let self, !Task.isCancelled, isOpen else { return }
      if lastSignOfLife < start {
        logger.info("Wake ping timed out. Reconnecting.")
        onDead()
      }
    }
  }

  /// Drops the socket when `welcome` does not arrive in time. A short
  /// `URLRequest.timeoutInterval` is no help: it is an idle timeout, and the documentation does
  /// not say that it stops after the upgrade, so it could also end a quiet socket.
  private func dropUnlessWelcomed() async {
    try? await Task.sleep(for: Self.connectTimeout)
    guard !Task.isCancelled else { return }
    logger.error("No welcome from the server in time. Dropping the socket.")
    drop()
  }

  /// Pings the server after `pingInterval` without a frame. Drops the socket when neither the
  /// pong nor another frame arrives within `pongTimeout` of the ping.
  private func keepAlive() async {
    while true {
      try? await Task.sleep(until: lastSignOfLife + Self.pingInterval)
      guard !Task.isCancelled, isOpen else { return }
      guard ContinuousClock.now >= lastSignOfLife + Self.pingInterval else { continue }

      #if DEBUG
        logger.debug("Ping")
      #endif
      let pingTime = ContinuousClock.now
      Task { [weak self, transport] in
        do {
          try await transport.ping()
        } catch {
          return
        }
        guard let self, isOpen else { return }
        lastSignOfLife = .now
      }
      try? await Task.sleep(for: Self.pongTimeout)
      guard !Task.isCancelled, isOpen else { return }
      guard lastSignOfLife >= pingTime else {
        logger.error("No pong from the server in time. Dropping the socket.")
        drop()
        return
      }
    }
  }

  // MARK: - Requests

  private struct PendingRequest {
    let continuation: CheckedContinuation<ServerMessage, any Error>
    /// What the request asked for. It arrives just before the `ok`.
    var content: ServerMessage?
  }

  /// Longer than `answerTimeout` in `server/internal/chasm/client.go` (10 seconds), so that the
  /// server's own answer about a slow Chasm arrives first.
  private static let requestTimeout: Duration = .seconds(12)
  /// For the first `loadModels` of a project, Chasm starts the agent's program.
  private static let modelsTimeout: Duration = .seconds(30)

  /// Queues a request and returns at once. The task waits for the `ok` with the same number, and
  /// throws `RequestFailure` or the error of the transport.
  func startRequest(
    _ makeMessage: @escaping (_ id: Int) -> ClientMessage
  ) -> Task<Void, any Error> {
    // Immediate, because the requests must go out in the order of these calls.
    Task.immediate { try await request(makeMessage) { _ in () } }
  }

  /// Like `startRequest`, for a request whose `ok` tells more.
  func startAction(
    _ makeMessage: @escaping (_ id: Int) -> ClientMessage
  ) -> Task<Acknowledgement, any Error> {
    Task.immediate { try await acknowledgement(of: makeMessage) }
  }

  /// Sends a message during app termination without waiting on the main actor. Returns `false`
  /// without calling `completion` if the socket is closed or encoding fails.
  func sendAndFlush(
    _ makeMessage: (_ id: Int) -> ClientMessage,
    completion: @escaping @Sendable () -> Void
  ) -> Bool {
    guard isOpen else { return false }
    let id = nextRequestID
    nextRequestID += 1
    guard let text = try? Self.encode(makeMessage(id)) else { return false }
    transport.sendAndFlush(text, completion: completion)
    return true
  }

  /// Saves a draft or an edit of a queued prompt. Returns the new revision.
  func saveDraft(_ makeMessage: (_ id: Int) -> ClientMessage) async throws -> Int? {
    try await acknowledgement(of: makeMessage).rev
  }

  private func acknowledgement(
    of makeMessage: (_ id: Int) -> ClientMessage
  ) async throws -> Acknowledgement {
    try await request(makeMessage) {
      if case .ok(let ok) = $0 { ok } else { nil }
    }
  }

  /// Gets the full content of one item of the open chat.
  func openItem(_ item: ItemID) async throws -> ItemDetail {
    try await request {
      .openItem(OpenItem(id: $0, item: item))
    } answer: {
      if case .itemDetail(let detail) = $0 { detail } else { nil }
    }
  }

  /// Opens a dev server of an agent for a web view.
  func openPreview(of agent: AgentID, port: Int) async throws -> PreviewAccess {
    try await request {
      .openPreview(OpenPreview(id: $0, agent: agent, port: port))
    } answer: {
      if case .preview(let preview) = $0 { preview } else { nil }
    }
  }

  /// Gets the files that changed in the worktree of an agent.
  func loadChanges(
    of agent: AgentID, scope: ChangesScope, turn: ChangesTurnID?
  ) async throws -> Changes {
    try await request {
      .loadChanges(LoadChanges(id: $0, agent: agent, scope: scope, turn: turn))
    } answer: {
      if case .changes(let changes) = $0 { changes } else { nil }
    }
  }

  /// Gets the diff of one file of `Changes`.
  func loadDiff(
    of agent: AgentID, scope: ChangesScope, turn: ChangesTurnID?, path: String, oldPath: String?
  ) async throws -> FileDiff {
    try await request {
      .loadDiff(
        LoadDiff(id: $0, agent: agent, scope: scope, turn: turn, path: path, oldPath: oldPath))
    } answer: {
      if case .diff(let diff) = $0 { diff } else { nil }
    }
  }

  /// Gets the models that a new agent can start with.
  func loadModels(of project: ProjectID, kind: AgentKind) async throws -> [AgentModel] {
    try await request(timeout: Self.modelsTimeout) {
      .loadModels(LoadModels(id: $0, project: project, kind: kind))
    } answer: {
      if case .models(let list) = $0 { list.models } else { nil }
    }
  }

  /// Searches the past chats. An empty query gives the latest ones.
  func search(_ query: String) async throws -> SearchResults {
    try await request {
      .search(Search(id: $0, query: query))
    } answer: {
      if case .searchResults(let results) = $0 { results } else { nil }
    }
  }

  /// Gets messages of a past chat.
  func loadHistory(of chat: PastChatID, before: Int?, until: Int?) async throws -> History {
    try await request {
      .loadHistory(LoadHistory(id: $0, chat: chat, before: before, until: until))
    } answer: {
      if case .history(let history) = $0 { history } else { nil }
    }
  }

  /// Gets the owner's prompts in the chat of an agent.
  func loadPrompts(of agent: AgentID, before: Int?) async throws -> PromptList {
    try await request {
      .loadPrompts(LoadPrompts(id: $0, agent: agent, before: before))
    } answer: {
      if case .prompts(let list) = $0 { list } else { nil }
    }
  }

  /// Gets the chat item of a message that a search found.
  func findMessage(_ message: FoundChatMessage) async throws -> FoundMessage {
    try await request {
      .findMessage(
        FindMessage(
          id: $0, agent: message.agent, chat: message.chat, message: message.message,
          find: message.find))
    } answer: {
      if case .found(let found) = $0 { found } else { nil }
    }
  }

  /// Queues a request before the first suspension, and waits for its `ok`. `readAnswer` gets the
  /// content that arrived before the `ok`, or else the `ok`, and returns `nil` for a wrong type.
  private func request<Answer>(
    timeout: Duration = requestTimeout,
    _ makeMessage: (_ id: Int) -> ClientMessage,
    answer readAnswer: (ServerMessage) -> Answer?
  ) async throws -> Answer {
    guard isOpen else { throw RequestFailure.notConnected }
    let id = nextRequestID
    nextRequestID += 1
    let text = try Self.encode(makeMessage(id))

    let message = try await withCheckedThrowingContinuation { continuation in
      pending[id] = PendingRequest(continuation: continuation)
      Task { [weak self] in
        try? await Task.sleep(for: timeout)
        self?.finishRequest(id, with: .failure(RequestFailure.timedOut))
      }
      queue.append((id, text))
      if sender == nil {
        sender = Task { await sendQueue() }
      }
    }
    guard let answer = readAnswer(message) else { throw RequestFailure.connectionLost }
    return answer
  }

  /// Sends the queued requests one at a time. Two sends that run at the same time could
  /// reach the socket in either order.
  private func sendQueue() async {
    while isOpen, !queue.isEmpty {
      let (id, text) = queue.removeFirst()
      do {
        try await transport.send(text)
      } catch {
        finishRequest(id, with: .failure(error))
      }
    }
    sender = nil
  }

  /// Returns `false` when the message does not answer a request.
  private func takeAnswer(_ message: ServerMessage) -> Bool {
    switch message {
    case .itemDetail(let detail): pending[detail.re]?.content = message
    case .preview(let preview): pending[preview.re]?.content = message
    case .changes(let changes): pending[changes.re]?.content = message
    case .diff(let diff): pending[diff.re]?.content = message
    case .models(let list): pending[list.re]?.content = message
    case .searchResults(let results): pending[results.re]?.content = message
    case .history(let history): pending[history.re]?.content = message
    case .prompts(let list): pending[list.re]?.content = message
    case .found(let found): pending[found.re]?.content = message
    case .ok(let ok):
      finishRequest(ok.re, with: .success(pending[ok.re]?.content ?? message))
    case .error(let error):
      guard let re = error.re else { return false }
      finishRequest(re, with: .failure(RequestFailure.server(error)))
    default:
      return false
    }
    return true
  }

  private func finishRequest(_ id: Int, with result: Result<ServerMessage, any Error>) {
    pending.removeValue(forKey: id)?.continuation.resume(with: result)
  }

  // MARK: - Helpers

  private struct HandshakeError: LocalizedError {
    let message: String
    var errorDescription: String? { message }
  }

  private static func encode(_ message: ClientMessage) throws -> String {
    String(decoding: try JSONEncoder().encode(message), as: UTF8.self)
  }

  /// Not on the main actor, because a `chat` message can have megabytes. `nextMessage` waits for
  /// each one, so the messages keep their order.
  @concurrent
  private nonisolated static func decode(_ text: String) async throws -> ServerMessage {
    try JSONDecoder().decode(ServerMessage.self, from: Data(text.utf8))
  }
}
