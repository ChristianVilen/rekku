import RekkuProtocol
import SwiftUI

/// The images of the next prompt, above the text of the compose box.
struct DraftImageStrip: View {
  let draft: ChatDraft
  /// `false` while a request is open. Then the images stay for the prompt after it.
  let canGoOut: Bool
  /// `true` when the prompt goes out by itself as soon as the images are ready.
  let isWaitingToSend: Bool
  let onOpen: (ChatImage) -> Void
  let onRemove: (DraftImage) -> Void
  let onStopWaiting: () -> Void

  var body: some View {
    VStack(alignment: .leading, spacing: 4) {
      ScrollView(.horizontal) {
        HStack(spacing: 4) {
          ForEach(draft.images) { image in
            DraftImageTile(
              image: image, number: (draft.images.firstIndex { $0 === image } ?? 0) + 1,
              count: draft.images.count, onOpen: onOpen, onRemove: { onRemove(image) })
          }
        }
      }
      .scrollIndicators(.hidden)
      .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
      .opacity(canGoOut ? 1 : 0.45)
      if let note {
        HStack(spacing: 0) {
          Text(note)
            .font(.footnote)
            .foregroundStyle(Theme.muted)
            .fixedSize(horizontal: false, vertical: true)
          if isWaitingToSend {
            Spacer(minLength: 0)
            Button("Do not send", action: onStopWaiting)
              .buttonStyle(CardTextButtonStyle())
          }
        }
        .padding(.horizontal, 6)
      }
    }
    .frame(maxWidth: .infinity, alignment: .leading)
  }

  private var note: LocalizedStringKey? {
    if !canGoOut { return "The images wait for your next prompt." }
    if isWaitingToSend { return "Sends when the images are ready." }
    if draft.surplusImages > 0 {
      return "A prompt takes at most \(ChatDraft.maxImages) images. Remove \(draft.surplusImages)."
    }
    for case .failed(let message) in draft.images.map(\.state) {
      return "\(message) Tap the image to try again."
    }
    return nil
  }
}

private struct DraftImageTile: View {
  let image: DraftImage
  let number: Int
  let count: Int
  let onOpen: (ChatImage) -> Void
  let onRemove: () -> Void

  @Environment(\.imageStore) private var store
  /// For an image that came back from a prompt.
  @State private var loadedPreview: UIImage?

  private static let side: CGFloat = 64

  var body: some View {
    Button {
      switch image.state {
      case .ready(let uploaded): onOpen(uploaded)
      case .failed: image.retry()
      case .preparing, .uploading: break
      }
    } label: {
      Theme.well
        .overlay {
          if let preview = image.preview ?? loadedPreview {
            Image(uiImage: preview)
              .resizable()
              .scaledToFill()
          } else if image.uploaded != nil {
            Image(systemName: "photo")
              .foregroundStyle(Theme.muted)
          }
        }
        .overlay { DraftImageProgress(state: image.state) }
        .clipShape(.rect(cornerRadius: 8))
        .overlay {
          RoundedRectangle(cornerRadius: 8)
            .strokeBorder(image.hasFailed ? Theme.failure : Theme.border, lineWidth: 1)
        }
        .frame(width: Self.side, height: Self.side)
        .contentShape(.rect)
    }
    .buttonStyle(.plain)
    .accessibilityLabel(count == 1 ? "Image" : "Image \(number) of \(count)")
    .accessibilityValue(stateText)
    .accessibilityHint(image.hasFailed ? "Tries again" : "")
    .accessibilityAction(named: "Remove", onRemove)
    // Space for the part of the remove button that is outside the image.
    .padding([.top, .trailing], 8)
    .overlay(alignment: .topTrailing) {
      Button(action: onRemove) {
        Image(systemName: "xmark")
          .font(.system(size: 10, weight: .bold))
          .foregroundStyle(Theme.text)
          .frame(width: 22, height: 22)
          .background(Theme.raised, in: .circle)
          .overlay { Circle().strokeBorder(Theme.border, lineWidth: 1) }
          // A larger target for the finger.
          .frame(width: 36, height: 36, alignment: .topTrailing)
          .contentShape(.rect)
      }
      .buttonStyle(.plain)
      .accessibilityLabel(count == 1 ? "Remove the image" : "Remove image \(number)")
    }
    .task {
      guard image.preview == nil, let uploaded = image.uploaded else { return }
      loadedPreview = try? await store?.preview(of: uploaded.id)
    }
  }

  private var stateText: LocalizedStringKey {
    switch image.state {
    case .preparing: "Preparing"
    case .uploading: "Uploading"
    case .ready: "Ready"
    case .failed(let message): "Failed. \(message)"
    }
  }
}

private struct DraftImageProgress: View {
  let state: DraftImage.State

  var body: some View {
    switch state {
    case .preparing:
      ProgressView()
    case .uploading:
      ZStack {
        Theme.well.opacity(0.55)
        ProgressView()
          .tint(Theme.text)
      }
    case .failed:
      ZStack {
        Theme.well.opacity(0.7)
        Image(systemName: "arrow.clockwise")
          .fontWeight(.semibold)
          .foregroundStyle(Theme.failure)
      }
    case .ready:
      EmptyView()
    }
  }
}
