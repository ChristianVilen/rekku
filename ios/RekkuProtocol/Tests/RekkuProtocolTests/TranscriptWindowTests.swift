import RekkuProtocol
import Testing

@Suite struct TranscriptWindowTests {
  private var window = TranscriptWindow()
  /// 1000 items with the positions 10, 20, …
  private let many = (1...1000).map { $0 * 10 }

  private func range(in positions: [Int]) -> Range<Int> { window.range(in: positions) }

  @Test func `At first, all items show, also new ones`() {
    #expect(range(in: [10, 20]) == 0..<2)
    #expect(range(in: [10, 20, 30]) == 0..<3)
    #expect(range(in: []) == 0..<0)
    #expect(window.showsEnd)
  }

  @Test mutating func `A far item shows with a limited number of items around it`() {
    window.show(around: 3000, in: many)
    let range = range(in: many)
    #expect(range.contains(299))
    #expect(range.lowerBound > 0)
    #expect(range.count <= TranscriptWindow.mostItems)
    #expect(!window.showsEnd)
  }

  @Test mutating func `An item that shows already changes nothing`() {
    let before = window
    window.show(around: 30, in: [10, 20, 30])
    #expect(window == before)
  }

  @Test mutating func `An item near the end shows together with the end`() {
    window.trimToEnd(in: many)
    window.show(around: 8800, in: many)
    #expect(range(in: many).contains(879))
    #expect(range(in: many).upperBound == 1000)
    #expect(window.showsEnd)
  }

  @Test mutating func `New items do not come into a window that is away from the end`() {
    window.show(around: 3000, in: many)
    let before = range(in: many)
    #expect(range(in: many + [10_010, 10_020]) == before)
  }

  @Test mutating func `The window moves to older items and stays small`() {
    window.trimToEnd(in: many)
    var lowest = range(in: many).lowerBound
    while lowest > 0 {
      window.showOlder(in: many)
      #expect(range(in: many).lowerBound < lowest)
      #expect(range(in: many).count <= TranscriptWindow.mostItems)
      lowest = range(in: many).lowerBound
    }
    #expect(!window.showsEnd)
  }

  @Test mutating func `The window moves to newer items until it has the end again`() {
    window.show(around: 3000, in: many)
    var highest = range(in: many).upperBound
    while !window.showsEnd {
      window.showNewer(in: many)
      #expect(range(in: many).upperBound > highest)
      #expect(range(in: many).count <= TranscriptWindow.mostItems)
      highest = range(in: many).upperBound
    }
    #expect(range(in: many + [10_010]).upperBound == 1001)
  }

  @Test mutating func `The end shows only the newest items`() {
    window.show(around: 3000, in: many)
    window.showEnd(in: many)
    #expect(window.showsEnd)
    #expect(range(in: many).upperBound == 1000)
    #expect(range(in: many).count <= TranscriptWindow.mostItems)
  }

  /// Else the items that a jump loads would all show.
  @Test mutating func `After the start is held, older items that arrive do not show`() {
    window.holdStart(in: [500, 510])
    #expect(range(in: [100, 200, 500, 510, 520]) == 2..<5)
  }

  @Test mutating func `The first or the last item of the window can go away`() {
    window.show(around: 3000, in: many)
    let shown = many[range(in: many)]
    let left = many.filter { $0 != shown.first && $0 != shown.last }
    #expect(range(in: left).count == shown.count - 2)
  }

  @Test mutating func `When all items of the window are gone, the end shows`() {
    window.show(around: 3000, in: many)
    window.settle(in: [20_000, 20_010])
    #expect(range(in: [20_000, 20_010]) == 0..<2)
    #expect(window.showsEnd)
  }

  @Test mutating func `A few items are not trimmed`() {
    window.trimToEnd(in: [10, 20])
    #expect(range(in: [10, 20]) == 0..<2)
  }
}
