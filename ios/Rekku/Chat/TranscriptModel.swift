import Observation
import RekkuProtocol

/// The items of a live chat or of a past chat, with the part of them that shows, and the way to an
/// item that the owner chose. `TranscriptSync` has the rules.
@MainActor
@Observable
final class TranscriptModel {
  /// The items that show, in the order of the chat. This array changes only when items come, go, or
  /// move. A view that shows one item reads its `ChatItemModel`.
  private(set) var shownItems: [ChatItemModel] = []
  /// The newest item of the chat, also when it does not show.
  private(set) var newestItem: ItemID?
  /// `true` when `shownItems` goes to the end of the chat, so that new items show.
  private(set) var showsEnd = true
  /// `true` when there are items before `shownItems`.
  private(set) var hasOlder = false
  private(set) var isLoadingOlder = false
  /// `true` after a load of older items failed, until the next try.
  private(set) var hasOlderFailed = false
  /// The item where a jump ended, until the view shows it.
  private(set) var landing: ItemID?
  /// Goes up each time the view must go to the end of the chat.
  private(set) var endRequests = 0

  private var loadingJump: TranscriptSync.Jump?
  /// The state of a jump whose target the app does not know yet.
  private var lookup: TranscriptSync.Jump?
  @ObservationIgnored private var retryLookup: (() -> Void)?
  @ObservationIgnored private var lookupTask: Task<Void, Never>?

  @ObservationIgnored private var sync = TranscriptSync()
  @ObservationIgnored private var landingNumber = 0
  @ObservationIgnored private var itemsByID: [ItemID: ChatItemModel] = [:]

  /// Asks for the items before the oldest one. The answer goes to `receiveOlder` or to
  /// `loadDidFail`.
  @ObservationIgnored var onLoad: ((TranscriptSync.Load) -> Void)?

  // MARK: - Items

  /// How many items the app has.
  var count: Int { itemsByID.count }

  var oldestPosition: Int? { sync.places.first?.pos }

  func item(for id: ItemID) -> ChatItemModel? { itemsByID[id] }

  /// The newest items, which replace all others.
  func receive(_ items: [ChatItem], older: Bool) {
    store(items)
    sync.receive(items.map(\.place), older: older)
    syncDidChange()
  }

  func receiveOlder(_ items: [ChatItem], older: Bool) {
    store(items)
    sync.receiveOlder(items.map(\.place), older: older)
    syncDidChange()
  }

  /// Items that are new or changed, and the ones that went away.
  func update(_ items: [ChatItem], removed: [ItemID]) {
    let hasMoved = store(items)
    // Most updates change only the content of an item.
    guard hasMoved || !removed.isEmpty else { return }
    sync.update(items.map(\.place), removed: Set(removed))
    syncDidChange()
  }

  func loadDidFail() {
    sync.loadDidFail()
    syncDidChange()
  }

  /// No more items come until the next `receive`.
  func streamDidEnd() {
    sync.streamDidEnd()
    syncDidChange()
  }

  /// Returns `true` when an item is new or moved.
  @discardableResult
  private func store(_ items: [ChatItem]) -> Bool {
    var hasMoved = false
    for item in items {
      // The same object for the same item, so its row keeps its state.
      if let model = itemsByID[item.id] {
        if model.replace(with: item) { hasMoved = true }
      } else {
        itemsByID[item.id] = ChatItemModel(item)
        hasMoved = true
      }
    }
    return hasMoved
  }

  // MARK: - The part that shows

  func loadOlder() {
    sync.loadOlder()
    syncDidChange()
  }

  func showNewer() {
    sync.showNewer()
    syncDidChange()
  }

  /// Goes to the end of the chat, from any place.
  func showEnd() {
    stopLookup()
    sync.showEnd()
    syncDidChange()
    endRequests += 1
  }

  /// Lets go of the oldest items when too many show. Call it only while the view is at the end.
  func trimToEnd() {
    sync.trimToEnd()
    syncDidChange()
  }

  // MARK: - Jumps

  /// The jump on its way, or why it ended without its item.
  var jump: TranscriptSync.Jump? { lookup ?? loadingJump }

  /// Goes to an item, in place of an earlier jump.
  func jump(to place: TranscriptSync.Place) {
    stopLookup()
    sync.jump(to: place)
    syncDidChange()
  }

  /// Asks for the place of an item, and goes there. `find` returns `nil` when the chat does not have
  /// the item.
  func jump(finding find: @escaping @MainActor () async throws -> TranscriptSync.Place?) {
    cancelJump()
    lookup = .loading
    retryLookup = { [weak self] in self?.jump(finding: find) }
    lookupTask = Task { [weak self] in
      let result: Result<TranscriptSync.Place?, any Error>
      do {
        result = .success(try await find())
      } catch {
        result = .failure(error)
      }
      guard let self, !Task.isCancelled else { return }
      switch result {
      case .success(let place?): jump(to: place)
      case .success(nil): lookup = .missing
      case .failure: lookup = .failed
      }
    }
  }

  func retryJump() {
    if let retryLookup {
      retryLookup()
    } else {
      sync.retryJump()
      syncDidChange()
    }
  }

  /// The view shows the item of `landing`.
  func didLand() {
    landing = nil
  }

  /// Also forgets why the last jump ended.
  func cancelJump() {
    stopLookup()
    sync.cancelJump()
    syncDidChange()
  }

  private func stopLookup() {
    lookupTask?.cancel()
    lookupTask = nil
    retryLookup = nil
    if lookup != nil { lookup = nil }
  }

  // MARK: - Changes

  /// Publishes only what is different, so that an item that arrives far from the window does not
  /// redraw the chat.
  private func syncDidChange() {
    if sync.places.count != itemsByID.count {
      let left = Set(sync.places.map(\.id))
      itemsByID = itemsByID.filter { left.contains($0.key) }
    }
    let shown = sync.places[sync.shown].compactMap { itemsByID[$0.id] }
    if !shown.elementsEqual(shownItems, by: ===) { shownItems = shown }
    let newest = sync.places.last?.id
    if newest != newestItem { newestItem = newest }
    if sync.showsEnd != showsEnd { showsEnd = sync.showsEnd }
    if sync.hasOlder != hasOlder { hasOlder = sync.hasOlder }
    if sync.isLoadingOlder != isLoadingOlder { isLoadingOlder = sync.isLoadingOlder }
    if sync.hasOlderFailed != hasOlderFailed { hasOlderFailed = sync.hasOlderFailed }
    if let new = sync.landing, new.number != landingNumber {
      landingNumber = new.number
      landing = new.item
    }
    if sync.jump != loadingJump { loadingJump = sync.jump }
    if let load = sync.nextLoad() { onLoad?(load) }
  }
}

extension ChatItem {
  fileprivate var place: TranscriptSync.Place { TranscriptSync.Place(id: id, pos: pos) }
}
