import Foundation

/// The socket under `ServerConnection`. The app uses `WebSocketTransport`. The `-demo` launch
/// argument uses a canned server instead.
@MainActor
protocol ServerTransport: AnyObject {
  func send(_ text: String) async throws
  /// Waits for the next JSON message. Throws when the socket fails or closes.
  func receive() async throws -> String
  /// Sends a WebSocket ping and waits for the pong. Throws when the socket fails or closes.
  func ping() async throws
  /// Sends `text` and flushes it through the server with a ping, calling `completion` on a
  /// background queue once the pong arrives or the send fails. Used during app termination when
  /// the main actor cannot run.
  func sendAndFlush(_ text: String, completion: @escaping @Sendable () -> Void)
  /// Closes the socket with a close handshake.
  func close()
  /// Ends the socket at once and does not wait for the server. For a server that does not
  /// answer.
  func cancel()
}

extension ServerTransport {
  func sendAndFlush(_ text: String, completion: @escaping @Sendable () -> Void) {
    completion()
  }
}

/// The server does not accept this device: it answered `401`, or this device has no token.
struct Unauthorized: Error {}

/// The server refused the WebSocket upgrade with an HTTP status other than `401`.
struct UpgradeRefused: Error {
  let status: Int
}
