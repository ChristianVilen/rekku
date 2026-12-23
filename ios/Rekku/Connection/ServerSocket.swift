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
  private var replies: [Int: Reply] = [:]
  /// The content of `openItem` requests. It arrives just before their `ok`.
  private var itemDetails: [Int: ItemDetail] = [:]
  /// The answers to `openPreview` requests. They also arrive just before their `ok`.
  private var previews: [Int: PreviewAccess] = [:]
  /// The answers to `loadChanges` and `loadDiff` requests, also just before their `ok`.
  private var changes: [Int: Changes] = [:]
  private var diffs: [Int: FileDiff] = [:]
  /// The answers to `loadModels` requests, also just before their `ok`.
  private var models: [Int: ModelList] = [:]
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
    let waiting = replies
    replies.removeAll()
    for case .waiting(let continuation?) in waiting.values {
      continuation.resume(throwing: failure)
    }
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

  private enum Reply {
    /// Queued or sent, with no answer yet. The continuation is `nil` until the caller waits.
    case waiting(CheckedContinuation<Void, any Error>?)
    /// The answer came before the caller waited.
    case finished(Result<Void, any Error>)
  }

  /// Longer than `answerTimeout` in `server/internal/chasm/client.go` (10 seconds), so that the
  /// server's own answer about a slow Chasm arrives first.
  private static let requestTimeout: Duration = .seconds(12)
  /// For the first `loadModels` of a project, Chasm starts the agent's program.
  private static let modelsTimeout: Duration = .seconds(30)

  /// Queues a request and returns at once. The task waits for the `ok` with the same number, and
  /// throws `RequestFailure` or the error of the transport.
  func startRequest(_ makeMessage: (_ id: Int) -> ClientMessage) -> Task<Void, any Error> {
    do {
      let id = try enqueue(makeMessage)
      return Task { try await reply(to: id) }
    } catch {
      return Task { throw error }
    }
  }

  /// Gets the full content of one item of the open chat.
  func openItem(_ item: ItemID) async throws -> ItemDetail {
    let id = try enqueue { .openItem(OpenItem(id: $0, item: item)) }
    defer { itemDetails[id] = nil }
    try await reply(to: id)
    guard let detail = itemDetails[id] else { throw RequestFailure.connectionLost }
    return detail
  }

  /// Opens a dev server of an agent for a web view.
  func openPreview(of agent: AgentID, port: Int) async throws -> PreviewAccess {
    let id = try enqueue { .openPreview(OpenPreview(id: $0, agent: agent, port: port)) }
    defer { previews[id] = nil }
    try await reply(to: id)
    guard let preview = previews[id] else { throw RequestFailure.connectionLost }
    return preview
  }

  /// Gets the files that changed in the worktree of an agent.
  func loadChanges(
    of agent: AgentID, scope: ChangesScope, turn: ChangesTurnID?
  ) async throws -> Changes {
    let id = try enqueue {
      .loadChanges(LoadChanges(id: $0, agent: agent, scope: scope, turn: turn))
    }
    defer { changes[id] = nil }
    try await reply(to: id)
    guard let answer = changes[id] else { throw RequestFailure.connectionLost }
    return answer
  }

  /// Gets the diff of one file of `Changes`.
  func loadDiff(
    of agent: AgentID, scope: ChangesScope, turn: ChangesTurnID?, path: String, oldPath: String?
  ) async throws -> FileDiff {
    let id = try enqueue {
      .loadDiff(
        LoadDiff(id: $0, agent: agent, scope: scope, turn: turn, path: path, oldPath: oldPath))
    }
    defer { diffs[id] = nil }
    try await reply(to: id)
    guard let diff = diffs[id] else { throw RequestFailure.connectionLost }
    return diff
  }

  /// Gets the models that a new agent can start with.
  func loadModels(of project: ProjectID, kind: AgentKind) async throws -> [AgentModel] {
    let id = try enqueue(timeout: Self.modelsTimeout) {
      .loadModels(LoadModels(id: $0, project: project, kind: kind))
    }
    defer { models[id] = nil }
    try await reply(to: id)
    guard let answer = models[id] else { throw RequestFailure.connectionLost }
    return answer.models
  }

  /// Queues a request and returns its number at once. Requests go to the transport in the order
  /// of these calls.
  private func enqueue(
    timeout: Duration = requestTimeout, _ makeMessage: (_ id: Int) -> ClientMessage
  ) throws -> Int {
    guard isOpen else { throw RequestFailure.notConnected }
    let id = nextRequestID
    nextRequestID += 1
    let text = try Self.encode(makeMessage(id))

    // Register before the send: the answer can arrive while the send is in progress.
    replies[id] = .waiting(nil)
    Task { [weak self] in
      try? await Task.sleep(for: timeout)
      self?.finishRequest(id, with: .failure(RequestFailure.timedOut))
    }
    queue.append((id, text))
    if sender == nil {
      sender = Task { await sendQueue() }
    }
    return id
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

  private func reply(to id: Int) async throws {
    try await withCheckedThrowingContinuation {
      (continuation: CheckedContinuation<Void, any Error>) in
      switch replies.removeValue(forKey: id) {
      case .finished(let result): continuation.resume(with: result)
      case .waiting: replies[id] = .waiting(continuation)
      case nil: continuation.resume(throwing: RequestFailure.notConnected)
      }
    }
  }

  /// Returns `false` when the message does not answer a request.
  private func takeAnswer(_ message: ServerMessage) -> Bool {
    switch message {
    case .itemDetail(let detail):
      if replies[detail.re] != nil { itemDetails[detail.re] = detail }
    case .preview(let preview):
      if replies[preview.re] != nil { previews[preview.re] = preview }
    case .changes(let answer):
      if replies[answer.re] != nil { changes[answer.re] = answer }
    case .diff(let diff):
      if replies[diff.re] != nil { diffs[diff.re] = diff }
    case .models(let answer):
      if replies[answer.re] != nil { models[answer.re] = answer }
    case .ok(let acknowledgement):
      finishRequest(acknowledgement.re, with: .success(()))
    case .error(let error):
      guard let re = error.re else { return false }
      finishRequest(re, with: .failure(RequestFailure.server(error)))
    default:
      return false
    }
    return true
  }

  private func finishRequest(_ id: Int, with result: Result<Void, any Error>) {
    switch replies[id] {
    case .waiting(let continuation?):
      replies[id] = nil
      continuation.resume(with: result)
    case .waiting(nil):
      replies[id] = .finished(result)
    case .finished, nil:
      break
    }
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
