/// The part of the loaded items that a chat shows. The view of a chat gets slow with many rows, so the
/// window can be away from both ends of the loaded items.
///
/// It keeps positions and not items, because an item can go away. Each function gets the positions of
/// all loaded items, sorted.
public struct TranscriptWindow: Equatable, Sendable {
  /// The view gets slow with many more.
  public static let mostItems = 200
  /// How many of the newest items show after the window was away or too large.
  private static let endCount = 100
  /// How many items one tap on "Load older" or "Show newer" adds.
  private static let step = 60
  /// How many items show before the target of a jump.
  private static let itemsBefore = 40

  /// The oldest position that shows. `nil` for all loaded items from the start.
  private var first: Int?
  /// The newest position that shows. `nil` when the window goes to the end of the chat.
  private var last: Int?

  public init() {}

  /// `true` when new items show.
  public var showsEnd: Bool { last == nil }

  /// The places of the items that show.
  public func range(in positions: [Int]) -> Range<Int> {
    let start = first.map { first in positions.partition { $0 >= first } } ?? 0
    let end = last.map { last in positions.partition { $0 > last } } ?? positions.count
    return start..<max(start, end)
  }

  /// Keeps the oldest item that shows, so that older items that arrive do not show.
  public mutating func holdStart(in positions: [Int]) {
    let range = range(in: positions)
    if !range.isEmpty { first = positions[range.lowerBound] }
  }

  public mutating func showOlder(in positions: [Int]) {
    let range = range(in: positions)
    guard !range.isEmpty else { return }
    let start = max(0, range.lowerBound - Self.step)
    first = positions[start]
    if range.upperBound - start > Self.mostItems {
      last = positions[start + Self.mostItems - 1]
    }
  }

  public mutating func showNewer(in positions: [Int]) {
    let range = range(in: positions)
    guard !range.isEmpty else { return }
    let end = min(positions.count, range.upperBound + Self.step)
    last = end == positions.count ? nil : positions[end - 1]
    if end - range.lowerBound > Self.mostItems {
      first = positions[end - Self.mostItems]
    }
  }

  /// Shows the item at `position`, together with the end of the chat when that is near.
  public mutating func show(around position: Int, in positions: [Int]) {
    let target = positions.partition { $0 >= position }
    let range = range(in: positions)
    guard target < positions.count, range.count > Self.mostItems || !range.contains(target)
    else { return }
    let start = max(0, target - Self.itemsBefore)
    first = positions[start]
    if positions.count - start <= Self.mostItems {
      last = nil
    } else {
      last = positions[start + Self.endCount - 1]
    }
  }

  public mutating func showEnd(in positions: [Int]) {
    last = nil
    first = positions.isEmpty ? nil : positions[max(0, positions.count - Self.endCount)]
  }

  /// Lets go of the oldest items when too many show together with the end.
  public mutating func trimToEnd(in positions: [Int]) {
    if showsEnd, range(in: positions).count > Self.mostItems { showEnd(in: positions) }
  }

  /// Goes to the end when none of the items of the window is there any more. Call it after items went
  /// away.
  public mutating func settle(in positions: [Int]) {
    let range = range(in: positions)
    if range.isEmpty {
      showEnd(in: positions)
    } else if range.upperBound == positions.count, let last, last >= positions[positions.count - 1]
    {
      self.last = nil
    }
  }
}

extension [Int] {
  /// The first index whose element is in the second part, in which `belongs` is `true` for all.
  fileprivate func partition(_ belongs: (Int) -> Bool) -> Int {
    var low = startIndex
    var high = endIndex
    while low < high {
      let middle = low + (high - low) / 2
      if belongs(self[middle]) { high = middle } else { low = middle + 1 }
    }
    return low
  }
}
