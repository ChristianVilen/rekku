import RekkuProtocol
import SwiftUI
import UIKit

/// Both versions of a text that changed on the Mac and on this device. Nothing goes out until the
/// owner chooses one.
struct DraftConflictCard: View {
  let isEdit: Bool
  /// The content of the compose box.
  let own: PromptContent
  let mac: PromptContent
  /// The two texts scroll in this height. The buttons always show.
  let maxTextHeight: CGFloat
  let onOpenImage: (ChatImage) -> Void
  let onChoose: (DraftSync.Side) -> Void

  /// A new text can come from the Mac just before the tap.
  @State private var armedContent: PromptContent?

  var body: some View {
    let device = UIDevice.current.localizedModel
    VStack(alignment: .leading, spacing: 8) {
      Label {
        Text(isEdit ? "The prompt also changed on the Mac" : "The draft also changed on the Mac")
          .fontWeight(.semibold)
          .fixedSize(horizontal: false, vertical: true)
      } icon: {
        Image(systemName: "exclamationmark.triangle.fill")
          .foregroundStyle(Theme.waiting)
      }
      .font(.footnote)
      FittingScrollView(maxHeight: maxTextHeight) {
        VStack(alignment: .leading, spacing: 10) {
          DraftVersion(title: "This \(device)", content: own, onOpenImage: onOpenImage)
          DraftVersion(title: "The Mac", content: mac, onOpenImage: onOpenImage)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
      }
      ViewThatFits(in: .horizontal) {
        HStack(spacing: 8) { buttons(device: device) }
        VStack(spacing: 8) { buttons(device: device) }
      }
      .buttonStyle(CardButtonStyle())
      .disabled(armedContent != mac)
    }
    .padding(12)
    .background(Theme.panel, in: .rect(cornerRadius: 12))
    .overlay {
      RoundedRectangle(cornerRadius: 12)
        .strokeBorder(Theme.waiting.opacity(0.45), lineWidth: 1)
        .allowsHitTesting(false)
    }
    .arm($armedContent, for: mac)
    .dynamicTypeSize(...DynamicTypeSize.accessibility1)
    .padding(.bottom, 8)
    .onAppear {
      AccessibilityNotification.Announcement(
        String(localized: "The text also changed on the Mac. Choose which one to use.")
      ).post()
    }
  }

  @ViewBuilder
  private func buttons(device: String) -> some View {
    Button("Use this \(device)'s") { onChoose(.phone) }
      .lineLimit(1)
    Button("Use the Mac's") { onChoose(.mac) }
      .lineLimit(1)
  }
}

private struct DraftVersion: View {
  let title: LocalizedStringKey
  let content: PromptContent
  let onOpenImage: (ChatImage) -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: 2) {
      Text(title)
        .font(.caption.weight(.semibold))
        .foregroundStyle(Theme.muted)
      ImageThumbnailRow(images: content.images, onOpen: onOpenImage)
      if !content.text.isEmpty {
        Text(verbatim: content.text)
          .font(.subheadline)
      }
      FileNames(files: content.files)
    }
  }
}
