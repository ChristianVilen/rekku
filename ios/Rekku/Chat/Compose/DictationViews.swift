import SwiftUI
import UIKit

/// What the compose box shows instead of the text field while the owner speaks.
struct DictationStatus: View {
  let dictator: SpeechDictator
  let text: LocalizedStringKey

  var body: some View {
    ViewThatFits(in: .horizontal) {
      HStack(spacing: 8) {
        AudioLevelBars(dictator: dictator)
        Text(text)
          .foregroundStyle(Theme.muted)
          .lineLimit(1)
          .fixedSize(horizontal: true, vertical: false)
      }
      .frame(maxWidth: .infinity, alignment: .leading)

      AudioLevelBars(dictator: dictator)
        .frame(maxWidth: .infinity, alignment: .center)
    }
  }
}

extension SpeechDictator {
  /// The text to show while `isActive` is `true`.
  var statusText: LocalizedStringKey {
    switch state {
    case .starting: "Starting…"
    case .downloading(let percent): "Downloading model… \(percent)%"
    case .finishing: "Finishing…"
    case .idle, .listening, .incomplete, .permissionDenied, .failed: "Listening…"
    }
  }
}

extension DictationController {
  /// The text to show while the dictation is active. Without a `target`, a hold only keeps the text.
  func statusText(for target: SendTarget?) -> LocalizedStringKey {
    guard isHolding, dictator.state == .listening else { return dictator.statusText }
    return sendsOnRelease(to: target) ? "Release to send…" : "Release to keep…"
  }
}

/// Live audio-level bars driven directly by `SpeechDictator.audioLevel` so high-frequency
/// level updates only invalidate this small view.
private struct AudioLevelBars: View {
  let dictator: SpeechDictator

  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  private static let weights: [CGFloat] = [0.55, 1.0, 0.75, 0.45]

  var body: some View {
    let level = CGFloat(dictator.audioLevel)
    HStack(spacing: 2.5) {
      ForEach(0..<Self.weights.count, id: \.self) { index in
        let height = 4 + (14 * level * Self.weights[index])
        Capsule()
          .fill(Theme.failure)
          .frame(width: 3, height: max(4, min(18, height)))
      }
    }
    .frame(height: 18)
    .animation(reduceMotion ? nil : .easeOut(duration: 0.08), value: dictator.audioLevel)
    .accessibilityHidden(true)
  }
}

/// The dictated text while the owner speaks. A tap on the card stops dictation, so that the owner
/// can fix a word in the compose box before sending.
struct DictationTranscriptOverlay: View {
  let draft: ChatDraft
  let dictator: SpeechDictator
  let onEdit: () -> Void

  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    let showsTranscript = dictator.isActive && draft.hasText
    ZStack {
      if showsTranscript {
        VStack(alignment: .leading, spacing: 0) {
          ViewThatFits(in: .vertical) {
            transcriptText
            ScrollView {
              transcriptText
            }
            .defaultScrollAnchor(.bottom)
            .scrollBounceBehavior(.basedOnSize)
          }
          .frame(maxHeight: 140)

          // On the left, because the lock hint of the mic button covers the right corner.
          HStack {
            Button(action: onEdit) {
              Label("Tap to edit", systemImage: "pencil")
                .font(.caption.weight(.medium))
                .foregroundStyle(Theme.muted)
            }
            .buttonStyle(.plain)
            Spacer()
          }
          .padding(.horizontal, 14)
          .padding(.bottom, 8)
        }
        .contentShape(.rect(cornerRadius: 16))
        .onTapGesture(perform: onEdit)
        .clipShape(.rect(cornerRadius: 16))
        .floatingCard(border: Theme.failure, cornerRadius: 16)
        .padding(.bottom, 8)
        .transition(
          reduceMotion
            ? .opacity
            : .opacity.combined(with: .offset(y: 6)))
      }
    }
    .animation(.spring(duration: 0.2, bounce: 0), value: showsTranscript)
  }

  private var transcriptText: some View {
    Text(draft.text)
      .font(.body)
      .frame(maxWidth: .infinity, alignment: .leading)
      .padding(.horizontal, 14)
      .padding(.top, 10)
      .padding(.bottom, 6)
  }
}

struct DictationErrorOverlay: View {
  let dictator: SpeechDictator

  @Environment(\.accessibilityReduceMotion) private var reduceMotion

  var body: some View {
    ZStack {
      switch dictator.state {
      case .permissionDenied(let message):
        bannerCard(message: message, showsSettings: true)
      case .incomplete(let message), .failed(let message):
        bannerCard(message: message, showsSettings: false)
      case .idle, .starting, .downloading, .listening, .finishing:
        EmptyView()
      }
    }
    .animation(.spring(duration: 0.22, bounce: 0), value: dictator.state)
  }

  private func bannerCard(message: String, showsSettings: Bool) -> some View {
    ComposeErrorBanner(
      message: message, symbolName: "mic.slash.fill", showsSettings: showsSettings,
      dismissLabel: "Dismiss dictation error",
      onDismiss: { dictator.clearError() }
    )
    .transition(
      reduceMotion
        ? .opacity
        : .opacity.combined(with: .offset(y: 6)))
  }
}

/// A problem with the microphone, the camera, or an image, above the compose box.
struct ComposeErrorBanner: View {
  let message: String
  let symbolName: String
  let showsSettings: Bool
  let dismissLabel: LocalizedStringKey
  let onDismiss: () -> Void

  @Environment(\.openURL) private var openURL

  var body: some View {
    HStack(spacing: 8) {
      Label {
        Text(message)
      } icon: {
        Image(systemName: symbolName)
          .foregroundStyle(Theme.waiting)
      }
      .font(.footnote)
      .frame(maxWidth: .infinity, alignment: .leading)

      if showsSettings, let url = URL(string: UIApplication.openSettingsURLString) {
        Button("Open Settings") {
          openURL(url)
        }
        .buttonStyle(CardTextButtonStyle())
      }

      Button(action: onDismiss) {
        Image(systemName: "xmark")
          .font(.caption.weight(.semibold))
          .foregroundStyle(Theme.muted)
          .frame(minWidth: 44, minHeight: 36)
          .contentShape(.rect)
      }
      .buttonStyle(.plain)
      .accessibilityLabel(dismissLabel)
    }
    .padding(.horizontal, 12)
    .padding(.vertical, 8)
    .floatingCard()
    .dynamicTypeSize(...DynamicTypeSize.accessibility1)
    .padding(.bottom, 8)
    .onAppear {
      AccessibilityNotification.Announcement(message).post()
    }
    .onChange(of: message) { _, newValue in
      AccessibilityNotification.Announcement(newValue).post()
    }
  }
}
