import RekkuProtocol
import Testing

private typealias Place = TranscriptSync.Place

/// The item with the number `number` at the position `number * 10`.
private func place(_ number: Int) -> Place {
  Place(id: ItemID(rawValue: "i\(number)"), pos: number * 10)
}

private func places(_ numbers: ClosedRange<Int>) -> [Place] { numbers.map(place) }

@Suite struct TranscriptSyncTests {
  private var sync = TranscriptSync()

  private var shown: [Place] { Array(sync.places[sync.shown]) }

  /// A chat with 1000 items, of which the phone has the newest 60.
  private mutating func openLongChat() {
    sync.receive(places(941...1000), older: true)
  }

  // MARK: - Load older

  @Test mutating func `The owner loads older items, and they show`() {
    openLongChat()
    #expect(sync.nextLoad() == nil)
    sync.loadOlder()
    #expect(sync.isLoadingOlder)
    #expect(sync.nextLoad() == TranscriptSync.Load(until: nil))
    #expect(sync.nextLoad() == nil)
    sync.receiveOlder(places(881...940), older: true)
    #expect(!sync.isLoadingOlder)
    #expect(shown == places(881...1000))
    #expect(sync.nextLoad() == nil)
  }

  @Test mutating func `Many older items push the newest ones out of the window`() {
    openLongChat()
    for first in stride(from: 881, through: 581, by: -60) {
      sync.loadOlder()
      _ = sync.nextLoad()
      sync.receiveOlder(places(first...first + 59), older: true)
      #expect(shown.first == place(first))
      #expect(shown.count <= TranscriptWindow.mostItems)
    }
    #expect(!sync.showsEnd)
    sync.showEnd()
    #expect(sync.showsEnd)
    #expect(shown.last == place(1000))
  }

  @Test mutating func `After a failed load, the owner can try again`() {
    openLongChat()
    sync.loadOlder()
    _ = sync.nextLoad()
    sync.loadDidFail()
    #expect(sync.hasOlderFailed)
    #expect(!sync.isLoadingOlder)
    #expect(sync.nextLoad() == nil)
    sync.loadOlder()
    #expect(!sync.hasOlderFailed)
    #expect(sync.nextLoad() != nil)
  }

  @Test mutating func `Without older items, there is nothing to load`() {
    sync.receive(places(1...5), older: false)
    #expect(!sync.hasOlder)
    sync.loadOlder()
    #expect(!sync.isLoadingOlder)
    #expect(sync.nextLoad() == nil)
  }

  // MARK: - Jumps

  @Test mutating func `A jump to a loaded item needs no load`() {
    openLongChat()
    sync.jump(to: place(950))
    #expect(sync.jump == nil)
    #expect(sync.landing?.item == place(950).id)
    #expect(sync.nextLoad() == nil)
    #expect(sync.showsEnd)
  }

  @Test mutating func `A jump asks again until it has the item`() {
    openLongChat()
    sync.jump(to: place(300))
    #expect(sync.jump == .loading)
    #expect(sync.nextLoad() == TranscriptSync.Load(until: 3000))
    sync.receiveOlder(places(500...940), older: true)
    #expect(sync.jump == .loading)
    #expect(sync.landing == nil)
    #expect(shown == places(941...1000))
    #expect(sync.nextLoad() == TranscriptSync.Load(until: 3000))
    sync.receiveOlder(places(290...499), older: true)
    #expect(sync.jump == nil)
    #expect(sync.landing?.item == place(300).id)
    #expect(shown.contains(place(300)))
    #expect(shown.count <= TranscriptWindow.mostItems)
    #expect(!sync.showsEnd)
    #expect(sync.nextLoad() == nil)
  }

  @Test mutating func `The same jump again lands again`() {
    openLongChat()
    sync.jump(to: place(950))
    let first = sync.landing
    sync.jump(to: place(950))
    #expect(sync.landing != first)
  }

  @Test mutating func `An item that the chat does not have any more ends the jump`() {
    openLongChat()
    sync.jump(to: Place(id: ItemID(rawValue: "gone"), pos: 9005))
    _ = sync.nextLoad()
    sync.receiveOlder(places(900...940), older: true)
    #expect(sync.jump == .missing)
    #expect(sync.landing == nil)
    #expect(sync.nextLoad() == nil)
  }

  @Test mutating func `The start of the chat ends a jump to a missing item`() {
    openLongChat()
    sync.jump(to: Place(id: ItemID(rawValue: "gone"), pos: -5))
    _ = sync.nextLoad()
    sync.receiveOlder(places(1...940), older: false)
    #expect(sync.jump == .missing)
  }

  @Test mutating func `A new jump replaces the old one, also while a load runs`() {
    openLongChat()
    sync.jump(to: place(300))
    _ = sync.nextLoad()
    sync.jump(to: place(700))
    #expect(sync.nextLoad() == nil)
    sync.receiveOlder(places(500...940), older: true)
    #expect(sync.landing?.item == place(700).id)
    #expect(sync.nextLoad() == nil)
  }

  @Test mutating func `A cancelled jump does not land and loads no more`() {
    openLongChat()
    sync.jump(to: place(300))
    _ = sync.nextLoad()
    sync.cancelJump()
    #expect(sync.jump == nil)
    sync.receiveOlder(places(500...940), older: true)
    #expect(shown == places(941...1000))
    #expect(sync.landing == nil)
    #expect(sync.nextLoad() == nil)
    sync.loadOlder()
    #expect(shown.first == place(881))
    #expect(sync.nextLoad() == nil)
  }

  @Test mutating func `A jump that failed can go on`() {
    openLongChat()
    sync.jump(to: place(300))
    _ = sync.nextLoad()
    sync.loadDidFail()
    #expect(sync.jump == .failed)
    #expect(sync.nextLoad() == nil)
    sync.retryJump()
    #expect(sync.jump == .loading)
    #expect(sync.nextLoad() == TranscriptSync.Load(until: 3000))
  }

  /// Else the app would ask for ever.
  @Test mutating func `An answer without progress is a failure`() {
    openLongChat()
    sync.jump(to: place(300))
    _ = sync.nextLoad()
    sync.receiveOlder([], older: true)
    #expect(sync.jump == .failed)
    #expect(sync.nextLoad() == nil)
  }

  @Test mutating func `A jump waits for the chat`() {
    sync.jump(to: place(300))
    #expect(sync.jump == .loading)
    #expect(sync.nextLoad() == nil)
    openLongChat()
    #expect(sync.jump == .loading)
    #expect(sync.nextLoad() == TranscriptSync.Load(until: 3000))
  }

  @Test mutating func `The way to the end ends a jump`() {
    openLongChat()
    sync.jump(to: place(300))
    sync.showEnd()
    #expect(sync.jump == nil)
    #expect(sync.nextLoad() == nil)
  }

  // MARK: - Items that arrive

  private mutating func jumpFar() {
    openLongChat()
    sync.jump(to: place(300))
    _ = sync.nextLoad()
    sync.receiveOlder(places(290...940), older: true)
  }

  @Test mutating func `A new item does not change a window that is away from the end`() {
    jumpFar()
    let before = shown
    sync.update([place(1001)], removed: [])
    #expect(shown == before)
    #expect(sync.places.last == place(1001))
    sync.showEnd()
    #expect(shown.last == place(1001))
  }

  @Test mutating func `A removed item goes away, and a moved one moves`() {
    sync.receive(places(1...3), older: false)
    sync.update([Place(id: place(1).id, pos: 99)], removed: [place(2).id])
    #expect(shown == [place(3), Place(id: place(1).id, pos: 99)])
  }

  // MARK: - Reconnects

  @Test mutating func `A reconnect at the end shows the new items`() {
    openLongChat()
    sync.streamDidEnd()
    sync.receive(places(942...1002), older: true)
    #expect(shown == places(942...1002))
    #expect(sync.nextLoad() == nil)
  }

  @Test mutating func `A jump goes on after a reconnect`() {
    openLongChat()
    sync.jump(to: place(300))
    _ = sync.nextLoad()
    sync.streamDidEnd()
    #expect(sync.jump == .loading)
    #expect(sync.nextLoad() == nil)
    openLongChat()
    #expect(sync.nextLoad() == TranscriptSync.Load(until: 3000))
  }

  @Test mutating func `After a reconnect far from the end, the items stay and load again`() {
    jumpFar()
    let before = shown
    let first = before[0]
    sync.streamDidEnd()
    sync.receive(places(801...1005), older: true)
    #expect(shown == before)
    // The first position that shows, so that the items there are the ones of the server again.
    #expect(sync.nextLoad() == TranscriptSync.Load(until: first.pos))
    sync.receiveOlder(places(600...800), older: true)
    #expect(shown == before)
    #expect(sync.nextLoad() == TranscriptSync.Load(until: first.pos))
    // The item 310 went away in the meantime.
    sync.receiveOlder(places(200...599).filter { $0 != place(310) }, older: true)
    #expect(shown == before.filter { $0 != place(310) })
    #expect(sync.nextLoad() == nil)
    #expect(sync.places.first == place(200))
  }

  @Test mutating func `Old items go away when the server has nothing older`() {
    jumpFar()
    sync.streamDidEnd()
    sync.receive(places(990...1000), older: false)
    #expect(sync.places == places(990...1000))
    #expect(shown == places(990...1000))
    #expect(sync.showsEnd)
  }

  @Test mutating func `The way to the end works while the old items load again`() {
    jumpFar()
    sync.streamDidEnd()
    sync.receive(places(801...1005), older: true)
    sync.showEnd()
    #expect(shown.last == place(1005))
    #expect(sync.places.first == place(801))
    #expect(sync.nextLoad() == nil)
  }

  @Test mutating func `A late answer of an old stream changes nothing`() {
    openLongChat()
    sync.loadOlder()
    _ = sync.nextLoad()
    sync.streamDidEnd()
    sync.receiveOlder(places(881...940), older: true)
    #expect(sync.places == places(941...1000))
    #expect(!sync.isLoadingOlder)
  }

  /// A page of a past chat can have more items than the app shows well.
  @Test mutating func `A long first page shows only its end`() {
    sync.receive(places(1...1000), older: false)
    #expect(shown.last == place(1000))
    #expect(shown.count <= TranscriptWindow.mostItems)
    #expect(sync.hasOlder)
  }
}
