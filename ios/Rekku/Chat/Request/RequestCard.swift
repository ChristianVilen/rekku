import RekkuProtocol
import SwiftUI

/// An open request with its buttons. Give it the ID of the request as its identity.
///
/// Its buttons are off for half a second after the card appears, changes, or moves, so that a tap
/// cannot hit a button that was not there before.
struct RequestCard: View {
  let chat: ChatModel
  let request: OpenRequest
  /// All open requests, with this one.
  let requestCount: Int
  let maxHeight: CGFloat
  /// The height of what is under the card. When it changes, the card moves.
  let heightBelow: CGFloat

  private struct ArmKey: Equatable {
    let request: OpenRequest
    let heightBelow: CGFloat
  }

  @State private var armedKey: ArmKey?
  /// For the text fields. They stay on when the card only moves, because that would close the
  /// keyboard.
  @State private var armedRequest: OpenRequest?

  var body: some View {
    let key = ArmKey(request: request, heightBelow: heightBelow)
    let isClosing = chat.isClosing(request)
    let isEnabled = armedKey == key && chat.canAct && !isClosing
    ScrollViewReader { scrollProxy in
      FittingScrollView(maxHeight: maxHeight) {
        content(isEnabled: isEnabled, isClosing: isClosing, scrollProxy: scrollProxy)
          .frame(maxWidth: .infinity, alignment: .leading)
          .padding(16)
      }
    }
    .background(Theme.panel)
    .clipShape(.rect(cornerRadius: 16))
    .overlay {
      RoundedRectangle(cornerRadius: 16)
        .strokeBorder(Theme.waiting.opacity(0.55), lineWidth: 1.5)
        .allowsHitTesting(false)
    }
    .arm($armedKey, for: key)
    .arm($armedRequest, for: request)
    .accessibilityElement(children: .contain)
    .accessibilityLabel("The agent waits for you")
    .onChange(of: request, initial: true) { _, request in
      AccessibilityNotification.Announcement(
        String(localized: "The agent waits for you. \(request.title)")
      ).post()
    }
  }

  private func content(
    isEnabled: Bool, isClosing: Bool, scrollProxy: ScrollViewProxy
  ) -> some View {
    VStack(alignment: .leading, spacing: 12) {
      if requestCount > 1 || isClosing {
        RequestProgress(requestCount: requestCount, isClosing: isClosing)
      }
      switch request.kind {
      case .approval:
        ApprovalContent(
          title: request.title, sections: request.sections ?? [], always: request.always,
          isEnabled: isEnabled, maxHeight: maxHeight,
          onAllow: { chat.approve(request, always: $0) },
          onDeny: { chat.deny(request) })
      case .question:
        if let question = request.singleChoice {
          SingleChoiceContent(
            question: question, isEnabled: isEnabled,
            onChoose: { chat.answer(request, with: [QuestionAnswer(labels: [$0])]) },
            onDeny: { chat.deny(request) })
        } else if let form = chat.draft.forms[request.request] {
          QuestionFormContent(
            form: form, isEnabled: isEnabled,
            canEdit: armedRequest == request && !isClosing, maxHeight: maxHeight,
            scrollProxy: scrollProxy,
            onAnswer: { answers in
              if chat.answer(request, with: answers) { form.isSent = true }
            },
            onDeny: { chat.deny(request) })
        } else {
          unsupportedContent(isEnabled: isEnabled)
        }
      case .unsupported, .unknown:
        unsupportedContent(isEnabled: isEnabled)
      }
    }
  }

  private func unsupportedContent(isEnabled: Bool) -> some View {
    UnsupportedContent(
      title: request.title, isEnabled: isEnabled, onDeny: { chat.deny(request) })
  }
}

private struct RequestProgress: View {
  let requestCount: Int
  let isClosing: Bool

  var body: some View {
    HStack(spacing: 8) {
      if requestCount > 1 {
        Text("1 of \(requestCount)")
          .monospacedDigit()
      }
      Spacer()
      if isClosing {
        ProgressView()
          .controlSize(.mini)
        Text("Sending")
      }
    }
    .font(.footnote.weight(.semibold))
    .foregroundStyle(Theme.muted)
  }
}

private struct UnsupportedContent: View {
  let title: String
  let isEnabled: Bool
  let onDeny: () -> Void

  var body: some View {
    Text(title)
      .font(.headline)
      .foregroundStyle(Theme.strong)
      .accessibilityAddTraits(.isHeader)
    Label(
      "Rekku cannot show this request. Handle it on the Mac, or deny it here.",
      systemImage: "desktopcomputer"
    )
    .font(.subheadline)
    .foregroundStyle(Theme.muted)
    Button("Deny", role: .destructive, action: onDeny)
      .buttonStyle(CardButtonStyle(look: .destructive))
      .disabled(!isEnabled)
  }
}
