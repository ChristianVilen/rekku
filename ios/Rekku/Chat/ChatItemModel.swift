import Observation
import RekkuProtocol

/// One row of a chat. Each row has its own object, so text that streams into one item redraws
/// only that row.
@MainActor
@Observable
final class ChatItemModel: Identifiable {
  /// The content that `openItem` gives.
  enum Detail: Equatable {
    case loading
    case loaded(sections: [DetailSection], isCut: Bool)
    case failed(String)
  }

  let id: ItemID
  private(set) var item: ChatItem
  /// `nil` until the owner opens the item, and again after the item changed.
  var detail: Detail?

  init(_ item: ChatItem) {
    id = item.id
    self.item = item
  }

  /// Replaces the item. Returns `true` when its place in the chat changed.
  func replace(with new: ChatItem) -> Bool {
    guard new != item else { return false }
    let hasMoved = new.pos != item.pos
    item = new
    if detail != nil { detail = nil }
    return hasMoved
  }

  /// Adds streamed text. Returns `false` when `offset`, in UTF-8 bytes, is not the end of the
  /// text.
  func append(_ text: String, at offset: Int) -> Bool {
    guard item.text.utf8.count == offset else { return false }
    item.text += text
    return true
  }
}
