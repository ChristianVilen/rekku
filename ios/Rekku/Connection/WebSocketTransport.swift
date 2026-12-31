import Foundation
import Synchronization

/// The WebSocket to `wss://<host>/v1/ws`, with the device token in the `Authorization` header.
@MainActor
final class WebSocketTransport: ServerTransport {
  private let task: URLSessionWebSocketTask

  init(host: String, token: String, session: URLSession) throws {
    guard let url = URL(string: "wss://\(host)/v1/ws") else { throw URLError(.badURL) }
    var request = URLRequest(url: url)
    request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
    task = session.webSocketTask(with: request)
    // The default is 1 MiB, and a `chat` message with 200 long items can be larger.
    task.maximumMessageSize = 4 * 1024 * 1024
    task.resume()
  }

  func send(_ text: String) async throws {
    do {
      try await task.send(.string(text))
    } catch {
      throw refusal ?? error
    }
  }

  func receive() async throws -> String {
    while true {
      let message: URLSessionWebSocketTask.Message
      do {
        message = try await task.receive()
      } catch {
        throw refusal ?? error
      }
      switch message {
      case .string(let text): return text
      // The protocol has no binary frames, and a receiver ignores them.
      case .data: continue
      @unknown default: throw URLError(.cannotParseResponse)
      }
    }
  }

  func ping() async throws {
    try await withCheckedThrowingContinuation {
      (continuation: CheckedContinuation<Void, any Error>) in
      let pong = PongWaiter(continuation)
      task.sendPing { error in pong.resume(error) }
    }
  }

  func sendAndFlush(_ text: String, completion: @escaping @Sendable () -> Void) {
    let finish = OnceCallback(completion)
    let task = self.task
    task.send(.string(text)) { error in
      if error != nil {
        finish.call()
        return
      }
      task.sendPing { _ in finish.call() }
    }
  }

  func close() {
    task.cancel(with: .normalClosure, reason: nil)
  }

  func cancel() {
    task.cancel()
  }

  /// When the upgrade fails, the task fails with a generic error. The HTTP status of the
  /// answer tells why.
  private var refusal: (any Error)? {
    guard let response = task.response as? HTTPURLResponse, response.statusCode != 101 else {
      return nil
    }
    if response.statusCode == 401 { return Unauthorized() }
    return UpgradeRefused(status: response.statusCode)
  }
}

/// URLSession can call the `sendPing` handler more than once, the later time with an error, and
/// a second resume of a checked continuation stops the app. Only the first call resumes.
private final class PongWaiter: Sendable {
  private let continuation: Mutex<CheckedContinuation<Void, any Error>?>

  init(_ continuation: CheckedContinuation<Void, any Error>) {
    self.continuation = Mutex(continuation)
  }

  func resume(_ error: (any Error)?) {
    guard let continuation = continuation.withLock({ $0.take() }) else { return }
    if let error {
      continuation.resume(throwing: error)
    } else {
      continuation.resume()
    }
  }
}

/// Runs a completion closure at most once, because `URLSession` can invoke `sendPing`'s handler
/// more than once.
private final class OnceCallback: Sendable {
  private let body: Mutex<(@Sendable () -> Void)?>

  init(_ body: @escaping @Sendable () -> Void) {
    self.body = Mutex(body)
  }

  func call() {
    body.withLock { $0.take() }?()
  }
}
