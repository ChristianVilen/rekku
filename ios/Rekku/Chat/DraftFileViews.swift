import RekkuProtocol
import SwiftUI

/// The attachments of the next prompt that this device cannot show, above the text of the compose
/// box.
struct DraftFileStrip: View {
  let files: [DraftFile]
  /// `false` while a request is open. Then the files stay for the prompt after it.
  let canGoOut: Bool
  let onRemove: (DraftFile) -> Void

  var body: some View {
    ScrollView(.horizontal) {
      HStack(spacing: 6) {
        ForEach(files) { file in
          DraftFileChip(file: file) { onRemove(file) }
        }
      }
    }
    .scrollIndicators(.hidden)
    .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
    .opacity(canGoOut ? 1 : 0.45)
    .frame(maxWidth: .infinity, alignment: .leading)
  }
}

private struct DraftFileChip: View {
  let file: DraftFile
  let onRemove: () -> Void

  var body: some View {
    HStack(spacing: 0) {
      Label(file.name, systemImage: "paperclip")
        .labelIconToTitleSpacing(6)
        .lineLimit(1)
        .truncationMode(.middle)
        .frame(maxWidth: 220)
        .fixedSize(horizontal: true, vertical: false)
      Button(action: onRemove) {
        Image(systemName: "xmark")
          .font(.caption2.weight(.bold))
          .frame(width: 40, height: 44)
          .contentShape(.rect)
      }
      .buttonStyle(.plain)
      .accessibilityLabel("Remove \(file.name)")
    }
    .font(.footnote)
    .foregroundStyle(Theme.text)
    .padding(.leading, 10)
    .frame(height: 32)
    .background(Theme.raised, in: .rect(cornerRadius: 8))
    .overlay {
      RoundedRectangle(cornerRadius: 8)
        .strokeBorder(Theme.border, lineWidth: 1)
        .allowsHitTesting(false)
    }
    .padding(.vertical, 6)
  }
}

/// The names of the attachments of a prompt on a small card.
struct FileNames: View {
  let files: [DraftFile]

  var body: some View {
    ForEach(files) { file in
      Label(file.name, systemImage: "paperclip")
        .labelIconToTitleSpacing(6)
        .font(.footnote)
        .foregroundStyle(Theme.muted)
        .lineLimit(1)
        .truncationMode(.middle)
    }
  }
}
