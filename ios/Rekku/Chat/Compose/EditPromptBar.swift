import SwiftUI

/// Above the compose box while it has a queued prompt and not the draft of the chat. **Save** is in
/// the place of the send button.
struct EditPromptBar: View {
  let isSaving: Bool
  let canCancel: Bool
  /// `true` when an open request takes an answer from the compose box.
  let blocksAnswer: Bool
  /// `true` when a cancel drops something.
  let hasChanges: Bool
  let onCancel: () -> Void

  @State private var asksToDrop = false

  var body: some View {
    HStack(spacing: 8) {
      Label {
        VStack(alignment: .leading, spacing: 2) {
          Text(isSaving ? "Saving the queued prompt…" : "Editing a queued prompt")
            .fontWeight(.semibold)
          if blocksAnswer {
            Text("Save or cancel first to write an answer.")
              .foregroundStyle(Theme.muted)
          }
        }
      } icon: {
        Image(systemName: "pencil")
          .foregroundStyle(Theme.accent)
      }
      .font(.footnote)
      .padding(.vertical, 8)
      .frame(maxWidth: .infinity, alignment: .leading)
      Button("Cancel") {
        if hasChanges {
          asksToDrop = true
        } else {
          onCancel()
        }
      }
      .buttonStyle(CardTextButtonStyle())
      .disabled(!canCancel || isSaving)
      .accessibilityLabel("Cancel the edit")
      .confirmationDialog(
        "Drop your changes to this prompt?", isPresented: $asksToDrop, titleVisibility: .visible
      ) {
        Button("Drop changes", role: .destructive, action: onCancel)
        Button("Keep editing", role: .cancel) {}
      }
    }
    .padding(.leading, 12)
    .padding(.trailing, 4)
    .background(Theme.panel, in: .rect(cornerRadius: 12))
    .overlay {
      RoundedRectangle(cornerRadius: 12)
        .strokeBorder(Theme.accent.opacity(0.45), lineWidth: 1)
        .allowsHitTesting(false)
    }
    .dynamicTypeSize(...DynamicTypeSize.accessibility1)
    .padding(.bottom, 8)
  }
}
