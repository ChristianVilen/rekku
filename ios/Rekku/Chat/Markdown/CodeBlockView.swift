import SwiftUI
import UIKit

/// Code that scrolls sideways, with a button that copies it.
struct CodeBlockView: View {
  let language: String?
  let code: String

  var body: some View {
    VStack(alignment: .leading, spacing: 0) {
      HStack {
        Text(verbatim: language ?? "")
          .font(.caption.weight(.medium))
          .foregroundStyle(Theme.muted)
        Spacer()
        CopyButton(text: code)
          .labelStyle(.iconOnly)
      }
      .padding(.leading, 12)
      ScrollView(.horizontal) {
        Text(verbatim: code)
          .font(.footnote.monospaced())
          .fixedSize()
          .textSelection(.enabled)
          .padding(.horizontal, 12)
          .padding(.bottom, 12)
      }
      .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
    }
    .background(Theme.well, in: .rect(cornerRadius: 12))
  }
}

/// Copies a text and shows a check mark for a moment.
struct CopyButton: View {
  let text: String

  @State private var copyCount = 0
  @State private var showsCheck = false

  var body: some View {
    Button {
      UIPasteboard.general.string = text
      copyCount += 1
    } label: {
      Label(
        showsCheck ? "Copied" : "Copy", systemImage: showsCheck ? "checkmark" : "doc.on.doc"
      )
      .contentTransition(.symbolEffect(.replace))
      .font(.footnote)
      .frame(minWidth: 44, minHeight: 36)
      .contentShape(.rect)
    }
    .buttonStyle(.borderless)
    .foregroundStyle(Theme.muted)
    .sensoryFeedback(.selection, trigger: copyCount)
    .task(id: copyCount) {
      guard copyCount > 0 else { return }
      showsCheck = true
      try? await Task.sleep(for: .seconds(1.5))
      guard !Task.isCancelled else { return }
      showsCheck = false
    }
  }
}
