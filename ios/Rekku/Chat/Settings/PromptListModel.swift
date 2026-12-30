import Foundation
import Observation
import RekkuProtocol

/// The owner's prompts in one chat, as far as they are loaded. Only while their list is open.
@MainActor
@Observable
final class PromptListModel {
  /// The newest first.
  private(set) var prompts: [SentPrompt] = []
  /// `true` after the first answer.
  private(set) var hasLoaded = false
  private(set) var hasOlder = false
  private(set) var isLoading = false
  /// Why the last load failed.
  private(set) var problem: String?

  /// Gets the prompts before a position, or the newest ones.
  typealias Load = @MainActor (_ before: Int?) async throws -> PromptList
  @ObservationIgnored private let load: Load

  init(load: @escaping Load) {
    self.load = load
  }

  /// Loads the newest prompts, and then older ones.
  func loadMore() async {
    guard !isLoading, !hasLoaded || hasOlder else { return }
    isLoading = true
    problem = nil
    defer { isLoading = false }
    do {
      let answer = try await load(prompts.last?.pos)
      guard !Task.isCancelled else { return }
      let known = Set(prompts.map(\.id))
      prompts += answer.prompts.reversed().filter { !known.contains($0.id) }
      hasOlder = answer.older
      hasLoaded = true
    } catch {
      guard !Task.isCancelled else { return }
      problem = error.localizedDescription
    }
  }
}
