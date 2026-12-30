import RekkuProtocol
import Testing

private func text(_ text: String) -> PromptContent { PromptContent(text: text) }

private func image(_ id: String, bytes: Int? = nil) -> ChatImage {
  ChatImage(image: ImageID(rawValue: id), width: 10, height: 10, bytes: bytes)
}

private let list = DraftFile(file: FileID(rawValue: "file-1"), name: "Pasted text")

@Suite struct DraftSyncTests {
  private var sync = DraftSync()
  private var actions = 0

  /// The next message, with the action ID "1", "2", and so on.
  private mutating func next() -> DraftSync.Request? {
    let new = ActionID(rawValue: "\(actions + 1)")
    let request = sync.nextRequest(action: new)
    if request?.action == new { actions += 1 }
    return request
  }

  private func save(_ action: Int, _ content: String, on rev: Int) -> DraftSync.Request {
    DraftSync.Request(
      action: ActionID(rawValue: "\(action)"), kind: .save, rev: rev, content: text(content))
  }

  private mutating func open(_ content: String, rev: Int) {
    sync.receive(Draft(rev: rev, text: content))
  }

  // MARK: - Saves

  @Test mutating func `A change is saved on the revision of the Mac`() {
    open("", rev: 3)
    #expect(next() == nil)
    sync.change(to: text("a"))
    #expect(sync.hasUnsavedChanges)
    #expect(next() == save(1, "a", on: 3))
    sync.receive(.done(rev: 4))
    #expect(!sync.hasUnsavedChanges)
    #expect(next() == nil)
  }

  @Test mutating func `Only one save is on its way, and the newest content follows it`() {
    open("", rev: 1)
    sync.change(to: text("a"))
    #expect(next() == save(1, "a", on: 1))
    sync.change(to: text("ab"))
    #expect(next() == nil)
    sync.change(to: text("abc"))
    sync.receive(.done(rev: 2))
    #expect(sync.content == text("abc"))
    #expect(next() == save(2, "abc", on: 2))
  }

  @Test mutating func `Typing back what is already saved needs no save`() {
    open("a", rev: 1)
    sync.change(to: text("ab"))
    sync.change(to: text("a"))
    #expect(!sync.hasUnsavedChanges)
    #expect(next() == nil)
  }

  @Test mutating func `Images and files are a part of the content`() {
    open("a", rev: 1)
    let content = PromptContent(text: "a", images: [image("i")], files: [list])
    sync.change(to: content)
    #expect(next()?.content == content)
  }

  @Test mutating func `The details of an image are not a change`() {
    sync.receive(Draft(rev: 1, text: "a", images: [image("i", bytes: 5)]))
    sync.change(to: PromptContent(text: "a", images: [image("i")]))
    #expect(!sync.hasUnsavedChanges)
  }

  @Test mutating func `A text that the server does not take is not sent`() {
    open("", rev: 1)
    sync.change(to: text(String(repeating: "a", count: PromptContent.maxTextBytes + 1)))
    #expect(next() == nil)
    #expect(sync.hasUnsavedChanges)
  }

  // MARK: - Echoes

  @Test(arguments: [true, false])
  mutating func `The echo of a save changes nothing`(comesBeforeTheAnswer: Bool) {
    open("", rev: 1)
    sync.change(to: text("a"))
    _ = next()
    sync.change(to: text("ab"))
    if comesBeforeTheAnswer { open("a", rev: 2) }
    #expect(sync.content == text("ab"))
    sync.receive(.done(rev: 2))
    if !comesBeforeTheAnswer { open("a", rev: 2) }
    #expect(sync.content == text("ab"))
    #expect(sync.conflict == nil)
    #expect(next() == save(2, "ab", on: 2))
  }

  @Test mutating func `The Mac can write a saved text in another way`() {
    open("", rev: 1)
    sync.change(to: text("a "))
    _ = next()
    open("a", rev: 2)
    sync.receive(.done(rev: 2))
    #expect(sync.content == text("a "))
    #expect(!sync.hasUnsavedChanges)
  }

  @Test mutating func `An older draft changes nothing`() {
    open("new", rev: 5)
    open("old", rev: 4)
    #expect(sync.content == text("new"))
  }

  // MARK: - Changes from the Mac

  @Test mutating func `A change from the Mac shows when the phone has no change`() {
    open("a", rev: 1)
    open("b", rev: 2)
    #expect(sync.content == text("b"))
    open("", rev: 3)
    #expect(sync.content == text(""))
    #expect(next() == nil)
  }

  @Test mutating func `A change on both sides is a conflict and stops the saves`() {
    open("a", rev: 1)
    sync.change(to: text("phone"))
    open("mac", rev: 2)
    #expect(sync.conflict == text("mac"))
    #expect(sync.content == text("phone"))
    #expect(next() == nil)
    sync.change(to: text("phone!"))
    #expect(next() == nil)
    open("mac 2", rev: 3)
    #expect(sync.conflict == text("mac 2"))
  }

  @Test mutating func `The same change on both sides is no conflict`() {
    open("a", rev: 1)
    sync.change(to: text("b"))
    open("b", rev: 2)
    #expect(sync.conflict == nil)
    #expect(!sync.hasUnsavedChanges)
  }

  @Test mutating func `The text of the Mac fills a box that the phone cleared`() {
    open("a", rev: 1)
    sync.change(to: text(""))
    open("mac", rev: 2)
    #expect(sync.conflict == nil)
    #expect(sync.content == text("mac"))
    #expect(next() == nil)
  }

  @Test mutating func `The phone keeps its text when the Mac cleared the draft`() {
    open("a", rev: 1)
    sync.change(to: text("phone"))
    open("", rev: 2)
    #expect(sync.conflict == nil)
    #expect(next() == save(1, "phone", on: 2))
  }

  @Test mutating func `A change after the save on its way is no echo`() {
    open("", rev: 1)
    sync.change(to: text("phone"))
    _ = next()
    open("mac", rev: 3)
    #expect(sync.content == text("phone"))
    sync.receive(.done(rev: 2))
    #expect(sync.content == text("mac"))

    sync.change(to: text("phone 2"))
    _ = next()
    sync.change(to: text("phone 3"))
    open("mac 2", rev: 5)
    sync.receive(.done(rev: 4))
    #expect(sync.conflict == text("mac 2"))
    #expect(sync.content == text("phone 3"))
  }

  // MARK: - Before the first draft

  @Test mutating func `An old server gets no save`() {
    sync.change(to: text("a"))
    #expect(next() == nil)
    #expect(sync.content == text("a"))
  }

  @Test mutating func `A draft that cannot be shared stays on the phone`() {
    open("a", rev: 1)
    sync.receive(nil)
    sync.change(to: text("ab"))
    #expect(next() == nil)
    #expect(sync.content == text("ab"))
    #expect(sync.conflict == nil)
  }

  @Test(
    arguments: [
      ("phone", "", "phone", nil),
      ("", "mac", "mac", nil),
      ("same", "same", "same", nil),
      ("phone", "mac", "phone", "mac"),
    ] as [(String, String, String, String?)])
  mutating func `The first draft meets what the owner already wrote`(
    phone: String, mac: String, shown: String, conflict: String?
  ) {
    sync.change(to: text(phone))
    open(mac, rev: 7)
    #expect(sync.content == text(shown))
    #expect(sync.conflict == conflict.map { text($0) })
  }

  // MARK: - Conflicts

  @Test mutating func `The owner keeps the text of the phone`() {
    open("a", rev: 1)
    sync.change(to: text("phone"))
    open("mac", rev: 2)
    sync.choose(.phone)
    #expect(sync.conflict == nil)
    #expect(next() == save(1, "phone", on: 2))
  }

  @Test mutating func `The owner takes the text of the Mac`() {
    open("a", rev: 1)
    sync.change(to: text("phone"))
    open("mac", rev: 2)
    sync.choose(.mac)
    #expect(sync.conflict == nil)
    #expect(sync.content == text("mac"))
    #expect(next() == nil)
  }

  @Test(arguments: ["mac", ""])
  mutating func `An edit can end a conflict`(typed: String) {
    open("a", rev: 1)
    sync.change(to: text("phone"))
    open("mac", rev: 2)
    sync.change(to: text(typed))
    #expect(sync.conflict == nil)
    #expect(sync.content == text("mac"))
    #expect(next() == nil)
  }

  @Test mutating func `A refused revision waits for the new draft`() {
    open("a", rev: 1)
    sync.change(to: text("phone"))
    _ = next()
    sync.receive(.conflict)
    #expect(sync.conflict == nil)
    #expect(next() == nil)
    open("mac", rev: 2)
    #expect(sync.conflict == text("mac"))
  }

  @Test mutating func `The new draft can come before the refused revision`() {
    open("a", rev: 1)
    sync.change(to: text("phone"))
    _ = next()
    open("mac", rev: 2)
    #expect(sync.conflict == nil)
    sync.receive(.conflict)
    #expect(sync.conflict == text("mac"))
    #expect(sync.content == text("phone"))
  }

  @Test mutating func `After a refused revision, the same draft again allows a new try`() {
    open("a", rev: 1)
    sync.change(to: text("phone"))
    _ = next()
    sync.receive(.conflict)
    open("a", rev: 1)
    #expect(next() == save(2, "phone", on: 1))
  }

  // MARK: - Failures

  @Test mutating func `A save without an answer goes again before a newer one`() {
    open("", rev: 1)
    sync.change(to: text("a"))
    _ = next()
    sync.change(to: text("ab"))
    sync.receive(.lost)
    #expect(next() == save(1, "a", on: 1))
    #expect(next() == nil)
    sync.receive(.done(rev: 2))
    #expect(next() == save(2, "ab", on: 2))
  }

  @Test mutating func `The echo of a save without an answer does not stop its repeat`() {
    open("", rev: 1)
    sync.change(to: text("a"))
    _ = next()
    sync.receive(.lost)
    open("a", rev: 2)
    #expect(next() == save(1, "a", on: 1))
    sync.receive(.done(rev: 2))
    #expect(!sync.hasUnsavedChanges)
    #expect(next() == nil)
  }

  @Test mutating func `A refused save waits for the next change`() {
    open("", rev: 1)
    sync.change(to: text("a"))
    _ = next()
    sync.receive(.refused)
    #expect(sync.content == text("a"))
    #expect(next() == nil)
    sync.change(to: text("a"))
    #expect(next() == nil)
    sync.change(to: text("ab"))
    #expect(next() == save(2, "ab", on: 1))
  }

  @Test mutating func `A refused save goes again when the owner chooses it in a conflict`() {
    open("", rev: 1)
    sync.change(to: text("phone"))
    _ = next()
    sync.receive(.refused)
    open("mac", rev: 2)
    #expect(sync.conflict == text("mac"))
    sync.choose(.phone)
    #expect(next() == save(2, "phone", on: 2))
  }
}

/// The edit of a queued prompt uses the same rules, and it can end.
@Suite struct EditSyncTests {
  private var sync = DraftSync(Draft(rev: 1, text: "prompt", files: [list]))

  private mutating func next(_ action: String) -> DraftSync.Request? {
    sync.nextRequest(action: ActionID(rawValue: action))
  }

  @Test mutating func `An edit starts with the content of the Mac`() {
    #expect(sync.content == PromptContent(text: "prompt", files: [list]))
    #expect(!sync.hasUnsavedChanges)
    #expect(next("1") == nil)
  }

  @Test mutating func `The finish takes the newest content`() {
    sync.change(to: text("changed\n"))
    sync.finish()
    let request = next("1")
    #expect(request?.kind == .finish)
    #expect(request?.rev == 1)
    #expect(request?.content == text("changed"))
    sync.receive(.done(rev: nil))
    #expect(sync.phase == .finished)
    #expect(next("2") == nil)
  }

  @Test mutating func `The finish waits for a save on its way`() {
    sync.change(to: text("a"))
    #expect(next("1")?.kind == .save)
    sync.change(to: text("ab"))
    sync.finish()
    #expect(next("2") == nil)
    sync.receive(.done(rev: 2))
    let request = next("2")
    #expect(request?.kind == .finish)
    #expect(request?.rev == 2)
    #expect(request?.content == text("ab"))
  }

  @Test mutating func `A finish without an answer goes again with the same action`() {
    sync.finish()
    let first = next("1")
    sync.receive(.lost)
    #expect(next("2") == first)
    #expect(sync.phase == .finishing)
  }

  @Test mutating func `An empty edit cannot be finished`() {
    sync.change(to: text(" \n"))
    #expect(!sync.canFinish)
    sync.finish()
    #expect(sync.phase == .open)
  }

  @Test mutating func `A conflict stops the finish`() {
    sync.change(to: text("phone"))
    sync.finish()
    _ = next("1")
    sync.receive(.conflict)
    #expect(sync.phase == .open)
    sync.receive(Draft(rev: 2, text: "mac"))
    #expect(sync.conflict == text("mac"))
    #expect(!sync.canFinish)
    sync.choose(.phone)
    sync.finish()
    #expect(next("2")?.rev == 2)
  }

  @Test mutating func `A text that the owner did not see does not go into the prompt`() {
    sync.change(to: text("phone"))
    _ = next("1")
    sync.finish()
    sync.receive(Draft(rev: 3, text: "mac"))
    sync.receive(.done(rev: 2))
    #expect(sync.content == text("mac"))
    #expect(sync.phase == .open)
    #expect(next("2") == nil)
  }

  @Test mutating func `A refused finish leaves the edit open`() {
    sync.change(to: text("phone"))
    sync.finish()
    _ = next("1")
    sync.receive(.refused)
    #expect(sync.phase == .open)
    #expect(sync.content == text("phone"))
    sync.finish()
    #expect(next("2")?.kind == .finish)
  }

  @Test mutating func `A refused finish keeps a content that the Mac already saved as unsaved`() {
    sync.change(to: text("phone"))
    _ = next("1")
    sync.receive(.done(rev: 2))
    sync.finish()
    _ = next("2")
    sync.receive(.refused)
    #expect(sync.hasUnsavedChanges)
    #expect(next("3") == nil)
  }

  @Test mutating func `A change on the Mac after a refused finish is not a conflict`() {
    sync.change(to: text("phone"))
    _ = next("1")
    sync.receive(.done(rev: 2))
    sync.finish()
    _ = next("2")
    sync.receive(.refused)
    sync.receive(Draft(rev: 3, text: "mac"))
    #expect(sync.conflict == nil)
    #expect(sync.content == text("mac"))
    #expect(!sync.hasUnsavedChanges)
  }

  @Test mutating func `An edit that ended gets no more messages`() {
    sync.change(to: text("a"))
    _ = next("1")
    sync.change(to: text("ab"))
    sync.receive(.done(rev: nil))
    #expect(sync.phase == .ended)
    #expect(sync.content == text("ab"))
    #expect(sync.hasUnsavedChanges)
    sync.finish()
    #expect(sync.phase == .ended)
    #expect(next("2") == nil)
  }
}
