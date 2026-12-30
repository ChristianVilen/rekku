import RekkuProtocol
import SwiftUI

/// The items of a chat, oldest first, with older items on request. It follows the end of the chat
/// until the owner scrolls away from it, opens an item, or jumps to an item. After a jump to a far
/// item, only the items around it show.
struct ChatTranscript: View {
  let transcript: TranscriptModel
  /// The height of what floats over the top of the chat.
  let topOverlayHeight: CGFloat
  @Binding var isEndVisible: Bool
  /// `nil` when the items have no more content than their text.
  let onLoadDetail: ((ChatItemModel) -> Void)?
  let onOpenImage: (ChatImage) -> Void

  @State private var position = ScrollPosition(idType: ItemID.self)
  @State private var followsEnd = true
  /// `true` at the end of the items that show, which can be far from the end of the chat.
  @State private var isAtLastItem = true
  /// The item next to the button that the owner tapped. The view returns to it when the other items
  /// are there.
  @State private var keptItem: KeptItem?
  /// The newest item that the owner had on the screen before the chat went on without them. `nil`
  /// while they are at the end.
  @State private var lastSeenItem: ItemID?
  /// The target of the last jump, for a moment.
  @State private var markedItem: ItemID?
  @State private var landings = 0
  @AccessibilityFocusState private var focusedItem: ItemID?
  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    let items = transcript.shownItems
    ScrollView {
      // Not a lazy stack. That only estimates the height of the rows that are not on the screen, and
      // a wrong estimate puts the end of the chat where nothing is: then the chat is empty.
      VStack(alignment: .leading, spacing: 12) {
        if transcript.hasOlder {
          LoadOlderButton(
            isLoading: transcript.isLoadingOlder, hasFailed: transcript.hasOlderFailed,
            action: loadOlder)
        }
        ForEach(items, content: row)
        if !transcript.showsEnd {
          ShowNewerButton(action: showNewer)
        }
      }
      .scrollTargetLayout()
      .padding(.bottom, 20)
    }
    // The space also stays over the target of a jump.
    .contentMargins(.top, topOverlayHeight + 12, for: .scrollContent)
    .scrollPosition($position)
    .defaultScrollAnchor(.bottom, for: .initialOffset)
    .defaultScrollAnchor(.bottom, for: .alignment)
    .scrollDismissesKeyboard(.interactively)
    .onScrollGeometryChange(for: Bool.self, of: \.isAtEnd) { _, isAtEnd in
      isAtLastItem = isAtEnd
    }
    .onChange(of: isAtLastItem && transcript.showsEnd) { _, isAtEnd in
      isEndVisible = isAtEnd
      lastSeenItem = isAtEnd ? nil : lastSeenItem ?? transcript.newestItem
    }
    .onScrollPhaseChange { old, new, context in
      let isAtEnd = context.geometry.isAtEnd && transcript.showsEnd
      if new == .interacting {
        if isAtEnd { lastSeenItem = nil }
        followsEnd = false
      } else if new == .idle, old != .animating {
        followsEnd = isAtEnd
      }
    }
    // Also when the controls under the chat grow, which `defaultScrollAnchor` does not handle.
    .onScrollGeometryChange(for: EndPosition.self, of: \.endPosition) { _, end in
      if followsEnd, end.isAway { position.scrollTo(edge: .bottom) }
    }
    // All in one value, because only one of them can say where the view goes. The older items arrive
    // in the same update that ends the load.
    .onChange(
      of: ShownPart(
        first: items.first?.id, last: items.last?.id, isLoadingOlder: transcript.isLoadingOlder,
        landing: transcript.landing, endRequests: transcript.endRequests), initial: true
    ) { old, new in
      if let landing = new.landing {
        let wasThere = old.landing == nil && old.first == new.first && old.last == new.last
        land(on: landing, isAnimated: wasThere && !reduceMotion)
      } else if old.endRequests != new.endRequests {
        keptItem = nil
        followsEnd = true
        position.scrollTo(edge: .bottom)
      } else if !new.isLoadingOlder {
        returnToKeptItem(in: new)
      }
    }
    .onChange(of: transcript.newestItem) { previous, newest in
      // The new item itself can push the end off the screen, and then it counts as new.
      if !followsEnd, lastSeenItem == nil { lastSeenItem = previous }
      if followsEnd { transcript.trimToEnd() }
      // The owner's own prompt, which can arrive while the owner reads older items.
      guard transcript.showsEnd, let newest, let last = transcript.item(for: newest)?.item,
        last.kind == .prompt, last.from == nil
      else { return }
      followsEnd = true
      position.scrollTo(edge: .bottom)
    }
    .task(id: landings) {
      guard markedItem != nil else { return }
      try? await Task.sleep(for: .seconds(2))
      guard !Task.isCancelled else { return }
      withAnimation(reduceMotion ? nil : .easeOut(duration: 0.6)) { markedItem = nil }
    }
    .overlay(alignment: .top) {
      JumpStatusCard(
        jump: transcript.jump, onCancel: transcript.cancelJump, onRetry: transcript.retryJump
      )
      .padding(.top, topOverlayHeight + 8)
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
      onLoadDetail: onLoadDetail.map { load in { load(model) } },
      onOpenImage: onOpenImage
    )
    .padding(.horizontal, 16)
    .frame(maxWidth: ChatLayout.maxWidth, alignment: .leading)
    .background {
      if markedItem == model.id {
        RoundedRectangle(cornerRadius: 16)
          .fill(Theme.accent.opacity(0.22))
          .padding(.horizontal, 6)
          .padding(.vertical, -6)
      }
    }
    .frame(maxWidth: .infinity)
    .accessibilityFocused($focusedItem, equals: model.id)
  }

  private var hasNewItems: Bool {
    guard let lastSeenItem else { return false }
    return transcript.newestItem != lastSeenItem
  }

  private func land(on item: ItemID, isAnimated: Bool) {
    keptItem = nil
    followsEnd = false
    withAnimation(isAnimated ? .smooth(duration: 0.35) : nil) {
      position.scrollTo(id: item, anchor: .top)
    }
    markedItem = item
    landings += 1
    focusedItem = item
    transcript.didLand()
  }

  private func jumpToEnd() {
    guard transcript.showsEnd else {
      transcript.showEnd()
      return
    }
    transcript.cancelJump()
    followsEnd = true
    withAnimation(reduceMotion ? nil : .smooth(duration: 0.3)) {
      position.scrollTo(edge: .bottom)
    }
  }

  private func loadOlder() {
    followsEnd = false
    keptItem = transcript.shownItems.first.map { KeptItem(id: $0.id, edge: .top) }
    transcript.loadOlder()
  }

  private func showNewer() {
    followsEnd = false
    keptItem = transcript.shownItems.last.map { KeptItem(id: $0.id, edge: .bottom) }
    transcript.showNewer()
  }

  /// The button stays the first or the last row, so without this the view shows the other end of the
  /// items that arrived.
  private func returnToKeptItem(in part: ShownPart) {
    guard let keptItem else { return }
    self.keptItem = nil
    switch keptItem.edge {
    case .top:
      if part.first != keptItem.id { position.scrollTo(id: keptItem.id, anchor: .top) }
    case .bottom:
      if part.last != keptItem.id { position.scrollTo(id: keptItem.id, anchor: .bottom) }
    }
  }
}

private struct KeptItem: Equatable {
  let id: ItemID
  /// Where the item was on the screen.
  let edge: VerticalEdge
}

private struct ShownPart: Equatable {
  let first: ItemID?
  let last: ItemID?
  let isLoadingOlder: Bool
  let landing: ItemID?
  let endRequests: Int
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

private struct ShowNewerButton: View {
  let action: () -> Void

  var body: some View {
    Button(action: action) {
      Text("Show newer")
        .foregroundStyle(Theme.accent)
        .frame(maxWidth: .infinity, minHeight: 44)
        .contentShape(.rect)
    }
  }
}
