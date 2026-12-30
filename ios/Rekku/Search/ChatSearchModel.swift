import Foundation
import Observation
import RekkuProtocol

/// The answers of the server to the search in the agent list. Only in memory, and never in a log:
/// the queries and the snippets are private.
@MainActor
@Observable
final class ChatSearchModel {
  enum Phase: Equatable {
    case loading
    case done
    case failed(String)
    /// No connection to the server or to Chasm.
    case offline

    var isProblem: Bool {
      switch self {
      case .loading, .done: false
      case .failed, .offline: true
      }
    }
  }

  private(set) var phase = Phase.loading
  /// The last answer. While the next one loads, it belongs to `answeredQuery`. `nil` before the
  /// first answer and without a connection.
  private(set) var results: [SearchResult]?
  private(set) var answeredQuery: String?
  /// `true` while Chasm still reads old chats, so that the same search can find more later.
  private(set) var isIndexing = false

  private static let typingPause: Duration = .milliseconds(250)
  private static let repeatDelay: Duration = .seconds(3)
  /// A reconnect is often faster than this. Then the results stay.
  private static let offlineGrace: Duration = .milliseconds(500)

  /// Searches until the answer is complete. Cancel it for another query.
  func run(_ query: String, on connection: ServerConnection) async {
    guard connection.isReady else {
      guard await pause(Self.offlineGrace) else { return }
      phase = .offline
      results = nil
      answeredQuery = nil
      isIndexing = false
      return
    }
    if phase != .done || answeredQuery != query { phase = .loading }
    if !query.isEmpty, answeredQuery != query {
      guard await pause(Self.typingPause) else { return }
    }
    while !Task.isCancelled {
      do {
        let answer = try await connection.search(query)
        // The answer to an older query.
        guard !Task.isCancelled else { return }
        if results != answer.results { results = answer.results }
        answeredQuery = query
        isIndexing = answer.indexing
        phase = .done
        guard answer.indexing else { return }
      } catch RequestFailure.server(let error) where error.code == .outdated {
        // Another search of this device took its place. This one is still on the screen.
      } catch {
        guard !Task.isCancelled else { return }
        phase = .failed(error.localizedDescription)
        return
      }
      guard await pause(Self.repeatDelay) else { return }
    }
  }

  /// Returns `false` when the search was cancelled.
  private func pause(_ duration: Duration) async -> Bool {
    try? await Task.sleep(for: duration)
    return !Task.isCancelled
  }
}
