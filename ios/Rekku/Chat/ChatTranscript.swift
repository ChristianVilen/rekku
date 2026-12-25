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
  /// The oldest item that shows. `nil` for all items.
  @State private var firstShown: ItemID?
  /// The oldest item at the tap on "Load older". The view returns to it when older items arrive.
  @State private var itemBelowButton: ItemID?
  /// The newest item that the owner had on the screen before the chat went on without them. `nil`
  /// while they are at the end.
  @State private var lastSeenItem: ItemID?
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  /// The app gets slow when many more items show.
  private static let maxShown = 200
  /// How many items stay when there are more than `maxShown`.
  private static let keptCount = 100
  private static let olderCount = 60

  var body: some View {
    let shownItems = chat.items[firstShownIndex...]
    ScrollView {
      // Not a lazy stack. That only estimates the height of the rows that are not on the screen, and
      // a wrong estimate puts the end of the chat where nothing is: then the chat is empty.
      VStack(alignment: .leading, spacing: 12) {
        if chat.hasOlder || shownItems.startIndex > 0 {
          LoadOlderButton(
            isLoading: chat.isLoadingOlder, hasFailed: chat.hasOlderFailed, action: loadOlder)
        }
        ForEach(shownItems, content: row)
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
      if followsEnd, end.isAway { position.scrollTo(edge: .bottom) }
    }
    // Both in one value: the older items arrive in the same update that ends the load.
    .onChange(of: OlderItems(first: shownItems.first?.id, isLoading: chat.isLoadingOlder)) {
      _, older in
      guard let itemBelowButton, !older.isLoading else { return }
      self.itemBelowButton = nil
      // The button stays the first row, so without this the view shows the start of the new items.
      if older.first != itemBelowButton { position.scrollTo(id: itemBelowButton, anchor: .top) }
    }
    .onChange(of: chat.items.last?.id) { previous, _ in
      // The new item itself can push the end off the screen, and then it counts as new.
      if !followsEnd, lastSeenItem == nil { lastSeenItem = previous }
      if followsEnd, shownItems.count > Self.maxShown {
        firstShown = shownItems.suffix(Self.keptCount).first?.id
      }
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

  private var firstShownIndex: Int {
    guard let firstShown else { return 0 }
    return chat.items.firstIndex { $0.id == firstShown } ?? 0
  }

  private func loadOlder() {
    let index = firstShownIndex
    let firstItem = chat.items.isEmpty ? nil : chat.items[index].id
    if index > 0 {
      firstShown = index > Self.olderCount ? chat.items[index - Self.olderCount].id : nil
    } else if !chat.loadOlder() {
      return
    }
    followsEnd = false
    itemBelowButton = firstItem
  }
}

private struct OlderItems: Equatable {
  let first: ItemID?
  let isLoading: Bool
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
  let hasFailed: Bool
  let action: () -> Void

  var body: some View {
    Button(action: action) {
      ZStack {
        if isLoading {
          ProgressView()
        } else if hasFailed {
          VStack(spacing: 2) {
            Text("The older items did not load.")
              .font(.footnote)
              .foregroundStyle(Theme.muted)
            Text("Try again")
              .foregroundStyle(Theme.accent)
          }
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
