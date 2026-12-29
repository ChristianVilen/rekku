import RekkuProtocol
import SwiftUI

/// All of a long content on its own screen.
struct DetailScreen: View {
  let title: String
  let detail: ChatItemModel.Detail?
  var images: [ChatImage] = []
  /// Loads the content again after it failed. Not necessary when `detail` cannot fail.
  var onLoadDetail: () -> Void = {}

  @Environment(\.dismiss) private var dismiss
  @State private var openImage: ChatImage?

  var body: some View {
    NavigationStack {
      Group {
        switch detail {
        case .loading, nil:
          ProgressView()
        case .failed(let message):
          LoadProblemView(
            title: "Cannot show the content", message: message, onRetry: onLoadDetail)
        case .loaded(let sections, let isCut):
          LoadedDetail(
            sections: sections, isCut: isCut, images: images, onOpenImage: { openImage = $0 })
        }
      }
      .frame(maxWidth: .infinity, maxHeight: .infinity)
      .background(Theme.background, ignoresSafeAreaEdges: .all)
      .foregroundStyle(Theme.text)
      .navigationTitle(title)
      .navigationBarTitleDisplayMode(.inline)
      .toolbar {
        ToolbarItem(placement: .cancellationAction) {
          Button("Close", systemImage: "xmark") { dismiss() }
        }
        if case .loaded(let sections, _) = detail {
          ToolbarItem(placement: .primaryAction) {
            CopyButton(text: sections.map(\.text).joined(separator: "\n\n"))
              .labelStyle(.iconOnly)
          }
        }
      }
      .fullScreenCover(item: $openImage) { ImageViewer(image: $0) }
    }
  }
}

private struct LoadedDetail: View {
  let sections: [DetailSection]
  let isCut: Bool
  let images: [ChatImage]
  let onOpenImage: (ChatImage) -> Void

  /// `nil` until the text is split.
  @State private var pieces: [DetailPiece]?

  var body: some View {
    ScrollView {
      if let pieces {
        LazyVStack(alignment: .leading, spacing: 0) {
          if !images.isEmpty {
            PromptImages(images: images, onOpen: onOpenImage)
              .padding(.bottom, 12)
          }
          ForEach(pieces) { piece in
            DetailPieceView(piece: piece)
          }
          if isCut {
            CutNotice()
              .padding(.top, 12)
          }
        }
        .padding(16)
      } else {
        ProgressView()
          .containerRelativeFrame(.vertical)
      }
    }
    .task(id: sections) {
      let sections = sections
      pieces = await Task.detached { DetailPiece.pieces(of: sections) }.value
    }
  }
}

struct ShowAllButton: View {
  var title: LocalizedStringKey = "Show all"
  let action: () -> Void

  var body: some View {
    Button(action: action) {
      Label(title, systemImage: "arrow.up.left.and.arrow.down.right")
        .frame(minHeight: 40)
        .contentShape(.rect)
    }
    .font(.subheadline.weight(.semibold))
    .foregroundStyle(Theme.accent)
    .buttonStyle(.borderless)
  }
}

struct CutNotice: View {
  var body: some View {
    Text("The content is too long. This is a part of it.")
      .font(.footnote)
      .foregroundStyle(Theme.muted)
  }
}
