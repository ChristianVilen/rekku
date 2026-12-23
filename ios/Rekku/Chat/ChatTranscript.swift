import RekkuProtocol
import SwiftUI

/// The items of a chat, oldest first, with older items on request. It follows the end of the chat
/// until the owner scrolls away from it or opens an item.
struct ChatTranscript: View {
  let chat: ChatModel
  /// The height of what floats over the top of the chat.
  let topOverlayHeight: CGFloat
  @Binding var isEndVisible: Bool

  @State private var position = ScrollPosition(idType: ItemID.self)
  @State private var followsEnd = true
  @State private var tail: TranscriptTail
  @State private var scrollGuard = ScrollGuard()
  /// The oldest item at the tap on "Load older". The view returns to it when older items arrive.
  @State private var itemBelowButton: ItemID?
  /// The newest item that the owner had on the screen before the chat went on without them. `nil`
  /// while they are at the end.
  @State private var lastSeenItem: ItemID?
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  init(chat: ChatModel, topOverlayHeight: CGFloat, isEndVisible: Binding<Bool>) {
    self.chat = chat
    self.topOverlayHeight = topOverlayHeight
    _isEndVisible = isEndVisible
    _tail = State(initialValue: TranscriptTail(items: chat.items))
  }

  var body: some View {
    ScrollView {
      LazyVStack(alignment: .leading, spacing: 12) {
        if chat.hasOlder {
          LoadOlderButton(isLoading: chat.isLoadingOlder, action: loadOlder)
        }
        let tailIndex = tail.startIndex(in: chat.items)
        ForEach(chat.items[..<tailIndex], content: row)
        VStack(alignment: .leading, spacing: 12) {
          ForEach(chat.items[tailIndex...], content: row)
        }
        .scrollTargetLayout()
      }
      .scrollTargetLayout()
      .padding(.top, 12)
      .padding(.bottom, 20)
    }
    .contentMargins(.top, topOverlayHeight, for: .scrollContent)
    .scrollPosition($position)
    .defaultScrollAnchor(.bottom, for: .initialOffset)
    .defaultScrollAnchor(.bottom, for: .alignment)
    .scrollDismissesKeyboard(.interactively)
    .onScrollGeometryChange(for: Bool.self, of: \.isAtEnd) { _, isAtEnd in
      isEndVisible = isAtEnd
      lastSeenItem = isAtEnd ? nil : lastSeenItem ?? chat.items.last?.id
    }
    .onScrollPhaseChange { old, new, context in
      if new == .interacting {
        if context.geometry.isAtEnd { lastSeenItem = nil }
        followsEnd = false
      } else if new == .idle, old != .animating {
        followsEnd = context.geometry.isAtEnd
      }
    }
    // Also when the controls under the chat grow, which `defaultScrollAnchor` does not handle.
    .onScrollGeometryChange(for: EndPosition.self, of: \.endPosition) { _, end in
      scrollGuard.isAway = end.isAway
      guard followsEnd, end.isAway else { return }
      if scrollGuard.allowsScroll(to: end.offset) {
        position.scrollTo(edge: .bottom)
      }
      scrollGuard.checkLater {
        if followsEnd { position.scrollTo(edge: .bottom) }
      }
    }
    // Both in one value: the older items arrive in the same update that ends the load.
    .onChange(of: OlderItems(first: chat.items.first?.id, isLoading: chat.isLoadingOlder)) {
      _, older in
      guard let itemBelowButton, !older.isLoading else { return }
      self.itemBelowButton = nil
      // The button stays the first row, so without this the view shows the start of the new items.
      if older.first != itemBelowButton { position.scrollTo(id: itemBelowButton, anchor: .top) }
    }
    .onChange(of: chat.items.last?.id) { previous, _ in
      // The new item itself can push the end off the screen, and then it counts as new.
      if !followsEnd, lastSeenItem == nil { lastSeenItem = previous }
      if followsEnd { tail.shorten(for: chat.items) }
      // The owner's own prompt, which can arrive while the owner reads older items.
      guard let last = chat.items.last?.item, last.kind == .prompt, last.from == nil else { return }
      followsEnd = true
      position.scrollTo(edge: .bottom)
    }
    .overlay(alignment: .bottomTrailing) {
      ZStack {
        if !isEndVisible, !followsEnd {
          JumpToEndButton(hasNewItems: hasNewItems, action: jumpToEnd)
            .transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.9)))
        }
      }
      .animation(.spring(duration: 0.2, bounce: 0), value: isEndVisible || followsEnd)
      .padding(.trailing, 14)
      .padding(.bottom, 8)
    }
  }

  /// The margins are part of the row. A row that does not fill the width of the scroll view makes
  /// it scroll sideways to the row when an item opens.
  private func row(_ model: ChatItemModel) -> some View {
    ChatItemRow(
      model: model,
      onToggle: { followsEnd = false },
      onLoadDetail: { chat.loadDetail(of: model) },
      onOpenImage: { chat.openImage = $0 }
    )
    .padding(.horizontal, 16)
    .frame(maxWidth: ChatLayout.maxWidth, alignment: .leading)
    .frame(maxWidth: .infinity)
  }

  private var hasNewItems: Bool {
    guard let lastSeenItem else { return false }
    return chat.items.last?.id != lastSeenItem
  }

  private func jumpToEnd() {
    followsEnd = true
    withAnimation(reduceMotion ? nil : .smooth(duration: 0.3)) {
      position.scrollTo(edge: .bottom)
    }
  }

  private func loadOlder() {
    let firstItem = chat.items.first?.id
    guard chat.loadOlder() else { return }
    followsEnd = false
    itemBelowButton = firstItem
  }
}

private struct OlderItems: Equatable {
  let first: ItemID?
  let isLoading: Bool
}

/// The newest items, which a plain stack shows and not the lazy one. A lazy stack only estimates
/// the height of its rows, and with little space for the chat it often scrolled past the real end,
/// where nothing is. The place where the tail starts changes rarely, because a row that moves
/// between the stacks forgets that it is open.
private struct TranscriptTail {
  private static let shortCount = 12
  private static let maxCount = 40

  private var start: ItemID?

  @MainActor
  init(items: [ChatItemModel]) {
    start = items.suffix(Self.shortCount).first?.id
  }

  @MainActor
  func startIndex(in items: [ChatItemModel]) -> Int {
    items.lastIndex { $0.id == start } ?? max(items.count - Self.shortCount, 0)
  }

  @MainActor
  mutating func shorten(for items: [ChatItemModel]) {
    let index = items.lastIndex { $0.id == start }
    guard index.map({ items.count - $0 > Self.maxCount }) ?? true else { return }
    self = TranscriptTail(items: items)
  }
}

/// Stops an endless layout. When the chat has very little height, for example with the keyboard and
/// a request open, the lazy stack can estimate another height after each scroll and jump between
/// two values. Each value then asks for a new scroll. So the same end gets one scroll in half a
/// second. A scroll that it refused can leave the view past the end, where the chat is empty, so it
/// looks again when the layout is quiet.
@MainActor
private final class ScrollGuard {
  /// `true` when the view was not at the end at its last change.
  var isAway = false
  private var recentEnds: [Int: ContinuousClock.Instant] = [:]
  private var check: Task<Void, Never>?

  /// Calls `scroll` when the view is still away from the end after the layout is quiet.
  func checkLater(scroll: @escaping @MainActor () -> Void) {
    guard check == nil else { return }
    check = Task {
      try? await Task.sleep(for: .milliseconds(150))
      check = nil
      if isAway { scroll() }
    }
  }

  func allowsScroll(to end: CGFloat) -> Bool {
    let now = ContinuousClock.now
    recentEnds = recentEnds.filter { now - $0.value < .milliseconds(500) }
    let key = Int(end.rounded())
    guard recentEnds[key] == nil else { return false }
    recentEnds[key] = now
    return true
  }
}

private struct EndPosition: Equatable {
  let offset: CGFloat
  /// `true` when the view is not exactly at the end.
  let isAway: Bool
}

extension ScrollGeometry {
  fileprivate var endPosition: EndPosition {
    EndPosition(offset: endOffset, isAway: abs(contentOffset.y - endOffset) > 1)
  }

  /// The offset that shows the end of the content just above the bottom inset. `containerSize`
  /// is the space between the insets, and `contentOffset` counts from above the top inset.
  fileprivate var endOffset: CGFloat {
    contentSize.height - containerSize.height - contentInsets.top
  }

  fileprivate var isAtEnd: Bool {
    contentOffset.y >= endOffset - 60
  }
}

private struct JumpToEndButton: View {
  let hasNewItems: Bool
  let action: () -> Void

  var body: some View {
    Button(action: action) {
      Image(systemName: "chevron.down")
        .fontWeight(.semibold)
        .foregroundStyle(Theme.text)
        .frame(width: 44, height: 44)
        .floatingCard(cornerRadius: 22)
        .contentShape(.circle)
    }
    .buttonStyle(.plain)
    .overlay(alignment: .topTrailing) {
      if hasNewItems {
        Circle()
          .fill(Theme.accent)
          .frame(width: 12, height: 12)
          .allowsHitTesting(false)
      }
    }
    .accessibilityLabel("Go to the end")
    .accessibilityValue(hasNewItems ? "New items" : "")
  }
}

private struct LoadOlderButton: View {
  let isLoading: Bool
  let action: () -> Void

  var body: some View {
    Button(action: action) {
      ZStack {
        if isLoading {
          ProgressView()
        } else {
          Text("Load older")
            .foregroundStyle(Theme.accent)
        }
      }
      .frame(maxWidth: .infinity, minHeight: 44)
      .contentShape(.rect)
    }
    .disabled(isLoading)
  }
}
