import Foundation
import Observation
import RekkuProtocol

/// What the compose box of one chat writes: the draft of the chat, or in its place the edit of a
/// queued prompt. The draft waits aside during an edit.
@MainActor
@Observable
final class ComposeModel {
  /// An edit that the owner began or continued on this device.
  struct Edit {
    let id: ActionID
    let prompt: ActionID
    let content: SharedDraft
    /// What goes to the agent without the edit. The files are those at the start of the edit,
    /// because `QueuedPrompt` does not have them.
    fileprivate(set) var original: PromptContent
  }

  /// Who edits a queued prompt.
  enum Editor {
    case nobody
    case thisDevice
    /// The Mac, or this device before the app started again.
    case elsewhere
  }

  let draft: SharedDraft
  private(set) var edit: Edit?
  /// What the owner must know about the last edit.
  var notice: String?

  /// The open edit on the Mac and its prompt, from the last `compose`.
  private var openEdit: (id: ActionID, prompt: ActionID)?
  /// The edit that ended on this device. The Mac can still name it for a moment.
  private var endedEdit: ActionID?
  /// The content of `openEdit` for the start of an edit here.
  @ObservationIgnored private var openContent: Draft?
  /// The prompt that the owner wants to edit. The edit starts when the Mac tells its content.
  @ObservationIgnored private var wantedPrompt: ActionID?
  @ObservationIgnored private var queued: [QueuedPrompt] = []

  @ObservationIgnored private let agent: AgentID
  @ObservationIgnored private let connection: ServerConnection
  @ObservationIgnored private let imageStore: ImageStore?

  init(agent: AgentID, connection: ServerConnection, imageStore: ImageStore?) {
    self.agent = agent
    self.connection = connection
    self.imageStore = imageStore
    draft = SharedDraft(
      box: ChatDraft(imageStore: imageStore), agent: agent, connection: connection)
  }

  /// What the box shows.
  var current: SharedDraft { edit?.content ?? draft }

  var boxes: [ChatDraft] { [draft.box, edit?.content.box].compactMap(\.self) }

  func editor(of prompt: ActionID) -> Editor {
    if edit?.prompt == prompt { return .thisDevice }
    guard let openEdit, openEdit.prompt == prompt, openEdit.id != endedEdit else { return .nobody }
    return .elsewhere
  }

  func saveNow() {
    draft.saveNow()
    edit?.content.saveNow()
  }

  func stop() {
    draft.stop()
    edit?.content.stop()
  }

  // MARK: - Messages

  func receive(_ queued: [QueuedPrompt]) {
    self.queued = queued
    if let wantedPrompt, !queued.contains(where: { $0.prompt == wantedPrompt }) {
      self.wantedPrompt = nil
    }
    if let edit, let prompt = queued.first(where: { $0.prompt == edit.prompt }) {
      let original = prompt.content(files: edit.original.files)
      if original != edit.original { self.edit?.original = original }
    }
  }

  /// The `chatState` that belongs to `compose` came before it.
  func receive(_ compose: Compose) {
    draft.receive(compose.draft)
    if openEdit?.id != compose.edit?.edit {
      openEdit = compose.edit.map { ($0.edit, $0.prompt) }
    }
    openContent = compose.edit?.draft
    if compose.edit?.edit != endedEdit { endedEdit = nil }
    if let edit, let open = compose.edit, open.edit == edit.id {
      edit.content.receive(open.draft)
    }
    leaveLostEdit()
    startWantedEdit()
  }

  // MARK: - Edit

  /// The Mac opened an edit of `prompt` for this device, or goes on with the one that was open.
  func beginEdit(of prompt: ActionID) {
    wantedPrompt = prompt
    startWantedEdit()
  }

  private func startWantedEdit() {
    guard edit == nil, let openEdit, openEdit.prompt == wantedPrompt, openEdit.id != endedEdit,
      let openContent
    else { return }
    wantedPrompt = nil
    notice = nil
    let content = SharedDraft(
      box: ChatDraft(imageStore: imageStore), sync: DraftSync(openContent), agent: agent,
      edit: openEdit.id, connection: connection)
    content.onEvent = { [weak self] in self?.editDidChange(refusal: $0) }
    let start = PromptContent(openContent)
    let prompt = queued.first { $0.prompt == openEdit.prompt }
    edit = Edit(
      id: openEdit.id, prompt: openEdit.prompt, content: content,
      original: prompt?.content(files: start.files) ?? start)
  }

  /// `true` when a cancel would drop something that the owner wrote or added.
  var hasEditChanges: Bool {
    guard let edit else { return false }
    let box = edit.content.box
    return !box.sharedContent.matches(edit.original) || !box.localImages.isEmpty
  }

  /// Puts the changed prompt into the queue. The edit stays until the Mac took it.
  func finishEdit() -> Bool {
    guard let edit else { return false }
    if edit.content.box.sharedContent.isTooLong {
      notice = ActionOutbox.Problem.tooLong.message
      return false
    }
    notice = nil
    return edit.content.finish()
  }

  /// Ends the edit on this device without its changes. Returns the edit that the Mac must cancel.
  func cancelEdit() -> ActionID? {
    guard let edit else { return nil }
    edit.content.box.removeAllImages()
    end(edit)
    return edit.id
  }

  /// The Mac did not cancel the edit, so the owner can continue it.
  func cancelDidFail(_ id: ActionID) {
    if endedEdit == id { endedEdit = nil }
  }

  private func end(_ edit: Edit) {
    edit.content.stop()
    if openEdit?.id == edit.id { endedEdit = edit.id }
    self.edit = nil
  }

  private func editDidChange(refusal: String?) {
    if let edit, edit.content.phase == .finished {
      end(edit)
      return
    }
    leaveLostEdit()
    if let refusal, edit != nil {
      notice = String(localized: "The prompt did not change. \(refusal)")
    }
  }

  /// Ends the edit when the Mac does not have it any more, and saves what only this device has.
  private func leaveLostEdit() {
    guard let edit, openEdit?.id != edit.id else { return }
    // The answer to the finish tells if this device ended the edit.
    guard edit.content.phase != .finishing else { return }
    let box = edit.content.box
    // The words of a running dictation still go into this box.
    guard box.spoken.isEmpty else { return }

    notice = nil
    let content = box.sharedContent
    let isStillQueued = queued.contains { $0.prompt == edit.prompt }
    // A prompt that is still in the queue got the changes that the Mac knows, or the owner dropped
    // them there.
    let hasChanges =
      !content.isBlank && !content.matches(edit.original)
      && (!isStillQueued || edit.content.hasUnsavedChanges)
    if hasChanges || !box.localImages.isEmpty {
      draft.box.restore(
        hasChanges ? content : PromptContent(text: ""), localImages: box.localImages)
      // The Mac does not tell if the prompt went to the agent or if the owner removed it.
      notice =
        isStillQueued
        ? String(localized: "The edit ended on the Mac. Your changes are in the box.")
        : String(
          localized: "The prompt left the queue before you saved. Your changes are in the box.")
    }
    end(edit)
  }
}

extension QueuedPrompt {
  fileprivate func content(files: [DraftFile]) -> PromptContent {
    PromptContent(text: text, images: images ?? [], files: files)
  }
}
