import Foundation

/// What goes to the agent with one prompt.
public struct PromptContent: Equatable, Sendable {
  public var text: String
  public var images: [ChatImage]
  /// The attachments that the phone cannot show.
  public var files: [DraftFile]

  /// The server refuses a longer prompt.
  public static let maxTextBytes = 256 << 10

  public init(text: String, images: [ChatImage] = [], files: [DraftFile] = []) {
    self.text = text
    self.images = images
    self.files = files
  }

  public init(_ draft: Draft) {
    self.init(text: draft.text, images: draft.images ?? [], files: draft.files ?? [])
  }

  /// `true` when there is nothing to send.
  public var isBlank: Bool {
    text.allSatisfy(\.isWhitespace) && images.isEmpty && files.isEmpty
  }

  public var isTooLong: Bool { text.utf8.count > Self.maxTextBytes }

  /// Without the spaces and the empty lines around the text.
  public var trimmed: PromptContent {
    PromptContent(
      text: text.trimmingCharacters(in: .whitespacesAndNewlines), images: images, files: files)
  }

  /// `true` when both are the same for the owner. The Mac can know more about an image than the
  /// phone, so only the IDs count.
  public func matches(_ other: PromptContent) -> Bool {
    text == other.text && images.map(\.image) == other.images.map(\.image)
      && files.map(\.file) == other.files.map(\.file)
  }
}
