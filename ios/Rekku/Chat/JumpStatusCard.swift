import RekkuProtocol
import SwiftUI

/// Small card over a chat while the app looks for the target of a jump, or when it did not find it.
struct JumpStatusCard: View {
  let jump: TranscriptSync.Jump?
  let onCancel: () -> Void
  let onRetry: () -> Void

  @Environment(\.dynamicTypeSize) private var dynamicTypeSize
  @Environment(\.accessibilityReduceMotion) private var reduceMotion
  @Environment(\.accessibilityVoiceOverEnabled) private var isVoiceOverOn

  var body: some View {
    let isLarge = dynamicTypeSize.isAccessibilitySize
    let layout =
      isLarge
      ? AnyLayout(VStackLayout(alignment: .leading, spacing: 0))
      : AnyLayout(HStackLayout(spacing: 4))
    ZStack {
      if let jump {
        layout {
          JumpStatusLabel(jump: jump)
            .padding(.vertical, 8)
          HStack(spacing: 0) {
            switch jump {
            case .loading:
              Button("Cancel", action: onCancel)
            case .failed:
              Button("Try again", action: onRetry)
              Button("Dismiss", systemImage: "xmark", action: onCancel)
                .labelStyle(.iconOnly)
            case .missing:
              Button("Dismiss", systemImage: "xmark", action: onCancel)
                .labelStyle(.iconOnly)
            }
          }
          .buttonStyle(CardTextButtonStyle())
          .padding(.leading, isLarge ? -10 : 0)
        }
        .padding(.leading, 14)
        .padding(.trailing, 4)
        .floatingCard()
        .padding(.horizontal, 16)
        .transition(reduceMotion ? .opacity : .opacity.combined(with: .offset(y: -6)))
      }
    }
    .animation(.spring(duration: 0.22, bounce: 0), value: jump)
    .onChange(of: jump) { _, jump in
      if let text = jump?.text { AccessibilityNotification.Announcement(text).post() }
    }
    .task(id: jump) {
      guard jump == .missing else { return }
      try? await Task.sleep(for: .seconds(isVoiceOverOn ? 30 : 6))
      if !Task.isCancelled { onCancel() }
    }
  }
}

private struct JumpStatusLabel: View {
  let jump: TranscriptSync.Jump

  var body: some View {
    HStack(spacing: 10) {
      switch jump {
      case .loading:
        ProgressView()
          .controlSize(.small)
      case .failed, .missing:
        Image(systemName: "exclamationmark.triangle.fill")
          .foregroundStyle(Theme.waiting)
          .accessibilityHidden(true)
      }
      Text(verbatim: jump.text)
        .font(.subheadline)
        .fixedSize(horizontal: false, vertical: true)
    }
  }
}

extension TranscriptSync.Jump {
  fileprivate var text: String {
    switch self {
    case .loading: String(localized: "Going to the message")
    case .failed: String(localized: "The message did not load.")
    case .missing: String(localized: "This message is not in the chat any more.")
    }
  }
}
