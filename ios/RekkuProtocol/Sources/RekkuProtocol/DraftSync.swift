/// Keeps what the owner writes on the phone in step with the copy on the Mac: the draft of a chat, or
/// the edit of a queued prompt.
///
/// The phone shows its own changes at once and saves them later. The Mac counts the revisions, and a
/// save names the revision that it replaces. Only one message is on its way at a time. When both
/// sides changed the content, it is a conflict: nothing goes out until the owner chooses.
///
/// This type has no clock and no connection. After each event, the caller shows `content` and sends
/// `nextRequest` when the time is right.
public struct DraftSync: Equatable, Sendable {
  /// A message to the server.
  public struct Request: Equatable, Sendable {
    public enum Kind: Equatable, Sendable {
      case save
      /// Ends the edit and changes the queued prompt.
      case finish
    }

    public let action: ActionID
    public let kind: Kind
    /// The revision that it replaces.
    public let rev: Int
    public let content: PromptContent

    public init(action: ActionID, kind: Kind, rev: Int, content: PromptContent) {
      self.action = action
      self.kind = kind
      self.rev = rev
      self.content = content
    }
  }

  /// What happened to the request on its way.
  public enum Answer: Equatable, Sendable {
    /// A save has no `rev` when its edit already ended.
    case done(rev: Int?)
    /// The Mac has a newer revision.
    case conflict
    /// The same content would fail again. For a finish, the edit can also be gone.
    case refused
    /// Nobody knows if the request ran.
    case lost
  }

  public enum Phase: Equatable, Sendable {
    case open
    /// The owner finished the edit, and the Mac did not take it yet.
    case finishing
    case finished
    /// The edit ended on the Mac.
    case ended
  }

  public enum Side: Sendable {
    case phone, mac
  }

  private struct Version: Equatable {
    var rev: Int
    var content: PromptContent
  }

  private struct Flight: Equatable {
    let request: Request
    var isLost = false
  }

  /// What the box must show.
  public private(set) var content = PromptContent(text: "")
  /// The content of the Mac, while the owner must choose between it and `content`.
  public private(set) var conflict: PromptContent?
  public private(set) var phase = Phase.open
  /// The latest version of the Mac. `nil` while the Mac does not share it.
  private var known: Version?
  private var flight: Flight?
  /// `true` after a conflict until the Mac tells its newer version.
  private var waitsForVersion = false
  /// `true` after a refusal until the next change on one of the sides.
  private var isRefused = false

  public init() {}

  /// Starts with what the Mac has.
  public init(_ draft: Draft) {
    receive(draft)
  }

  /// `true` while the Mac may not have `content`. After a refused finish, the prompt does not have
  /// it, even when the Mac saved it.
  public var hasUnsavedChanges: Bool {
    flight != nil || isRefused || differsFromMac
  }

  private var differsFromMac: Bool {
    !(known?.content ?? PromptContent(text: "")).matches(content)
  }

  /// A queued prompt cannot be empty.
  public var canFinish: Bool {
    phase == .open && conflict == nil && !content.isBlank && !content.isTooLong
  }

  // MARK: - Events

  /// The owner changed the box.
  public mutating func change(to newContent: PromptContent) {
    guard !newContent.matches(content) else { return }
    content = newContent
    isRefused = false
    if conflict != nil, let known { settle(with: known) }
  }

  /// The Mac told its version. `nil` when it does not share the draft.
  public mutating func receive(_ draft: Draft?) {
    guard let draft else {
      known = nil
      conflict = nil
      waitsForVersion = false
      return
    }
    if phase == .ended { phase = .open }
    let version = Version(rev: draft.rev, content: PromptContent(draft))
    if let known, version.rev <= known.rev {
      if version.rev == known.rev { waitsForVersion = false }
      return
    }
    let hadChanges = differsFromMac
    known = version
    waitsForVersion = false
    isRefused = false
    // It can be the echo of the request on its way. The answer tells.
    guard flight == nil else { return }
    if hadChanges {
      settle(with: version)
    } else {
      show(version)
    }
  }

  /// The answer to the last `nextRequest`.
  public mutating func receive(_ answer: Answer) {
    guard let request = flight?.request else { return }
    if answer == .lost {
      flight?.isLost = true
      return
    }
    flight = nil
    switch answer {
    case .done where request.kind == .finish:
      phase = .finished
    case .done(let rev?):
      didSave(request.content, as: rev)
    case .done(nil):
      phase = .ended
    case .conflict:
      phase = .open
      if let known, known.rev > request.rev {
        settle(with: known)
      } else {
        waitsForVersion = true
      }
    case .refused:
      phase = .open
      isRefused = true
    case .lost:
      break
    }
  }

  /// The owner chose the content that stays.
  public mutating func choose(_ side: Side) {
    guard conflict != nil, let known else { return }
    conflict = nil
    if side == .mac { show(known) }
  }

  /// The owner ends the edit with its content.
  public mutating func finish() {
    if canFinish { phase = .finishing }
  }

  // MARK: - Requests

  /// The message that must go out now. A request without an answer goes again as it was, before a
  /// newer one. `action` is the ID for a new one.
  public mutating func nextRequest(action: ActionID) -> Request? {
    if let flight {
      guard flight.isLost else { return nil }
      self.flight?.isLost = false
      return flight.request
    }
    guard let known, conflict == nil, !waitsForVersion else { return nil }
    let request: Request
    switch phase {
    case .open:
      guard hasUnsavedChanges, !isRefused, !content.isTooLong else { return nil }
      request = Request(action: action, kind: .save, rev: known.rev, content: content)
    case .finishing:
      request = Request(action: action, kind: .finish, rev: known.rev, content: content.trimmed)
    case .finished, .ended:
      return nil
    }
    flight = Flight(request: request)
    return request
  }

  // MARK: - Helpers

  private mutating func didSave(_ saved: PromptContent, as rev: Int) {
    guard let known else { return }
    guard known.rev > rev else {
      self.known = Version(rev: rev, content: saved)
      return
    }
    // The Mac changed it after the save.
    if content.matches(saved) {
      show(known)
    } else {
      settle(with: known)
    }
  }

  /// The phone has changes that `version` does not have.
  private mutating func settle(with version: Version) {
    if version.content.matches(content) || content.isBlank {
      show(version)
    } else if version.content.isBlank {
      conflict = nil
    } else {
      conflict = version.content
      reopen()
    }
  }

  private mutating func show(_ version: Version) {
    conflict = nil
    guard !version.content.matches(content) else { return }
    content = version.content
    reopen()
  }

  /// The owner has not seen this content yet, so it must not go into the prompt.
  private mutating func reopen() {
    if phase == .finishing { phase = .open }
  }
}
