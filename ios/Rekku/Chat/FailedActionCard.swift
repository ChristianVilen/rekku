import RekkuProtocol
import SwiftUI

/// An action that failed. It keeps the content of a prompt until the owner decides.
struct FailedActionCard: View {
  let failure: ActionOutbox.Entry
  /// The agent of the action, where the card is not in the chat of that agent.
  var agentTitle: String? = nil
  let canRetry: Bool
  let onRetry: () -> Void
  let onEdit: (PromptContent) -> Void
  let onOpenImage: (ChatImage) -> Void
  let onDismiss: () -> Void

  var body: some View {
    let content = failure.action.ownContent
    ProblemCard(
      title: String(localized: "“\(failure.action.summary)” failed"), subtitle: agentTitle,
      message: failure.problem?.message ?? "", content: content, onOpenImage: onOpenImage
    ) {
      // The same text stays too long.
      if failure.action.canTryAgain, failure.problem != .tooLong {
        Button("Try again", action: onRetry)
          .disabled(!canRetry)
      }
      if let content {
        Button("Edit") { onEdit(content) }
      }
      Button("Dismiss", action: onDismiss)
    }
  }
}

/// Something that did not work, with the prompt that did not go out, and the buttons for it.
struct ProblemCard<Buttons: View>: View {
  let title: String
  var subtitle: String? = nil
  let message: String
  var content: PromptContent? = nil
  var onOpenImage: (ChatImage) -> Void = { _ in }
  @ViewBuilder let buttons: Buttons

  var body: some View {
    VStack(alignment: .leading, spacing: 4) {
      Label {
        VStack(alignment: .leading, spacing: 2) {
          Text(title)
            .fontWeight(.semibold)
          if let subtitle {
            Text(subtitle)
              .foregroundStyle(Theme.muted)
              .lineLimit(2)
          }
          Text(message)
        }
      } icon: {
        Image(systemName: "exclamationmark.triangle.fill")
          .foregroundStyle(Theme.waiting)
      }
      .font(.footnote)
      if let content {
        ImageThumbnailRow(images: content.images, onOpen: onOpenImage)
        if !content.text.isEmpty {
          Text(verbatim: content.text)
            .lineLimit(3)
        }
        FileNames(files: content.files)
      }
      HStack(spacing: 0) { buttons }
        .buttonStyle(CardTextButtonStyle())
        .padding(.horizontal, -10)
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .padding(.horizontal, 14)
    .padding(.top, 12)
    .background(Theme.panel, in: .rect(cornerRadius: 12))
    .overlay {
      RoundedRectangle(cornerRadius: 12)
        .strokeBorder(Theme.border, lineWidth: 1)
        .allowsHitTesting(false)
    }
    .onAppear {
      AccessibilityNotification.Announcement("\(title). \(message)").post()
    }
  }
}
