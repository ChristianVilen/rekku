import RekkuProtocol
import SwiftUI

/// A prompt that the agent has not taken yet.
struct QueuedPromptCard: View {
  let prompt: QueuedPrompt
  let canChange: Bool
  let editor: ComposeModel.Editor
  /// `false` while the compose box has an edit already.
  let canEdit: Bool
  let onChange: (QueuedOperation) -> Void
  let onOpenImage: (ChatImage) -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: 2) {
      ImageThumbnailRow(images: prompt.images ?? [], onOpen: onOpenImage)
      if !prompt.text.isEmpty {
        Text(verbatim: prompt.text)
          .lineLimit(3)
      }
      ViewThatFits(in: .horizontal) {
        HStack(spacing: 20) {
          stateLabel
          Spacer(minLength: 0)
          buttons(in: HStackLayout(spacing: 0))
        }
        VStack(alignment: .leading, spacing: 0) {
          stateLabel
          buttons(in: HStackLayout(spacing: 0))
        }
        VStack(alignment: .leading, spacing: 0) {
          stateLabel
          buttons(in: VStackLayout(alignment: .leading, spacing: 0))
        }
      }
      .font(.subheadline)
      .frame(minHeight: 36)
    }
    .frame(maxWidth: .infinity, alignment: .leading)
    .padding(.horizontal, 14)
    .padding(.top, 10)
    .background(Theme.panel, in: .rect(cornerRadius: 12))
    .overlay {
      RoundedRectangle(cornerRadius: 12)
        .strokeBorder(Theme.border, style: StrokeStyle(lineWidth: 1, dash: [4, 3]))
        .allowsHitTesting(false)
    }
  }

  private var stateLabel: some View {
    Label {
      Text(stateText)
    } icon: {
      Image(systemName: stateSymbol)
        .foregroundStyle(isProblem ? Theme.waiting : Theme.muted)
    }
    .labelIconToTitleSpacing(6)
    .foregroundStyle(Theme.muted)
    .lineLimit(1)
  }

  private func buttons(in layout: some Layout) -> some View {
    layout {
      switch prompt.state {
      case .queued where editor == .thisDevice:
        EmptyView()
      case .queued:
        if prompt.editable {
          Button(editor == .elsewhere ? "Edit here" : "Edit") { onChange(.edit) }
            .disabled(!canEdit)
        }
        Button("Send now") { onChange(.sendNow) }
        Button("Remove") { onChange(.remove) }
      case .unsure, .failed:
        Button("Send again") { onChange(.resend) }
        Button("Remove") { onChange(.discard) }
      case .sending, .unknown:
        EmptyView()
      }
    }
    .buttonStyle(CardTextButtonStyle())
    .disabled(!canChange)
    .padding(.horizontal, -10)
  }

  private var isProblem: Bool {
    prompt.state == .unsure || prompt.state == .failed
  }

  private var stateText: LocalizedStringKey {
    switch prompt.state {
    case .queued where editor == .thisDevice: "You edit it below"
    case .queued where editor == .elsewhere: "Being edited on the Mac"
    case .queued: "Queued"
    case .sending: "Sending"
    case .unsure: "Maybe not sent"
    case .failed: "Not sent"
    case .unknown(let value): "\(value)"
    }
  }

  private var stateSymbol: String {
    switch prompt.state {
    case .queued where editor != .nobody: "pencil"
    case .queued: "clock"
    case .sending: "arrow.up"
    case .unsure: "questionmark.circle"
    case .failed: "exclamationmark.circle"
    case .unknown: "ellipsis"
    }
  }
}
