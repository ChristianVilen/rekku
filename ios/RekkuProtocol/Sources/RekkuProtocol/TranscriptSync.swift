/// Which items of a chat the phone has, which of them show, and what it must still load: older items
/// that the owner asked for, or all items up to the target of a jump.
///
/// This type has no clock and no connection, and it does not know the content of the items. After
/// each event, the caller shows `places[shown]` and sends `nextLoad`.
public struct TranscriptSync: Equatable, Sendable {
  /// An item with its `pos`.
  public struct Place: Hashable, Sendable {
    public let id: ItemID
    public let pos: Int

    public init(id: ItemID, pos: Int) {
      self.id = id
      self.pos = pos
    }
  }

  /// A request for the items before the oldest one.
  public struct Load: Equatable, Sendable {
    /// The position that the items must reach.
    public let until: Int?

    public init(until: Int?) {
      self.until = until
    }
  }

  public enum Jump: Equatable, Sendable {
    case loading
    case failed
    /// The chat does not have the item.
    case missing
  }

  /// The end of a jump. A second jump to the same item has another number.
  public struct Landing: Equatable, Sendable {
    public let item: ItemID
    public let number: Int
  }

  /// The loaded items, oldest first.
  public private(set) var places: [Place] = []
  /// The jump that did not land. `nil` after it landed.
  public private(set) var jump: Jump?
  public private(set) var landing: Landing?
  /// `true` from the tap on "Load older" until the items are there.
  public private(set) var isLoadingOlder = false
  /// `true` after a load failed, until the next try.
  public private(set) var hasOlderFailed = false

  private var window = TranscriptWindow()
  private var target: Place?
  /// `true` when the server has items before the ones that it sent.
  private var serverHasOlder = false
  /// `false` until the chat arrives, also after a reconnect.
  private var isOpen = false
  private var isLoadOnItsWay = false
  /// After a reconnect, the server sends only the newest items. The ones before this position are
  /// from the old connection. They show until the server sent them again.
  private var oldBefore: Int?

  public init() {}

  /// The indices in `places` of the items that show.
  public var shown: Range<Int> { window.range(in: positions) }

  /// `true` when new items show.
  public var showsEnd: Bool { window.showsEnd }

  /// `true` when there are items before the ones that show.
  public var hasOlder: Bool { serverHasOlder || shown.lowerBound > 0 }

  private var positions: [Int] { places.map(\.pos) }

  /// The oldest position that the server sent on this connection.
  private var oldest: Int? { oldBefore ?? places.first?.pos }

  // MARK: - Events

  /// The newest items of the chat. They replace the loaded ones.
  public mutating func receive(_ newest: [Place], older: Bool) {
    let newest = newest.sorted { $0.pos < $1.pos }
    let old = keptPlaces(before: newest, older: older)
    oldBefore = old.isEmpty ? nil : newest.first?.pos
    places = old + newest
    serverHasOlder = older
    isOpen = true
    endLoad()
    hasOlderFailed = false
    window.settle(in: positions)
    window.trimToEnd(in: positions)
    land()
  }

  /// The items that show while the server sends them again.
  private func keptPlaces(before newest: [Place], older: Bool) -> [Place] {
    guard older, !window.showsEnd, let first = newest.first else { return [] }
    let new = Set(newest.map(\.id))
    return places[shown.lowerBound...].filter { $0.pos < first.pos && !new.contains($0.id) }
  }

  /// The answer to `nextLoad`.
  public mutating func receiveOlder(_ items: [Place], older: Bool) {
    guard isOpen else { return }
    let before = oldest
    let showsThem = isLoadingOlder
    endLoad()
    let items = items.sorted { $0.pos < $1.pos }
    if let oldBefore, let first = items.first {
      places.removeAll { $0.pos >= first.pos && $0.pos < oldBefore }
      self.oldBefore = min(first.pos, oldBefore)
    }
    merge(items)
    serverHasOlder = older
    if let oldBefore, !older || places.first.map({ $0.pos >= oldBefore }) ?? true {
      dropOldPlaces()
    }
    if showsThem { window.showOlder(in: positions) }
    window.settle(in: positions)
    land()
    if older, oldest == before { loadDidFail() }
  }

  public mutating func loadDidFail() {
    endLoad()
    hasOlderFailed = true
    if jump == .loading { jump = .failed }
  }

  /// Items that are new, changed their position, or went away.
  public mutating func update(_ items: [Place], removed: Set<ItemID>) {
    places.removeAll { removed.contains($0.id) }
    merge(items)
    window.settle(in: positions)
    land()
  }

  /// No more items come until the next `receive`.
  public mutating func streamDidEnd() {
    isOpen = false
    endLoad()
  }

  // MARK: - What the owner does

  public mutating func loadOlder() {
    hasOlderFailed = false
    if shown.lowerBound > 0 {
      window.showOlder(in: positions)
    } else if serverHasOlder {
      window.holdStart(in: positions)
      isLoadingOlder = true
    }
  }

  public mutating func showNewer() {
    window.showNewer(in: positions)
  }

  /// Goes to the end of the chat. A jump ends.
  public mutating func showEnd() {
    cancelJump()
    if let oldBefore {
      places.removeAll { $0.pos < oldBefore }
      self.oldBefore = nil
    }
    window.showEnd(in: positions)
  }

  /// Lets go of the oldest items when too many show. Not while the owner looks at them.
  public mutating func trimToEnd() {
    window.trimToEnd(in: positions)
  }

  /// Goes to an item, in place of an earlier jump.
  public mutating func jump(to place: Place) {
    // The items that load on the way must not all show.
    window.holdStart(in: positions)
    target = place
    jump = .loading
    hasOlderFailed = false
    land()
  }

  public mutating func retryJump() {
    if let target { jump(to: target) }
  }

  public mutating func cancelJump() {
    target = nil
    jump = nil
  }

  // MARK: - Loads

  /// The request that must go out now. Only one is on its way at a time.
  public mutating func nextLoad() -> Load? {
    guard isOpen, !isLoadOnItsWay, serverHasOlder, !hasOlderFailed else { return nil }
    let goals = [
      jump == .loading ? target?.pos : nil,
      oldBefore == nil ? nil : places.first?.pos,
    ].compactMap(\.self)
    guard isLoadingOlder || !goals.isEmpty else { return nil }
    isLoadOnItsWay = true
    return Load(until: goals.min())
  }

  private mutating func endLoad() {
    isLoadOnItsWay = false
    isLoadingOlder = false
  }

  /// Ends the jump when its item is there, or when the chat does not have it.
  private mutating func land() {
    guard jump == .loading, let target else { return }
    if let place = places.first(where: { $0.id == target.id }) {
      window.show(around: place.pos, in: positions)
      landing = Landing(item: place.id, number: (landing?.number ?? 0) + 1)
      cancelJump()
    } else if isOpen, !serverHasOlder || oldest.map({ $0 <= target.pos }) ?? true {
      self.target = nil
      jump = .missing
    }
  }

  // MARK: - Places

  private mutating func merge(_ items: [Place]) {
    guard !items.isEmpty else { return }
    let new = Set(items.map(\.id))
    places.removeAll { new.contains($0.id) }
    places += items
    places.sort { $0.pos < $1.pos }
  }

  private mutating func dropOldPlaces() {
    if let oldBefore { places.removeAll { $0.pos < oldBefore } }
    oldBefore = nil
  }
}
