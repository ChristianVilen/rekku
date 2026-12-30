import Foundation
import Observation
import RekkuProtocol
import os

private let logger = Logger(subsystem: Bundle.main.bundleIdentifier ?? "rekku", category: "drafts")

/// The content of a compose box that the Mac has too: the draft of a chat, or the edit of a queued
/// prompt. `DraftSync` has the rules. This class knows when to save, and it sends the messages.
///
/// It belongs to the paired Mac and not to a chat screen, so a save goes on after the owner leaves
/// the chat. A failed save shows nothing: the content stays here and goes out with the next change.
@MainActor
@Observable
final class SharedDraft {
  let box: ChatDraft
  /// The content of the Mac, while the owner must choose between it and the box.
  private(set) var conflict: PromptContent?
  private(set) var phase = DraftSync.Phase.open

  /// Called after each change of the box and after each answer. The text is the reason why the Mac
  /// refused to finish the edit.
  @ObservationIgnored var onEvent: ((_ refusal: String?) -> Void)?

  @ObservationIgnored private var sync: DraftSync
  @ObservationIgnored private let agent: AgentID
  /// `nil` for the draft of the chat.
  @ObservationIgnored private let edit: ActionID?
  @ObservationIgnored private let connection: ServerConnection
  @ObservationIgnored private var changes: Task<Void, Never>?
  /// Waits until the owner stops typing.
  @ObservationIgnored private var saveTimer: Task<Void, Never>?
  @ObservationIgnored private var sending: Task<Void, Never>?

  private static let saveDelay: Duration = .milliseconds(300)
  private static let retryDelay: Duration = .seconds(1)

  init(
    box: ChatDraft, sync: DraftSync = DraftSync(), agent: AgentID, edit: ActionID? = nil,
    connection: ServerConnection
  ) {
    self.box = box
    self.sync = sync
    self.agent = agent
    self.edit = edit
    self.connection = connection
    box.show(sync.content)
    changes = Task { [weak self] in
      for await _ in Observations({ @MainActor in box.sharedContent }) {
        self?.boxDidChange()
      }
    }
  }

  func stop() {
    changes?.cancel()
    saveTimer?.cancel()
    sending?.cancel()
  }

  /// `true` while the Mac may not have the content of the box.
  var hasUnsavedChanges: Bool {
    sync.hasUnsavedChanges || !sync.content.matches(box.sharedContent)
  }

  // MARK: - Events

  func receive(_ draft: Draft?) {
    update { $0.receive(draft) }
    // The content can need a save on the new revision.
    if saveTimer == nil { send() }
  }

  func choose(_ side: DraftSync.Side) {
    update { $0.choose(side) }
    send()
  }

  /// Ends the edit with its content. Returns `false` when that is not possible.
  func finish() -> Bool {
    update { $0.finish() }
    guard phase == .finishing else { return false }
    saveNow()
    return true
  }

  func saveNow() {
    saveTimer?.cancel()
    saveTimer = nil
    update()
    send()
  }

  private func boxDidChange() {
    update()
    saveSoon()
    onEvent?(nil)
  }

  /// First takes what the owner wrote, so that nothing from the Mac goes over it.
  private func update(_ event: (inout DraftSync) -> Void = { _ in }) {
    sync.change(to: box.sharedContent)
    event(&sync)
    if !sync.content.matches(box.sharedContent) { box.show(sync.content) }
    if sync.conflict != conflict { conflict = sync.conflict }
    if sync.phase != phase { phase = sync.phase }
  }

  // MARK: - Save

  private func saveSoon() {
    saveTimer?.cancel()
    saveTimer = nil
    guard sync.hasUnsavedChanges else { return }
    saveTimer = Task { [weak self] in
      try? await Task.sleep(for: Self.saveDelay)
      if !Task.isCancelled { self?.saveNow() }
    }
  }

  /// Does nothing while a message is on its way, and while the words of a dictation can still
  /// change.
  private func send() {
    guard sending == nil, box.spoken.isEmpty, connection.isReady,
      let request = sync.nextRequest(action: .makeULID())
    else { return }
    sending = Task { [weak self] in await self?.send(request) }
  }

  private func send(_ request: DraftSync.Request) async {
    let (answer, reason) = await answer(to: request)
    guard !Task.isCancelled else { return }
    update { $0.receive(answer) }
    onEvent?(request.kind == .finish && answer == .refused ? reason : nil)
    // Without a connection, `DraftStore` calls `saveNow` when there is one again.
    if answer == .lost, connection.isReady { try? await Task.sleep(for: Self.retryDelay) }
    guard !Task.isCancelled else { return }
    sending = nil
    if saveTimer == nil { send() }
  }

  private func answer(to request: DraftSync.Request) async -> (DraftSync.Answer, reason: String?) {
    do {
      let rev = try await connection.saveDraft { message(for: request, id: $0) }
      return (.done(rev: rev), nil)
    } catch {
      if case RequestFailure.server(let refusal) = error {
        logger.error("A save failed: \(refusal.code.rawValue, privacy: .public)")
        if refusal.code == .draftConflict { return (.conflict, nil) }
      }
      // The socket can be dead. The probe replaces a dead one.
      if case RequestFailure.timedOut = error { connection.verifyAlive() }
      switch ActionOutcome(of: error) {
      case .done, .tryAgain: return (.lost, nil)
      case .outdated(let reason), .failed(let reason): return (.refused, reason)
      }
    }
  }

  private func message(for request: DraftSync.Request, id: Int) -> ClientMessage {
    let content = request.content
    let images = content.images.isEmpty ? nil : content.images
    let files = content.files.isEmpty ? nil : content.files.map(\.file)
    if request.kind == .finish, let edit {
      return .finishEdit(
        FinishEdit(
          id: id, action: request.action, agent: agent, edit: edit, rev: request.rev,
          text: content.text, images: images, files: files))
    }
    return .saveDraft(
      SaveDraft(
        id: id, action: request.action, agent: agent, edit: edit, rev: request.rev,
        text: content.text, images: images, files: files))
  }
}
